package s3client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/seanmmitchell/gos3/internal/netguard"
	"github.com/seanmmitchell/gos3/internal/s3client"
)

// The default HTTP client never connects to a cloud metadata service or
// an unspecified address (GHSA-ppmr-fp9g-q6q6): such an endpoint fails at
// once with netguard.ErrBlockedAddress and is not retried, while a
// loopback endpoint still works.
func TestDefaultClientRefusesBlockedAddresses(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	newClient := func(endpoint string) *s3client.Client {
		t.Helper()
		c, err := s3client.New(s3client.Config{Endpoint: endpoint, AccessKey: "AK", SecretKey: "SK", PathStyle: true})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, endpoint := range []string{
		"http://169.254.169.254",
		"http://[::ffff:169.254.169.254]",
		"http://[fd00:ec2::254]",
		"http://0.0.0.0:" + u.Port(),
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		start := time.Now()
		err := newClient(endpoint).HeadBucket(ctx, "latest")
		cancel()
		if !errors.Is(err, netguard.ErrBlockedAddress) {
			t.Errorf("%s: err = %v, want ErrBlockedAddress", endpoint, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: refused after %v, want at once without retries", endpoint, d)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the listener behind 0.0.0.0 got %d requests", n)
	}
	if err := newClient(srv.URL).HeadBucket(context.Background(), "latest"); err != nil {
		t.Fatalf("loopback endpoint: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("loopback endpoint: %d requests, want 1", hits.Load())
	}
}
