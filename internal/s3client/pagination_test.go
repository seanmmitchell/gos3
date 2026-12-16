package s3client_test

import (
	"github.com/seanmmitchell/gos3/internal/s3client"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRejectRepeatedPages(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("versions") {
			io.WriteString(w, "<ListVersionsResult><IsTruncated>true</IsTruncated><NextKeyMarker>key</NextKeyMarker><NextVersionIdMarker>id</NextVersionIdMarker></ListVersionsResult>")
			return
		}
		n := calls.Add(1)
		if n > 3 {
			io.WriteString(w, "<ListBucketResult/>")
			return
		}
		token := "A"
		if n == 2 {
			token = "B"
		}
		io.WriteString(w, "<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>"+token+"</NextContinuationToken></ListBucketResult>")
	}))
	defer srv.Close()
	c := newClient(t, srv.URL, "us-east-1")
	err := c.Walk(t.Context(), "bucket", "", "", func(s3client.ObjectAttrs) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "repeated") || calls.Load() != 3 {
		t.Fatalf("walk: %v, %d requests", err, calls.Load())
	}
	for _, tc := range []struct {
		key, vid string
		ok       bool
	}{{"key", "id", false}, {"later", "", false}, {"key", "new", true}} {
		_, err := c.ListObjectVersions(t.Context(), "bucket", s3client.VersionListInput{KeyMarker: tc.key, VersionIDMarker: tc.vid})
		if (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
