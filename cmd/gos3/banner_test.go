package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/seanmmitchell/gos3/internal/config"
	"github.com/seanmmitchell/gos3/internal/server"
)

// TestServeGeneratedSecretNotInOutput: a generated root secret key is never
// written to the log, and the banner shows it only on a terminal. Without a
// terminal (docker, journald, Kubernetes collect the output) an ephemeral
// server writes its temporary keys to a private file, named in the banner
// and removed on exit.
func TestServeGeneratedSecretNotInOutput(t *testing.T) {
	clearEnv(t)
	ready := make(chan *server.Server, 1)
	onServerReady = func(s *server.Server) { ready <- s }
	defer func() { onServerReady = nil }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"serve", "--address", "127.0.0.1:0", "--backend", "memory", "--no-discovery"}, &bytes.Buffer{}, &stderr)
	}()
	var srv *server.Server
	select {
	case srv = <-ready:
	case code := <-done:
		t.Fatalf("serve exited with %d: %s", code, stderr.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("serve not ready: %s", stderr.String())
	}
	_, sk := srv.RootCredentials()
	out := stderr.String()
	if strings.Contains(out, sk) {
		t.Fatalf("generated secret key in the output:\n%s", out)
	}
	m := regexp.MustCompile(`temporary, in (\S+) until`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("banner does not name the credentials file:\n%s", out)
	}
	data, err := os.ReadFile(m[1])
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]string
	if err := json.Unmarshal(data, &keys); err != nil || keys["secretKey"] != sk {
		t.Fatalf("credentials file %s: %s %v", m[1], data, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	if _, err := os.Stat(m[1]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("credentials file left behind: %v", err)
	}
}

func TestStorageSummary(t *testing.T) {
	s3 := &config.S3Config{Endpoint: "http://minio:9000", HomeBucket: "bk", HomePrefix: "gos3/"}
	nat := &config.S3Config{Endpoint: "https://s3.example.com", HomeBucket: "meta", DefaultKind: config.BucketKindNative}
	local := &config.S3Config{Endpoint: "https://s3.example.com"}
	state := filepath.FromSlash("/state")
	records := filepath.Join(state, config.SystemDirName, "s3", "default")
	for _, tc := range []struct {
		backend, path string
		s3            *config.S3Config
		want          string
	}{
		{config.BackendFS, "/data", nil, "fs at /data"},
		{config.BackendMemory, "/state", nil, "memory (ephemeral objects; system state in /state)"},
		{config.BackendMemory, "", nil, "memory (ephemeral: everything is lost on exit)"},
		{config.BackendS3, "/state", s3, "s3 at http://minio:9000 home bk/gos3/ (default kind wrapped); system state in /state"},
		{config.BackendS3, "", nat, "s3 at https://s3.example.com home meta/ (default kind native); system state ephemeral (IAM users, settings, placements and live backings are lost on exit)"},
		{config.BackendS3, state, local, "s3 at https://s3.example.com (records in " + records + "; default kind native); system state in " + state},
	} {
		if got := storageSummary(tc.backend, tc.path, tc.s3); got != tc.want {
			t.Errorf("storageSummary(%s, %q) = %q, want %q", tc.backend, tc.path, got, tc.want)
		}
	}
}

func TestTerminalBannerModes(t *testing.T) {
	clearEnv(t)
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Fatal("null device treated as a terminal")
	}
	for _, mode := range []string{"--json", "--quiet", "--json error", "--quiet error", "banner"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var stderr syncBuffer
			args := []string{"--address", "127.0.0.1:0", "--backend", "memory", "--no-discovery"}
			if mode != "banner" {
				flag, level, _ := strings.Cut(mode, " ")
				args = append(args, flag)
				if level != "" {
					args = append(args, "--log-level", level)
				}
			}
			checked := make(chan bool, 1)
			onServerReady = func(s *server.Server) {
				defer cancel()
				_, secret := s.RootCredentials()
				out := stderr.String()
				if mode == "banner" {
					checked <- strings.Contains(out, secret)
					return
				}
				if strings.Contains(out, secret) {
					checked <- false
					return
				}
				var path string
				if strings.HasPrefix(mode, "--json") {
					for _, line := range strings.Split(out, "\n") {
						var msg struct{ CredentialsFile string }
						if json.Unmarshal([]byte(line), &msg) == nil && msg.CredentialsFile != "" {
							path = msg.CredentialsFile
						}
					}
				} else {
					for _, line := range strings.Split(out, "\n") {
						if _, v, ok := strings.Cut(line, "file="); ok {
							path = strings.Trim(v, "\"")
							if strings.HasPrefix(v, "\"") {
								_ = json.Unmarshal([]byte(v), &path)
							}
						}
					}
				}
				data, err := os.ReadFile(path)
				var keys map[string]string
				checked <- err == nil && json.Unmarshal(data, &keys) == nil && keys["secretKey"] == secret
			}
			defer func() { onServerReady = nil }()
			if err := serveWithTerminal(ctx, args, &bytes.Buffer{}, &stderr, true); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			select {
			case ok := <-checked:
				if !ok {
					t.Fatal("missing credentials or unexpected disclosure")
				}
			default:
				t.Fatal("server did not reach ready")
			}
		})
	}
}
