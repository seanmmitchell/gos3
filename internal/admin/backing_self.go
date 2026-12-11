package admin

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/seanmmitchell/gos3/internal/discovery"
	"github.com/seanmmitchell/gos3/internal/netguard"
	"github.com/seanmmitchell/gos3/internal/storage"
)

// selfProbeTimeout bounds checkNotSelf's identity request.
const selfProbeTimeout = 5 * time.Second

// identityClient fetches identity documents for checkNotSelf: like the s3
// backings' client (internal/s3client) it uses environment proxies and
// never connects to an address netguard refuses, and it never follows
// redirects.
var identityClient = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = netguard.DialContext(&net.Dialer{Timeout: selfProbeTimeout, KeepAlive: 30 * time.Second})
	return &http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}()

// lookupBackingHost resolves the host of an s3 backing endpoint for
// checkEndpointAddr (replaced in tests).
var lookupBackingHost netguard.LookupFunc = netguard.LookupIP

// checkEndpointAddr refuses (400) an S3 endpoint whose host is, or
// resolves to, a cloud metadata, unspecified, multicast or broadcast
// address. The backings' client checks every connection it makes as well,
// but behind an HTTP proxy it only sees the proxy's address, and this
// check covers only the endpoint host at the time of the change (not the
// <bucket>.<host> names of virtual-hosted-style requests, nor later DNS
// answers); docs/security.md tells operators to make such a proxy refuse
// metadata addresses. A host that cannot be resolved passes: connecting
// to it fails later anyway.
func checkEndpointAddr(ctx context.Context, endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return nil // config validation names the problem
	}
	ctx, cancel := context.WithTimeout(ctx, selfProbeTimeout)
	defer cancel()
	if err := netguard.CheckHost(ctx, u.Hostname(), lookupBackingHost); errors.Is(err, netguard.ErrBlockedAddress) {
		return badRequest("s3 endpoint %q: %v", u.Redacted(), err)
	}
	return nil
}

// errBackingSelf refuses S3 storage on this server itself.
var errBackingSelf = badRequest("the S3 endpoint cannot be this gos3 server: its data would be stored back into this server. Use another S3 service.")

// checkNotSelf refuses an S3 endpoint that is this server, for storage
// gos3 itself writes through S3 (such as a backing on a remote S3
// service): its writes would land in buckets of the same server, possibly
// recursing. The endpoint is compared with the base URLs this server
// advertises and, as those may not cover proxies and DNS names, its
// GET /_gos3/info identity document is fetched and the server ID compared
// (best effort: an endpoint without a readable gos3 identity passes).
func (a *api) checkNotSelf(ctx context.Context, endpoint string) error {
	self := a.info()
	if self.ID == "" {
		return nil
	}
	want := originOf(endpoint)
	for _, u := range append([]string{self.Endpoints.S3}, self.Endpoints.All...) {
		if want != "" && originOf(u) == want {
			return errBackingSelf
		}
	}
	ctx, cancel := context.WithTimeout(ctx, selfProbeTimeout)
	defer cancel()
	info, err := fetchIdentity(ctx, endpoint)
	if err != nil {
		a.log.Debug("admin: S3 endpoint has no gos3 identity", "endpoint", endpoint, "err", err)
		return nil
	}
	if info.ID == self.ID {
		return errBackingSelf
	}
	return nil
}

// originOf returns "scheme://host:port" of an http(s) URL in lower case
// with the default port made explicit, or "" when raw is not one.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host + ":" + port
}

// fetchIdentity performs GET <base>/_gos3/info without following
// redirects and returns the validated identity document.
func fetchIdentity(ctx context.Context, base string) (discovery.Info, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(base, "/")+discovery.InfoPath, nil)
	if err != nil {
		return discovery.Info{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", storage.ResticUserAgent+"-check")
	resp, err := identityClient.Do(req)
	if err != nil {
		return discovery.Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return discovery.Info{}, errors.New(resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, discovery.MaxInfoSize+1))
	if err != nil {
		return discovery.Info{}, err
	}
	return discovery.ParseInfo(body)
}
