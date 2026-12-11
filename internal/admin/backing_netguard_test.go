package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/seanmmitchell/gos3/internal/config"
	"github.com/seanmmitchell/gos3/internal/netguard"
)

// An s3 backing endpoint that is, or resolves to, a cloud metadata or
// unspecified address is refused before anything connects to it, and the
// self check's identity request never connects there either
// (GHSA-ppmr-fp9g-q6q6). Loopback and LAN endpoints still pass.
func TestBackingEndpointAddressGuard(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.NotFound(w, nil)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	unspecified := "http://0.0.0.0:" + u.Port()

	orig := lookupBackingHost
	t.Cleanup(func() { lookupBackingHost = orig })
	lookupBackingHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "imds.example":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		case "minio.lan":
			return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil
		}
		return nil, errors.New("no such host")
	}

	ctx := context.Background()
	for _, endpoint := range []string{"http://169.254.169.254", "http://[::ffff:169.254.169.254]", "http://imds.example:9000", unspecified} {
		err := checkEndpointAddr(ctx, endpoint)
		if err == nil || !strings.Contains(err.Error(), "address not allowed") {
			t.Errorf("checkEndpointAddr(%s) = %v, want address not allowed", endpoint, err)
		}
	}
	for _, endpoint := range []string{srv.URL, "http://minio.lan:9000", "http://192.168.1.20:9000", "https://unresolvable.example"} {
		if err := checkEndpointAddr(ctx, endpoint); err != nil {
			t.Errorf("checkEndpointAddr(%s) = %v", endpoint, err)
		}
	}

	if _, err := fetchIdentity(ctx, unspecified); !errors.Is(err, netguard.ErrBlockedAddress) {
		t.Errorf("fetchIdentity(%s) = %v, want ErrBlockedAddress", unspecified, err)
	}
	if _, err := fetchIdentity(ctx, "http://169.254.169.254"); !errors.Is(err, netguard.ErrBlockedAddress) {
		t.Errorf("fetchIdentity(metadata) = %v, want ErrBlockedAddress", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the listener behind 0.0.0.0 got %d requests", n)
	}
	if _, err := fetchIdentity(ctx, srv.URL); err == nil || errors.Is(err, netguard.ErrBlockedAddress) || hits.Load() != 1 {
		t.Fatalf("fetchIdentity(loopback) = %v after %d requests, want a 404 after 1", err, hits.Load())
	}

	// PUT /backings/config refuses such a backing with 400.
	e, _ := newRouterEnv(t)
	for _, endpoint := range []string{unspecified, "http://imds.example"} {
		in := map[string]any{"backings": []config.BackingDefinition{{Name: "remote", Backend: config.BackendS3, S3: &config.S3Definition{
			Endpoint: endpoint, HomeBucket: "latest", AccessKey: "AK", SecretKey: "SK",
		}}}}
		msg := e.root("PUT", "/backings/config", in).expectError(t, 400, codeInvalidRequest)
		if !strings.Contains(msg, "address not allowed") {
			t.Errorf("PUT %s: message %q", endpoint, msg)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("the listener got %d requests, want 1", n)
	}
}
