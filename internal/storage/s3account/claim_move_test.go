package s3account

import (
	"context"
	"github.com/seanmmitchell/gos3/internal/s3client"
	"github.com/seanmmitchell/gos3/internal/s3client/s3clienttest"
	"github.com/seanmmitchell/gos3/internal/storage"
	"testing"
	"time"
)

type observedSwitch struct {
	NativeStore
	before func()
}

func (w *observedSwitch) SetClient(c *s3client.Client, n int64) {
	w.before()
	w.NativeStore.(NativeClientSetter).SetClient(c, n)
}

func TestMoveAccountClaims(t *testing.T) {
	r := s3clienttest.Start(t)
	r.CreateBucket(t, "home")
	registry := NewClaims()
	a := openReady(t, homeOptions(t, r, registry, "home", "p/q/"))
	proxy, _ := countingProxy(t, r)
	next := proxyConn(t, proxy)
	options := localOptions(t, r, registry, t.TempDir())
	options.Name = "other"
	options.Conn = next
	b := openReady(t, options)
	ctx := t.Context()
	rel, err := registry.Claim(Claim{Backing: "other", Endpoint: next.Endpoint, Role: RoleNative, Location: Location{Bucket: "home"}})
	noErr(t, "block", err)
	_, err = a.PrepareConnection(ctx, next)
	wantErr(t, "conflict", err, ErrClaimed)
	rel()
	plan, finish := storage.WithPreparation(ctx)
	_, err = a.PrepareConnection(plan, next)
	noErr(t, "abandoned", err)
	finish()
	if len(registry.Holders(next.Endpoint, "home")) != 0 {
		t.Fatal("leaked plan reservation")
	}
	temp, cancel := context.WithCancel(ctx)
	_, err = a.PrepareConnection(temp, next)
	noErr(t, "temporary", err)
	cancel()
	deadline := time.Now().Add(time.Second)
	for len(registry.Holders(next.Endpoint, "home")) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("leaked reservation")
		}
		time.Sleep(time.Millisecond)
	}
	commit, err := a.PrepareConnection(ctx, next)
	noErr(t, "prepare", err)
	if len(registry.Holders(r.URL, "home")) != 1 || len(registry.Holders(next.Endpoint, "home")) != 1 {
		t.Fatal("both endpoints must be reserved")
	}
	late, err := a.claim(Location{Bucket: "late"}, RoleNative, "late")
	noErr(t, "late", err)
	called := false
	a.mu.Lock()
	a.nat = &observedSwitch{a.nat, func() {
		called = true
		if len(registry.Holders(r.URL, "home")) != 1 || len(registry.Holders(next.Endpoint, "home")) != 1 {
			t.Error("reservation lost while switching clients")
		}
	}}
	a.mu.Unlock()
	commit()
	if !called {
		t.Fatal("native client was not switched")
	}
	if len(registry.Holders(r.URL, "home")) != 0 || len(registry.Holders(next.Endpoint, "home")) != 1 || len(registry.Holders(next.Endpoint, "late")) != 1 {
		t.Fatal("claims did not move")
	}
	_, err = b.CheckAdoptable(ctx, "home")
	wantErr(t, "adopt", err, ErrClaimed)
	_, err = b.AddContainer(ctx, ContainerSpec{Bucket: "home", Prefix: "p/"})
	wantErr(t, "container", err, ErrClaimed)
	late()
	late()
	if len(registry.Holders(next.Endpoint, "late")) != 0 {
		t.Fatal("stale release")
	}
	bare := testConn(t, r)
	bare.Endpoint = ""
	bare.AccessKey = ""
	bare.SecretKey = ""
	back, err := a.PrepareConnection(ctx, bare)
	noErr(t, "bare client", err)
	back()
	if len(registry.Holders(r.URL, "home")) != 1 || len(registry.Holders(next.Endpoint, "home")) != 0 {
		t.Fatal("bare client claims did not follow active service")
	}
	noErr(t, "close", a.Close())
	if len(registry.Holders(r.URL, "home")) != 0 {
		t.Fatal("leaked home")
	}
}

func TestHoldOldClaimsThroughSwitch(t *testing.T) {
	r := s3clienttest.Start(t)
	registry := NewClaims()
	a := openReady(t, localOptions(t, r, registry, t.TempDir()))
	release, err := a.claim(Location{Bucket: "remote"}, RoleNative, "native")
	noErr(t, "claim", err)
	defer release()
	start, err := a.reserveEndpoint(t.Context(), "https://new.example.test")
	noErr(t, "prepare", err)
	finish := start()
	if finish == nil {
		t.Fatal("commit canceled")
	}
	if len(registry.Holders(r.URL, "remote")) != 1 {
		t.Fatal("old claim released during switch")
	}
	finish()
	if len(registry.Holders(r.URL, "remote")) != 0 {
		t.Fatal("old claim remained after switch")
	}
}
