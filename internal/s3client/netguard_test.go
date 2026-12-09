package s3client_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/seanmmitchell/gos3/internal/netguard"
	"github.com/seanmmitchell/gos3/internal/s3client"
)

// A refused dial is not retried: one dial attempt per request even with
// the default four attempts, while an ordinary transport error is retried.
func TestBlockedDialNotRetried(t *testing.T) {
	var dials atomic.Int32
	guarded := netguard.DialContext(&net.Dialer{Timeout: 2 * time.Second})
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return guarded(ctx, network, address)
	}
	defer tr.CloseIdleConnections()
	newClient := func(endpoint string) *s3client.Client {
		t.Helper()
		c, err := s3client.New(s3client.Config{Endpoint: endpoint, AccessKey: "AK", SecretKey: "SK", PathStyle: true, HTTPClient: &http.Client{Transport: tr}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := newClient("http://169.254.169.254").HeadBucket(ctx, "latest"); !errors.Is(err, netguard.ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("blocked endpoint: %d dial attempts, want 1 (no retries)", n)
	}
	// Control: a refused connection to a closed loopback port is retried.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	dials.Store(0)
	if err := newClient("http://"+closed).HeadBucket(ctx, "latest"); err == nil || errors.Is(err, netguard.ErrBlockedAddress) {
		t.Fatalf("closed port: err = %v, want a connection error", err)
	}
	if n := dials.Load(); n < 2 {
		t.Fatalf("closed port: %d dial attempts, want retries", n)
	}
}

// The default HTTP client never connects to a cloud metadata service or
// an unspecified address (GHSA-ppmr-fp9g-q6q6): such an endpoint fails
// with netguard.ErrBlockedAddress (TestBlockedDialNotRetried checks that
// it is not retried), while a loopback endpoint still works.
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
