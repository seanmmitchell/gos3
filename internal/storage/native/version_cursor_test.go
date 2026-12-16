package native_test

import (
	"github.com/seanmmitchell/gos3/internal/s3client/s3clienttest"
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/native"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestLifecycleRetainedWindow(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 10)
	var ids []string
	for i := range 400 {
		if i == 201 {
			if err := h.SetBucketVersioning(t.Context(), "bkt", storage.VersioningSuspended); err != nil {
				t.Fatal(err)
			}
		}
		if i == 202 {
			if err := h.SetBucketVersioning(t.Context(), "bkt", storage.VersioningEnabled); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, h.mustPut("bkt", "k", nil, storage.ObjectMeta{}).VersionID)
	}
	var lists atomic.Int64
	count := func(r *http.Request) int {
		if r.Method == "GET" && r.URL.Query().Has("versions") {
			lists.Add(1)
		}
		return 0
	}
	h.remote.Fail.Store(&count)
	ctx := storage.WithVersionDeleteCursor(t.Context())
	for i := 199; i >= 0; i-- {
		_, err := h.DeleteVersionIf(ctx, "bkt", "k", ids[i], 1, func(o storage.ObjectInfo, newer []storage.ObjectInfo) error {
			if len(newer) != 1 || newer[0].VersionID != ids[200] || newer[0].IsLatest {
				t.Fatalf("wrong successor for %d: %+v", i, newer)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := lists.Load(); n < 200 || n > 225 {
		t.Fatalf("got %d lists for 200 retained and 200 expired versions", n)
	}
	// Expanding the window and asking for a newer target must fall back.
	_, err := h.DeleteVersionIf(ctx, "bkt", "k", ids[350], 5, func(_ storage.ObjectInfo, newer []storage.ObjectInfo) error {
		if len(newer) != 5 || newer[0].VersionID != ids[351] || newer[4].VersionID != ids[355] {
			t.Fatalf("bad fallback: %+v", newer)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
