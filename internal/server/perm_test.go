package server

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/seanmmitchell/gos3/internal/config"
	"github.com/seanmmitchell/gos3/internal/iam"
)

// TestSystemDirPermissionsTightened: a system directory created or
// restored with group/other access (and the secret files in it) is made
// private at startup.
func TestSystemDirPermissionsTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no mode bits on Windows (see config.RestrictDir)")
	}
	data := t.TempDir()
	sys := filepath.Join(data, config.SystemDirName)
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{sys: 0o700}
	for _, file := range []string{config.SettingsFileName, config.RootCredentialsFileName, iam.FileName, config.BackingsFileName} {
		p := filepath.Join(sys, file)
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		modes[p] = 0o600
	}
	tightenSystemPerms(sys, testLogger(t))
	for p, want := range modes {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s: mode %v, want %v", p, got, want)
		}
	}
}
