package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/seanmmitchell/gos3/internal/config"
	"github.com/seanmmitchell/gos3/internal/storage"
)

// countingBackend counts ListBuckets calls, delays each one and can make
// them fail.
type countingBackend struct {
	storage.Backend
	delay    time.Duration
	fail     atomic.Bool
	calls    atomic.Int32
	inflight atomic.Int32
	peak     atomic.Int32
}

func (b *countingBackend) ListBuckets(ctx context.Context) ([]storage.BucketInfo, error) {
	b.calls.Add(1)
	n := b.inflight.Add(1)
	defer b.inflight.Add(-1)
	for {
		p := b.peak.Load()
		if n <= p || b.peak.CompareAndSwap(p, n) {
			break
		}
	}
	select {
	case <-time.After(b.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.fail.Load() {
		return nil, errors.New("backing unreachable")
	}
	return b.Backend.ListBuckets(ctx)
}

// scrapeAll sends n concurrent anonymous GET and n HEAD requests to
// /_gos3/metrics and returns their statuses and the GET bodies.
func scrapeAll(srv *Server, n int) (codes []int, bodies []string) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 2*n; i++ {
		method := http.MethodGet
		if i%2 == 1 {
			method = http.MethodHead
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := newRecorder()
			srv.Handler().ServeHTTP(rec, httpRequest(method, "http://127.0.0.1/_gos3/metrics"))
			mu.Lock()
			defer mu.Unlock()
			codes = append(codes, rec.Code)
			if method == http.MethodGet {
				bodies = append(bodies, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	return codes, bodies
}

// TestPublicMetricsShareOneListing (GHSA-pwr8-jgrh-8cq5): anonymous scrapes
// of public metrics must not each list the backend. Concurrent scrapes share
// one cached listing, a scrape whose client went away still gets the count,
// and a failing backend is logged once, not once per scrape.
func TestPublicMetricsShareOneListing(t *testing.T) {
	logs := &syncBuffer{}
	srv, err := New(testConfig(), slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := srv.Settings().Update(func(s *config.Settings) error { s.MetricsPublic = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := srv.Backend().CreateBucket(context.Background(), "one", storage.CreateBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	cb := &countingBackend{Backend: srv.backend, delay: 200 * time.Millisecond}
	srv.backend = cb
	expire := func() {
		srv.readyMu.Lock()
		srv.readyAt = time.Now().Add(-readyCacheTTL)
		srv.readyMu.Unlock()
	}

	const n = 8
	codes, bodies := scrapeAll(srv, n)
	for _, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("anonymous public scrape: %d", c)
		}
	}
	for _, b := range bodies {
		if !strings.Contains(b, "gos3_buckets 1\n") {
			t.Fatalf("scrape lacks gos3_buckets 1:\n%s", b)
		}
	}
	if got := cb.calls.Load(); got != 1 {
		t.Errorf("%d concurrent scrapes made %d backend listings, want 1 (peak %d in flight)", 2*n, got, cb.peak.Load())
	}

	// A scrape whose request context is already canceled still gets the
	// bucket count: the listing does not run under the request's context.
	expire()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := newRecorder()
	srv.Handler().ServeHTTP(rec, httpRequest(http.MethodGet, "http://127.0.0.1/_gos3/metrics").WithContext(ctx))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "gos3_buckets 1\n") {
		t.Errorf("scrape with a canceled request context: %d\n%s", rec.Code, rec.Body)
	}

	// A failing backend: concurrent scrapes still share one listing, omit
	// the gauge, and the failure is logged once, also after the cache
	// expires again.
	cb.fail.Store(true)
	logStart := len(logs.String())
	for round := 0; round < 2; round++ {
		expire()
		before := cb.calls.Load()
		codes, bodies = scrapeAll(srv, n)
		for _, c := range codes {
			if c != http.StatusOK {
				t.Fatalf("scrape with a failing backend: %d", c)
			}
		}
		for _, b := range bodies {
			if strings.Contains(b, "gos3_buckets") {
				t.Fatalf("scrape with a failing backend reports a bucket count:\n%s", b)
			}
		}
		if got := cb.calls.Load() - before; got != 1 {
			t.Errorf("round %d: %d concurrent failing scrapes made %d backend listings, want 1", round, 2*n, got)
		}
	}
	failLogs := logs.String()[logStart:]
	if warns := strings.Count(failLogs, "level=WARN"); warns != 1 {
		t.Errorf("failing backend logged %d WARN lines over %d scrapes, want 1:\n%s", warns, 4*n, failLogs)
	}
}
