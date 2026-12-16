package native_test

import (
	"fmt"
	"github.com/seanmmitchell/gos3/internal/s3client/s3clienttest"
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/native"
	"testing"
)

func TestHiddenVersionPageLimit(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 2)
	for range 20 {
		h.remotePut("nb-bkt", "a", nil, nil)
	}
	if _, err := h.DeleteObject(t.Context(), "bkt", "a", ""); err != nil {
		t.Fatal(err)
	}
	h.remotePut("nb-bkt", "z", nil, nil)
	before := h.remote.Requests.Load()
	r, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1})
	if err != nil || !r.IsTruncated || len(r.Objects) != 0 || r.NextAfter != "a" || h.remote.Requests.Load()-before != 4 {
		t.Fatalf("hidden %+v %v", r, err)
	}
	next, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, After: r.NextAfter})
	if err != nil || len(next.Objects) != 1 || next.Objects[0].Key != "z" || next.IsTruncated {
		t.Fatalf("resume %+v %v", next, err)
	}
}
func TestDelimiterRestartsShareLimit(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mk("bkt", storage.CreateBucketOptions{})
	for i := range 12 {
		h.remotePut("nb-bkt", fmt.Sprintf("%02d/file", i), nil, nil)
	}
	before := h.remote.Requests.Load()
	r, err := storage.ListObjectVersions(t.Context(), h, "bkt", storage.VersionListParams{MaxKeys: 8, Delimiter: "/"})
	if err != nil || !r.IsTruncated || r.NextKeyMarker != "03/" || h.remote.Requests.Load()-before != 4 {
		t.Fatalf("prefixes %+v %v", r, err)
	}
}
