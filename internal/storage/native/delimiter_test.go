package native_test

import (
	"fmt"
	"github.com/seanmmitchell/gos3/internal/s3client/s3clienttest"
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/native"
	"testing"
)

func TestNativeDelimiterPageReuse(t *testing.T) {
	for _, versioned := range []bool{false, true} {
		h := newHarness(t, s3clienttest.Options{}, nil)
		if versioned {
			h.mkVersioned("bkt")
		} else {
			h.mk("bkt", storage.CreateBucketOptions{})
		}
		for i := range 200 {
			h.remotePut("nb-bkt", fmt.Sprintf("%03d/file", i), nil, nil)
		}
		before := h.remote.Requests.Load()
		a, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{Delimiter: "/"})
		if err != nil || len(a.CommonPrefixes) != 200 || a.IsTruncated || h.remote.Requests.Load()-before != 1 {
			t.Fatalf("objects %d prefixes %d requests: %v", len(a.CommonPrefixes), h.remote.Requests.Load()-before, err)
		}
		before = h.remote.Requests.Load()
		v, err := storage.ListObjectVersions(t.Context(), h, "bkt", storage.VersionListParams{Delimiter: "/"})
		if err != nil || len(v.CommonPrefixes) != 200 || v.IsTruncated || h.remote.Requests.Load()-before != 1 {
			t.Fatalf("versions %d prefixes %d requests: %v", len(v.CommonPrefixes), h.remote.Requests.Load()-before, err)
		}
		native.SetListPage(h.st, 2)
		before = h.remote.Requests.Load()
		a, err = storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{Delimiter: "/"})
		if err != nil || !a.IsTruncated || a.NextAfter != "063/" || h.remote.Requests.Load()-before != 33 {
			t.Fatalf("bounded page %+v: %v", a, err)
		}
		a, err = storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{Delimiter: "/", After: a.NextAfter})
		if err != nil || len(a.CommonPrefixes) == 0 || a.CommonPrefixes[0] != "064/" {
			t.Fatalf("resume %+v: %v", a, err)
		}
	}
}

func TestDenseDelimiterNoEmptyTail(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	for i := range 70 {
		h.remotePut("nb-bkt", fmt.Sprintf("one/%03d", i), nil, nil)
	}
	native.SetListPage(h.st, 2)
	before := h.remote.Requests.Load()
	a, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{Delimiter: "/"})
	if err != nil || a.IsTruncated || len(a.CommonPrefixes) != 1 {
		t.Fatalf("objects: %+v %v", a, err)
	}
	v, err := storage.ListObjectVersions(t.Context(), h, "bkt", storage.VersionListParams{Delimiter: "/"})
	if err != nil || v.IsTruncated || len(v.CommonPrefixes) != 1 {
		t.Fatalf("versions: %+v %v", v, err)
	}
	if n := h.remote.Requests.Load() - before; n > 6 {
		t.Fatalf("dense prefix needed %d calls", n)
	}
}
