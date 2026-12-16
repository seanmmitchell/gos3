package copyjob

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/seanmmitchell/gos3/internal/jobs"
)

type pendingWriter struct{}

func (pendingWriter) Validate(_ context.Context, raw json.RawMessage) (json.RawMessage, map[string]string, error) {
	return raw, nil, nil
}
func (pendingWriter) Run(ctx context.Context, _ *jobs.Handle) error { <-ctx.Done(); return ctx.Err() }

func TestRestoreWriterReservations(t *testing.T) {
	for _, kind := range []string{RestoreKind, KindCopy, KindMirror} {
		t.Run(kind, func(t *testing.T) {
			m, err := jobs.Open(jobs.Options{Runners: map[string]jobs.Runner{kind: pendingWriter{}}})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			j, err := m.Submit(context.Background(), kind, json.RawMessage(`{"target":{"bucket":"dest","prefix":"part/"}}`), "test")
			if err != nil {
				t.Fatal(err)
			}
			if err := CheckRestoreTarget(m, "elsewhere", true, nil); err != nil {
				t.Fatal(err)
			}
			if err := CheckRestoreTarget(m, "dest", true, nil); !errors.Is(err, jobs.ErrConflict) {
				t.Fatalf("fail mode: %v", err)
			}
			if err := CheckRestoreTarget(m, "dest", false, nil); errors.Is(err, jobs.ErrConflict) != (kind != KindCopy) {
				t.Fatalf("merge mode: %v", err)
			}
			if err := CheckRestoreTarget(m, "dest", true, &j); err != nil {
				t.Fatalf("self: %v", err)
			}
			earlier := j
			earlier.ID = "!"
			earlier.Checkpoint = nil
			if err := CheckRestoreTarget(m, "dest", true, &earlier); err != nil {
				t.Fatalf("first run: %v", err)
			}
			earlier.LastError = "failed"
			if err := CheckRestoreTarget(m, "dest", true, &earlier); !errors.Is(err, jobs.ErrConflict) {
				t.Fatalf("resuming failed restore: %v", err)
			}
			earlier.LastError = ""
			earlier.Checkpoint = json.RawMessage("{}")
			if err := CheckRestoreTarget(m, "dest", true, &earlier); !errors.Is(err, jobs.ErrConflict) {
				t.Fatalf("resuming checkpoint: %v", err)
			}
			newer := j
			newer.ID += "z"
			if err := CheckRestoreTarget(m, "dest", true, &newer); !errors.Is(err, jobs.ErrConflict) {
				t.Fatalf("older writer: %v", err)
			}
			if kind == RestoreKind {
				s := &Service{}
				s.Attach(m)
				for _, k := range []string{KindCopy, KindMirror} {
					sp := Spec{Kind: k, Target: TargetSpec{Bucket: "dest", Prefix: "other/"}}
					if err := checkJobs(&sp, s.olderJobs(newer)); !errors.Is(err, jobs.ErrConflict) {
						t.Fatalf("%s after restore: %v", k, err)
					}
				}
			}
		})
	}
}
