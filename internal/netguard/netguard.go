// Package netguard holds the address guard of gos3's outgoing connections
// to addresses an administrator or a remote party chose: discovery probes,
// the admin relay, s3 backings (internal/s3client) and the backing self
// check. It refuses cloud metadata services and unspecified, multicast and
// broadcast addresses, also in their IPv4-mapped, IPv4-compatible and
// NAT64 forms. Loopback, private and other link-local addresses stay
// allowed: LAN and zeroconf deployments use them.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

// ErrBlockedAddress is returned (wrapped) when a connection target is, or
// resolves to, an address gos3 never contacts: cloud metadata services and
// unspecified, multicast and broadcast addresses.
var ErrBlockedAddress = errors.New("address not allowed")

// metadataAddrs are the instance metadata endpoints of the big clouds (AWS
// IMDS and the ECS/EKS credential endpoints, the EKS Pod Identity agent
// also over IPv6; GCP, Azure, OCI and OpenStack
// share 169.254.169.254; GCP's IPv6 endpoint; Tencent Cloud; the Azure
// WireServer; OCI's legacy endpoint; Alibaba uses 100.100.100.200). It
// matches the standalone UI's list (web/server/utils/discovery/netguard.ts).
// Other link-local addresses stay allowed: zeroconf networks use them.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("169.254.170.2"),
	netip.MustParseAddr("169.254.170.23"),
	netip.MustParseAddr("169.254.0.23"),
	netip.MustParseAddr("168.63.129.16"),
	netip.MustParseAddr("192.0.0.192"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("fd00:ec2::23"),
	netip.MustParseAddr("fd20:ce::254"),
	netip.MustParseAddr("100.100.100.200"),
}

// ipv4CompatPrefix holds the deprecated IPv4-compatible IPv6 addresses
// (RFC 4291 §2.5.5.1), checked like NAT64 addresses.
var ipv4CompatPrefix = netip.MustParsePrefix("::/96")

// nat64Prefixes are the well-known NAT64 prefix and the local-use NAT64
// prefix (RFC 8215): an address in them reaches the IPv4 address in its
// low 32 bits.
var nat64Prefixes = []netip.Prefix{
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

// Blocked reports whether gos3 must never connect to ip: metadata
// addresses, unspecified addresses (including 0.0.0.0/8), multicast
// addresses and the IPv4 limited broadcast address, also in their
// IPv4-mapped, IPv4-compatible and NAT64 forms. The invalid Addr is
// blocked too.
func Blocked(ip netip.Addr) bool {
	ip = ip.WithZone("").Unmap()
	// NAT64 and deprecated IPv4-compatible (::a.b.c.d; not :: or ::1)
	// addresses reach the IPv4 address in their low 32 bits.
	compat := ipv4CompatPrefix.Contains(ip) && ip != netip.IPv6Unspecified() && ip != netip.IPv6Loopback()
	if compat || slices.ContainsFunc(nat64Prefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		b := ip.As16()
		if Blocked(netip.AddrFrom4([4]byte(b[12:]))) {
			return true
		}
	}
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsMulticast():
		return true
	case ip.Is4() && ip.As4()[0] == 0: // 0.0.0.0/8, "this network"
		return true
	case ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return true
	}
	return slices.Contains(metadataAddrs, ip)
}

// CheckIP returns an error wrapping ErrBlockedAddress when ip is Blocked.
func CheckIP(ip netip.Addr) error {
	if Blocked(ip) {
		return fmt.Errorf("%w: %s is a cloud metadata, unspecified, multicast or broadcast address", ErrBlockedAddress, ip)
	}
	return nil
}

// CheckDial is a net.Dialer ControlContext hook. It runs for every
// connection attempt with the resolved "ip:port", after any DNS lookup, so
// a name that resolves to a blocked address is refused as well as a
// literal one. Behind an HTTP proxy it sees only the proxy's address; see
// CheckHost.
func CheckDial(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		if len(address) > 64 {
			address = address[:64]
		}
		return fmt.Errorf("%w: unexpected dial address %q", ErrBlockedAddress, address)
	}
	return CheckIP(ap.Addr())
}

// DialContext returns d.DialContext guarded by CheckDial (set as d's
// ControlContext) and by a check of a literal host before dialing: on
// some systems (Windows, for one) Go dials the local system for an
// unspecified address before the Control hook sees it.
func DialContext(d *net.Dialer) func(ctx context.Context, network, address string) (net.Conn, error) {
	d.ControlContext = CheckDial
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, _, err := net.SplitHostPort(address); err == nil {
			if err := CheckHost(ctx, host, nil); err != nil {
				return nil, &net.OpError{Op: "dial", Net: network, Err: err}
			}
		}
		return d.DialContext(ctx, network, address)
	}
}

// LookupFunc resolves a host name to its addresses.
type LookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

// LookupIP resolves host with the default resolver.
func LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// CheckHost refuses host (a URL's Hostname: an IP literal or a DNS name)
// when it is a blocked IP literal or, with a lookup function, when any
// address it resolves to is blocked. It is a one-time check of a name,
// for connections the dial hook cannot see, such as those made through an
// HTTP proxy; it cannot cover later DNS answers or other names the proxy
// is asked for. Lookup failures are returned as they are (not wrapping
// ErrBlockedAddress).
func CheckHost(ctx context.Context, host string, lookup LookupFunc) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		return CheckIP(ip)
	}
	if lookup == nil {
		return nil
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if err := CheckIP(ip); err != nil {
			return fmt.Errorf("%s: %w", host, err)
		}
	}
	return nil
}
