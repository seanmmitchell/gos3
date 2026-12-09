package netguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestBlocked(t *testing.T) {
	for _, s := range []string{
		"169.254.169.254", "169.254.170.2", "169.254.170.23", "fd00:ec2::254", "100.100.100.200",
		"169.254.0.23", "168.63.129.16", "192.0.0.192", "fd20:ce::254", "::ffff:168.63.129.16",
		"::ffff:169.254.169.254", "64:ff9b::a9fe:a9fe", "fd00:ec2::254%eth0",
		"fd00:ec2::23", "fd00:ec2::23%eth0", "::ffff:169.254.170.23", "64:ff9b::a9fe:aa17",
		"64:ff9b:1::a9fe:a9fe", "64:ff9b:1:abcd::a9fe:a9fe", "64:ff9b:1::c000:c0",
		"::169.254.169.254", "::a9fe:a9fe", "::168.63.129.16",
		"0.0.0.0", "0.1.2.3", "::", "::ffff:0.0.0.0",
		"224.0.0.251", "239.255.73.83", "ff02::fb", "ff05::1",
		"255.255.255.255",
	} {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s not blocked", s)
		}
	}
	for _, s := range []string{
		"127.0.0.1", "::1", "10.0.0.5", "192.168.1.20", "169.254.10.20", "169.254.169.253",
		"fe80::1%eth0", "fd00:ec2::253", "100.100.100.201", "8.8.8.8", "2001:db8::1", "10.0.0.255",
		"fd20:ce::253", "168.63.129.17", "64:ff9b:1::a00:5", "64:ff9b:2::a9fe:a9fe",
		"::10.0.0.5", "::1:a9fe:a9fe", "fd00:ec2::22", "169.254.170.22",
	} {
		if Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
	if Blocked(netip.Addr{}) != true {
		t.Error("invalid address not blocked")
	}
}

func TestCheckDial(t *testing.T) {
	for addr, blocked := range map[string]bool{
		"169.254.169.254:80":          true,
		"[::ffff:169.254.169.254]:80": true,
		"[fd00:ec2::254]:80":          true,
		"0.0.0.0:9000":                true,
		"[ff02::fb]:5353":             true,
		"not an address":              true,
		"127.0.0.1:9000":              false,
		"[fe80::1%eth0]:9000":         false,
	} {
		if err := CheckDial(context.Background(), "tcp", addr, nil); (err != nil) != blocked || (err != nil && !errors.Is(err, ErrBlockedAddress)) {
			t.Errorf("CheckDial(%q) = %v, want blocked=%v", addr, err, blocked)
		}
	}
}

// CheckHost refuses blocked literals without a lookup and names that
// resolve to a blocked address; lookup failures are passed through.
func TestCheckHost(t *testing.T) {
	ctx := context.Background()
	lookup := func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "imds.example":
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}, nil
		case "minio.lan":
			return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil
		}
		return nil, errors.New("no such host")
	}
	for _, host := range []string{"169.254.169.254", "::ffff:169.254.169.254", "0.0.0.0", "fd00:ec2::254"} {
		if err := CheckHost(ctx, host, nil); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("CheckHost(%q, nil) = %v, want ErrBlockedAddress", host, err)
		}
	}
	for _, host := range []string{"127.0.0.1", "::1", "192.168.1.20", "minio.lan", "imds.example"} {
		if err := CheckHost(ctx, host, nil); err != nil {
			t.Errorf("CheckHost(%q, nil) = %v", host, err)
		}
	}
	if err := CheckHost(ctx, "imds.example", lookup); !errors.Is(err, ErrBlockedAddress) {
		t.Errorf("CheckHost(imds.example) = %v, want ErrBlockedAddress", err)
	}
	if err := CheckHost(ctx, "minio.lan", lookup); err != nil {
		t.Errorf("CheckHost(minio.lan) = %v", err)
	}
	if err := CheckHost(ctx, "unknown.example", lookup); err == nil || errors.Is(err, ErrBlockedAddress) {
		t.Errorf("CheckHost(unknown.example) = %v, want the lookup error", err)
	}
}

// DialContext refuses blocked addresses before connecting, also an
// unspecified address that some systems would turn into loopback before
// the Control hook runs, and still dials loopback.
func TestDialContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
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
	dial := DialContext(&net.Dialer{Timeout: 2 * time.Second})
	for _, addr := range []string{"0.0.0.0:" + port, "[::]:" + port, "169.254.169.254:80", "[::ffff:169.254.169.254]:80"} {
		if c, err := dial(context.Background(), "tcp", addr); !errors.Is(err, ErrBlockedAddress) {
			if c != nil {
				_ = c.Close()
			}
			t.Errorf("dial %s: %v, want ErrBlockedAddress", addr, err)
		}
	}
	c, err := dial(context.Background(), "tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatalf("dial loopback: %v", err)
	}
	_ = c.Close()
}
