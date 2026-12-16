package restic

import (
	"errors"
	"os/exec"
	"testing"
)

func TestMigrateBucketPassword(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic required")
	}
	ctx := t.Context()
	rt := &Runtime{}
	loc, _ := localRepo(t)
	store := &memRecords{}
	if err := rt.Prepare(ctx, "bucket", loc, store); err != nil {
		t.Fatal(err)
	}
	master := []byte("0123456789abcdef0123456789abcdef")
	stop := errors.New("record update interrupted")
	if err := rt.MigrateBucketPassword(ctx, loc, master, "bucket", func(string) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("before save: %v", err)
	}
	if k, err := rt.currentKey(ctx, loc); err != nil || k == "" {
		t.Fatal("lost legacy access", err)
	}
	var next string
	save := func(p string) error { next = p; return nil }
	if err := rt.MigrateBucketPassword(ctx, loc, master, "bucket", save); err != nil {
		t.Fatal(err)
	}
	if k, err := rt.currentKey(ctx, loc); err != nil || k != "" {
		t.Fatal("legacy key retained", err)
	}
	loc.Password, loc.KDF = next, BucketKDF
	if k, err := rt.currentKey(ctx, loc); err != nil || k == "" {
		t.Fatal("new key unusable", err)
	}
	if err := rt.MigrateBucketPassword(ctx, loc, master, "bucket", save); err != nil {
		t.Fatal(err)
	}
}
