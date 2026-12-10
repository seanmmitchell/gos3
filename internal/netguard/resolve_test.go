package netguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// fakeDNS serves A and AAAA answers from records over UDP on loopback and
// returns a resolver that asks only it.
func fakeDNS(t *testing.T, records map[string]netip.Addr) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true, RCode: dnsmessage.RCodeSuccess})
			b.EnableCompression()
			_ = b.StartQuestions()
			_ = b.Question(q)
			_ = b.StartAnswers()
			rh := dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60}
			if ip, ok := records[q.Name.String()]; ok {
				switch {
				case q.Type == dnsmessage.TypeA && ip.Is4():
					_ = b.AResource(rh, dnsmessage.AResource{A: ip.As4()})
				case q.Type == dnsmessage.TypeAAAA && ip.Is6():
					_ = b.AAAAResource(rh, dnsmessage.AAAAResource{AAAA: ip.As16()})
				}
			}
			msg, err := b.Finish()
			if err != nil {
				continue
			}
			_, _ = pc.WriteTo(msg, from)
		}
	}()
	addr := pc.LocalAddr().String()
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp4", addr)
		},
	}
}

// A host name that resolves to a blocked address is refused by the dial
// hook after resolution: the literal pre-check in DialContext cannot see
// it. Without the ControlContext hook the dial would go on to the
// metadata address (GHSA-ppmr-fp9g-q6q6).
func TestDialContextRefusesResolvedName(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	resolver := fakeDNS(t, map[string]netip.Addr{
		"imds.gos3-test.":     netip.MustParseAddr("169.254.169.254"),
		"zero.gos3-test.":     netip.MustParseAddr("0.0.0.0"),
		"loopback.gos3-test.": netip.MustParseAddr("127.0.0.1"),
	})
	dial := DialContext(&net.Dialer{Timeout: 2 * time.Second, Resolver: resolver})
	blocked := []string{"imds.gos3-test:80"}
	// Go itself dials loopback for a resolved unspecified address on
	// Windows, AIX and OpenBSD before the hook runs (loopback is allowed);
	// elsewhere the hook refuses it.
	if runtime.GOOS != "windows" && runtime.GOOS != "aix" && runtime.GOOS != "openbsd" {
		blocked = append(blocked, "zero.gos3-test:"+port)
	}
	for _, addr := range blocked {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := dial(ctx, "tcp4", addr)
		cancel()
		if c != nil {
			_ = c.Close()
		}
		if !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("dial %s: %v, want ErrBlockedAddress", addr, err)
		}
	}
	// The resolver works: a name for an allowed address connects.
	c, err := dial(context.Background(), "tcp4", "loopback.gos3-test:"+port)
	if err != nil {
		t.Fatalf("dial loopback.gos3-test: %v", err)
	}
	_ = c.Close()
}
