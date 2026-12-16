package resticsnap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/seanmmitchell/gos3/internal/copyjob"
	"github.com/seanmmitchell/gos3/internal/jobs"
)

type heldWriter chan *jobs.Handle

func (heldWriter) Validate(_ context.Context, b json.RawMessage) (json.RawMessage, map[string]string, error) {
	return b, nil, nil
}
func (w heldWriter) Run(ctx context.Context, h *jobs.Handle) error {
	w <- h
	<-ctx.Done()
	return ctx.Err()
}

func TestRestoreRefusesActiveMirror(t *testing.T) {
	writer := make(heldWriter, 1)
	m, err := jobs.Open(jobs.Options{Runners: map[string]jobs.Runner{copyjob.KindMirror: writer}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	s := &Service{mgr: m}
	data := json.RawMessage(`{"target":{"bucket":"dest","prefix":"part/"}}`)
	if _, err := m.Submit(t.Context(), copyjob.KindMirror, data, "tester"); err != nil {
		t.Fatal(err)
	}
	spec := restoreSpec{Bucket: "src", Snapshot: strings.Repeat("a", 64), Target: restoreTarget{Bucket: "dest"}, OnExisting: onExistingMerge}
	raw, _ := json.Marshal(spec)
	if _, _, err := (restoreRunner{s: s}).Validate(t.Context(), raw); !errors.Is(err, jobs.ErrConflict) {
		t.Fatalf("validation: %v", err)
	}
	select {
	case h := <-writer:
		// A second manager gives the candidate its own handle and a later start.
		run := make(heldWriter, 1)
		other, err := jobs.Open(jobs.Options{Runners: map[string]jobs.Runner{KindRestore: run}})
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		for !time.Now().After(h.Job().CreatedAt) {
			time.Sleep(time.Millisecond)
		}
		if _, err := other.Submit(t.Context(), KindRestore, raw, "tester"); err != nil {
			t.Fatal(err)
		}
		select {
		case candidate := <-run:
			rr := restoreRun{s: s, h: candidate, spec: spec}
			if err := rr.prepareTarget(t.Context(), nil); !errors.Is(err, jobs.ErrConflict) {
				t.Fatalf("run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("restore did not start")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mirror did not start")
	}
}
