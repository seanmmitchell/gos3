package s3store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/seanmmitchell/gos3/internal/s3client"
)

// The owner lease (P/meta/lease.json).
//
// The owner renews at least every LeaseInterval with If-Match on the
// ETag of its last write; a 412 means somebody else wrote it (fenced). A
// server opening the prefix takes the lease when it is absent or released,
// or once it is older than LeaseTTL. The age is judged by the service's
// clock only (Date - Last-Modified of the same answer), or by watching the
// lease stay unchanged for LeaseTTL of local time; local and remote clocks
// are never compared. Taking it is a conditional PUT on the observed ETag,
// so of two servers opening at once one wins. Each take increments the
// epoch, which names the owner's journal epoch.
//
// The lease alone does not fence a paused owner's journal writes; the
// epoch seals do (see engine.go). It bounds how long a server that lost
// contact keeps serving reads: without a successful renewal for
// LeaseTTL - LeaseInterval it fail-stops, including during a pending PUT.
// Measure from the start of the last confirmed write so a delayed answer
// cannot extend ownership.

// leaseDoc is the content of the lease object.
type leaseDoc struct {
	Owner    string    `json:"owner"`
	Epoch    uint64    `json:"epoch"`
	Host     string    `json:"host"`
	PID      int       `json:"pid"`
	Started  time.Time `json:"started"`
	Renewals uint64    `json:"renewals"`
	Released bool      `json:"released,omitempty"`
}

// leaseState is the session's view of its lease.
type leaseState struct {
	doc     leaseDoc
	etag    string
	attempt uint64    // each PUT gets a distinct renewal number, even after a lost reply
	lastOK  time.Time // local time of the last confirmed write
}

// leaseToken identifies the last session an engine held. Once that
// session has stopped, the engine may take over its owner and epoch at
// once, even if a canceled renewal landed with an ETag it never observed.
// The takeover still uses the freshly read ETag for its conditional PUT.
type leaseToken struct {
	owner string
	epoch uint64
}

func (l leaseState) token() leaseToken { return leaseToken{owner: l.doc.Owner, epoch: l.doc.Epoch} }

// errLeaseLost reports a lease that could not be renewed in time.
var errLeaseLost = errors.New("s3store: lease could not be renewed in time")

// maxJournalEpoch returns the highest epoch present in the journal.
func (e *Engine) maxJournalEpoch(ctx context.Context) (uint64, error) {
	var top uint64
	in := s3client.ListInput{Prefix: e.keys.journalRoot(), Delimiter: "/"}
	for {
		out, err := e.client().ListObjectsV2(ctx, e.opts.Bucket, in)
		if err != nil {
			return 0, remoteErr("list journal epochs", err)
		}
		for _, p := range out.CommonPrefixes {
			if ep, ok := parseHex16(p[len(e.keys.journalRoot()) : len(p)-1]); ok {
				top = max(top, ep)
			}
		}
		if !out.IsTruncated {
			return top, nil
		}
		in.ContinuationToken = out.NextContinuationToken
	}
}

// acquire takes the lease and returns a new session for its epoch, with
// the lease keeper running.
func (e *Engine) acquire(ctx context.Context) (*session, error) {
	r := e.remote()
	key := e.keys.lease()
	top, err := e.maxJournalEpoch(ctx)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	tok := e.token
	e.mu.Unlock()
	owner := randomID(16)
	var seenETag string
	var seenAt time.Time
	logged := false
	for {
		data, attrs, err := r.getBytes(ctx, key, maxSmallObject)
		var cond s3client.PutOptions
		var epoch uint64
		switch {
		case s3client.IsNotFound(err):
			cond.IfNoneMatch, epoch = true, top+1
		case err != nil:
			return nil, err
		default:
			var cur leaseDoc
			if json.Unmarshal(data, &cur) != nil {
				// An unreadable lease is judged by its age alone.
				cur = leaseDoc{}
			}
			cond.IfMatch, epoch = attrs.ETag, max(cur.Epoch, top)+1
			takeNow := cur.Released || (tok.owner != "" && tok.owner == cur.Owner && tok.epoch == cur.Epoch)
			if !takeNow {
				if seenETag != "" && seenETag != attrs.ETag {
					return nil, inUse(cur)
				}
				if seenETag == "" {
					seenETag, seenAt = attrs.ETag, e.now()
				}
				age := time.Duration(-1)
				if !attrs.Date.IsZero() && !attrs.LastModified.IsZero() {
					// Both have a resolution of one second: count the
					// age conservatively.
					age = attrs.Date.Sub(attrs.LastModified) - time.Second
				}
				if age < e.opts.LeaseTTL && e.now().Sub(seenAt) < e.opts.LeaseTTL {
					if !logged {
						logged = true
						e.logger().Info("s3store: waiting for the lease of another server to expire",
							"owner", cur.Owner, "host", cur.Host, "pid", cur.PID, "age", age)
					}
					if err := sleepCtx(ctx, e.leasePoll); err != nil {
						return nil, err
					}
					continue
				}
				e.logger().Warn("s3store: taking over an expired lease", "owner", cur.Owner, "host", cur.Host,
					"pid", cur.PID, "epoch", cur.Epoch, "age", age)
			}
		}
		host, _ := os.Hostname()
		doc := leaseDoc{Owner: owner, Epoch: epoch, Host: host, PID: os.Getpid(), Started: time.Now().UTC()}
		body, _ := json.Marshal(doc)
		cond.NoRetry = true
		started := e.now()
		etag, err := r.put(ctx, key, body, cond)
		if err != nil {
			if s3client.IsPreconditionFailed(err) {
				var cur leaseDoc
				_, _ = r.getJSON(ctx, key, &cur)
				return nil, inUse(cur)
			}
			if !s3client.IsUnavailable(err) {
				return nil, remoteErr("take lease", err)
			}
			// Unknown outcome: read it back.
			var got leaseDoc
			getETag, rerr := r.getJSON(ctx, key, &got)
			switch {
			case rerr == nil && got.Owner == owner && got.Epoch == epoch:
				etag = getETag
			case rerr == nil:
				return nil, inUse(got)
			default:
				return nil, remoteErr("take lease", err)
			}
		}
		s := e.newSession(epoch, owner)
		s.lease = leaseState{doc: doc, etag: etag, lastOK: started}
		e.mu.Lock()
		e.token = s.lease.token()
		e.mu.Unlock()
		go s.leaseLoop()
		return s, nil
	}
}

// inUse describes the holder of a lease.
func inUse(cur leaseDoc) error {
	if cur.Owner == "" {
		return ErrInUse
	}
	return fmt.Errorf("%w (host %q, pid %d, epoch %d, since %s)", ErrInUse, cur.Host, cur.PID, cur.Epoch,
		cur.Started.Format(time.RFC3339))
}

// leaseLoop renews the lease until the session ends.
func (s *session) leaseLoop() {
	defer close(s.leaseDone)
	e := s.e
	window := e.opts.LeaseTTL - e.opts.LeaseInterval
	// Leave time for a renewal even at the minimum TTL of two intervals.
	interval := max(time.Nanosecond, min(e.opts.LeaseInterval, window/2))
	tick := time.NewTicker(interval)
	defer tick.Stop()
	deadline := time.NewTimer(window - e.now().Sub(s.lease.lastOK))
	defer deadline.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-deadline.C:
			if s.leasePaused.Load() {
				continue
			}
			e.failSession(s, errLeaseLost)
			return
		case <-tick.C:
		}
		if s.leasePaused.Load() {
			continue
		}
		last := s.lease.lastOK
		if e.now().Sub(last) >= window {
			e.failSession(s, errLeaseLost)
			return
		}
		// Only the keeper reads lease state, and only after joining the renewal.
		// Failure cancels the request before Close can inspect or release the lease.
		done := make(chan error, 1)
		go func() { done <- s.renew() }()
		select {
		case <-s.ctx.Done():
			<-done
			return
		case <-deadline.C:
			e.failSession(s, errLeaseLost)
			<-done
			return
		case err := <-done:
			if err != nil {
				e.failSession(s, err)
				return
			}
			if e.now().Sub(last) >= window {
				e.failSession(s, errLeaseLost)
				return
			}
			if s.lease.lastOK != last {
				deadline.Reset(window - e.now().Sub(s.lease.lastOK))
			}
		}
	}
}

// renew rewrites the lease once. Only a fencing is returned as an error;
// failures to reach the service are retried at the next tick.
func (s *session) renew() error {
	e := s.e
	r := e.remote()
	key := e.keys.lease()
	ctx, cancel := context.WithTimeout(s.ctx, e.opts.LeaseInterval)
	defer cancel()
	next := s.lease.doc
	// A readback can surface a write from a previous attempt whose
	// acknowledgement was lost. Never credit it with this attempt's time.
	s.lease.attempt++
	next.Renewals = s.lease.attempt
	body, _ := json.Marshal(next)
	started := e.now()
	etag, err := r.put(ctx, key, body, s3client.PutOptions{IfMatch: s.lease.etag, NoRetry: true})
	if err == nil {
		s.lease.doc, s.lease.etag, s.lease.lastOK = next, etag, started
		return nil
	}
	if s.ctx.Err() != nil {
		return nil
	}
	// A 412 or an unknown outcome: look at what is there.
	var got leaseDoc
	getETag, rerr := r.getJSON(ctx, key, &got)
	switch {
	case rerr != nil && s3client.IsNotFound(rerr):
		return fmt.Errorf("%w: the lease was deleted", ErrFenced)
	case rerr != nil:
		e.logger().Warn("s3store: lease renewal failed", "err", err, "readErr", rerr)
		return nil
	case got.Owner != s.owner || got.Epoch != s.epoch:
		return fmt.Errorf("%w: lease taken by host %q pid %d (epoch %d)", ErrFenced, got.Host, got.PID, got.Epoch)
	case got.Renewals == next.Renewals:
		// Our write landed.
		s.lease.doc, s.lease.etag, s.lease.lastOK = got, getETag, started
	case getETag != s.lease.etag:
		// Ours, from an earlier write whose outcome we missed.
		s.lease.doc, s.lease.etag = got, getETag
	default:
		e.logger().Warn("s3store: lease renewal failed", "err", err)
	}
	return nil
}

// releaseLease marks the lease released so another server can take over at
// once (best effort; used by Close and failed Opens). The ETag the session
// knows may be stale: a renewal can land after its context was cancelled
// (Close stops the keeper mid-request) or after its answer was lost. On a
// failed conditional write the lease is read back and, while it is still
// ours (same owner and epoch), released again under its current ETag.
func (s *session) releaseLease() {
	if s.lease.etag == "" {
		return
	}
	e := s.e
	r := e.remote()
	key := e.keys.lease()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cur, etag := s.lease.doc, s.lease.etag
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		doc := cur
		doc.Released = true
		doc.Renewals++
		body, _ := json.Marshal(doc)
		var newETag string
		newETag, err = r.put(ctx, key, body, s3client.PutOptions{IfMatch: etag, NoRetry: true})
		if err == nil {
			s.lease.doc, s.lease.etag = doc, newETag
			return
		}
		var got leaseDoc
		gotETag, rerr := r.getJSON(ctx, key, &got)
		switch {
		case rerr != nil:
			e.logger().Warn("s3store: lease release failed", "err", err, "readErr", rerr)
			return
		case got.Owner != s.owner || got.Epoch != s.epoch:
			// Taken over meanwhile: nothing of ours to release.
			return
		case got.Released:
			// Our release landed although its answer was lost.
			s.lease.doc, s.lease.etag = got, gotETag
			return
		}
		cur, etag = got, gotETag
	}
	e.logger().Warn("s3store: lease release failed", "err", err)
}
