package s3client_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seanmmitchell/gos3/internal/s3client"
)

func TestListResponseBounds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var entries string
		switch {
		case q.Get("prefix") == "big":
			w.(http.Flusher).Flush()
			io.WriteString(w, "<ListBucketResult/>")
			for range 257 {
				if _, err := io.WriteString(w, strings.Repeat(" ", 65536)); err != nil {
					return
				}
			}
			return
		case q.Get("prefix") == "error":
			io.WriteString(w, "<Error><Code>SlowDown</Code><Message>busy</Message></Error>")
			return
		case q.Has("versions"):
			entries = "<Version/><DeleteMarker/>"
		case q.Has("uploads"):
			entries = "<Upload/><Upload/>"
		case q.Has("uploadId"):
			entries = "<Part/><Part/>"
		case q.Get("prefix") == "default":
			entries = strings.Repeat("<Contents/>", 1001)
		default:
			entries = "<Contents/><CommonPrefixes/>"
		}
		io.WriteString(w, "<Result>"+entries+"</Result>")
	}))
	defer srv.Close()
	c := newClient(t, srv.URL, "us-east-1")
	ctx := t.Context()
	check := func(err error, want string) {
		t.Helper()
		var remote *s3client.Error
		if !errors.As(err, &remote) || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	_, err := c.ListObjectsV2(ctx, "bucket", s3client.ListInput{MaxKeys: 1})
	check(err, "page size")
	_, err = c.ListObjectVersions(ctx, "bucket", s3client.VersionListInput{MaxKeys: 1})
	check(err, "page size")
	_, err = c.ListMultipartUploads(ctx, "bucket", s3client.ListUploadsInput{MaxUploads: 1})
	check(err, "page size")
	_, err = c.ListParts(ctx, "bucket", "key", "id", 0, 1)
	check(err, "page size")
	_, err = c.ListObjectsV2(ctx, "bucket", s3client.ListInput{Prefix: "default"})
	check(err, "page size")
	_, err = c.ListObjectsV2(ctx, "bucket", s3client.ListInput{Prefix: "big"})
	check(err, "too large")
	_, err = c.ListObjectsV2(ctx, "bucket", s3client.ListInput{Prefix: "error"})
	if !s3client.IsCode(err, "SlowDown") {
		t.Fatalf("lost error code: %v", err)
	}
}
