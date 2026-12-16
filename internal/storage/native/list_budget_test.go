package native_test

import (
	"bytes"
	"fmt"
	"github.com/seanmmitchell/gos3/internal/s3client/s3clienttest"
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/native"
	"net/http"
	"net/http/httptest"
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
	for i := range 70 {
		h.remotePut("nb-bkt", fmt.Sprintf("%02d/file", i), nil, nil)
	}
	before := h.remote.Requests.Load()
	r, err := storage.ListObjectVersions(t.Context(), h, "bkt", storage.VersionListParams{MaxKeys: 100, Delimiter: "/"})
	if err != nil || h.remote.Requests.Load()-before > 64 || len(r.CommonPrefixes) == 0 || (r.IsTruncated && r.NextKeyMarker != r.CommonPrefixes[len(r.CommonPrefixes)-1]) || (!r.IsTruncated && len(r.CommonPrefixes) != 70) {
		t.Fatalf("prefixes %+v %v", r, err)
	}
}

func TestInvalidRemoteKeyPageLimit(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{Wrap: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !r.URL.Query().Has("list-type") {
				next.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(rec.Code)
			_, _ = w.Write(bytes.ReplaceAll(rec.Body.Bytes(), []byte("bad</Key>"), []byte("%FF</Key>")))
		})
	}}, nil)
	h.mk("bkt", storage.CreateBucketOptions{})
	native.SetListPage(h.st, 2)
	for i := range 10 {
		h.remotePut("nb-bkt", fmt.Sprintf("%02dbad", i), nil, nil)
	}
	h.remotePut("nb-bkt", "z", nil, nil)
	before := h.remote.Requests.Load()
	r, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1})
	if err != nil || !r.IsTruncated || len(r.Objects) != 0 || r.NextAfter == "" || h.remote.Requests.Load()-before != 4 {
		t.Fatalf("hidden %+v %v", r, err)
	}
	next, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, After: r.NextAfter})
	if err != nil || len(next.Objects) != 1 || next.Objects[0].Key != "z" {
		t.Fatalf("resume %+v %v", next, err)
	}
}

func TestHiddenPrefixRootKeepsChildren(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 2)
	for range 20 {
		h.remotePut("nb-bkt", "a/", nil, nil)
	}
	if _, err := h.DeleteObject(t.Context(), "bkt", "a/", ""); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a/file", "z"} {
		h.remotePut("nb-bkt", k, nil, nil)
	}
	before := h.remote.Requests.Load()
	r, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, Delimiter: "/"})
	if err != nil || !r.IsTruncated || len(r.CommonPrefixes) != 1 || r.CommonPrefixes[0] != "a/" || h.remote.Requests.Load()-before > 4 {
		t.Fatalf("prefix %+v %v", r, err)
	}
}

func TestBudgetManyRoots(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 2)
	for i := range 8 {
		k := fmt.Sprintf("a%d/", i)
		h.remotePut("nb-bkt", k, nil, nil)
		if _, err := h.DeleteObject(t.Context(), "bkt", k, ""); err != nil {
			t.Fatal(err)
		}
	}
	h.remotePut("nb-bkt", "a7/child", nil, nil)
	after := ""
	for range 10 {
		a, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, Delimiter: "/", After: after})
		if err != nil {
			t.Fatalf("after=%q %+v err=%v", after, a, err)
		}
		if len(a.CommonPrefixes) == 1 && a.CommonPrefixes[0] == "a7/" {
			return
		}
		if !a.IsTruncated || a.NextAfter <= after {
			t.Fatalf("lost child %+v", a)
		}
		after = a.NextAfter
	}
	t.Error("no child after 10 pages")
}
func TestBudgetHiddenChild(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 2)
	for range 20 {
		h.remotePut("nb-bkt", "a/a", nil, nil)
	}
	if _, err := h.DeleteObject(t.Context(), "bkt", "a/a", ""); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a/z", "b"} {
		h.remotePut("nb-bkt", k, nil, nil)
	}
	after := ""
	for range 5 {
		a, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, Delimiter: "/", After: after})
		if err != nil {
			t.Fatalf("after=%q %+v err=%v", after, a, err)
		}
		if after == "" && (len(a.CommonPrefixes) != 1 || a.CommonPrefixes[0] != "a/") {
			t.Fatalf("lost group: %+v", a)
		}
		if !a.IsTruncated {
			return
		}
		if a.NextAfter <= after {
			t.Fatalf("backwards marker: %q to %q", after, a.NextAfter)
		}
		after = a.NextAfter
	}
	t.Fatal("pagination did not terminate")
}

func TestBudgetHiddenSiblings(t *testing.T) {
	h := newHarness(t, s3clienttest.Options{}, nil)
	h.mkVersioned("bkt")
	native.SetListPage(h.st, 2)
	for i := range 6 {
		k := fmt.Sprintf("a/%d", i)
		h.remotePut("nb-bkt", k, nil, nil)
		if _, err := h.DeleteObject(t.Context(), "bkt", k, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"a/z", "b"} {
		h.remotePut("nb-bkt", k, nil, nil)
	}
	before := h.remote.Requests.Load()
	r, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, Delimiter: "/"})
	if err != nil || len(r.CommonPrefixes) != 1 || r.NextAfter != "a/" || h.remote.Requests.Load()-before > 4 {
		t.Fatalf("group: %+v %v", r, err)
	}
	next, err := storage.ListObjects(t.Context(), h, "bkt", storage.ListParams{MaxKeys: 1, Delimiter: "/", After: r.NextAfter})
	if err != nil || len(next.Objects) != 1 || next.Objects[0].Key != "b" {
		t.Fatalf("resume: %+v %v", next, err)
	}
}
