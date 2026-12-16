package resticsnap

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/seanmmitchell/gos3/internal/filelock"
	"github.com/seanmmitchell/gos3/internal/storage/multi"
)

func stageFixture(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"tree", "work"} {
		path := filepath.Join(dir, d)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "object"), []byte("plaintext"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
func checkStagePath(t *testing.T, path string, present bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if present && err != nil || !present && !os.IsNotExist(err) {
		t.Fatalf("%s present=%v, err=%v", path, present, err)
	}
}

func TestCrashStageRecovery(t *testing.T) {
	const child = "GOS3_TEST_STAGE_CHILD"
	sys := os.Getenv(child)
	if sys == "" {
		sys = t.TempDir()
		cache := t.TempDir()
		for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
			t.Setenv(key, cache)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestCrashStageRecovery$")
		cmd.Env = append(os.Environ(), child+"="+sys)
		out, err := cmd.CombinedOutput()
		if ex, ok := err.(*exec.ExitError); !ok || ex.ExitCode() != 42 {
			t.Fatalf("child: %v %s", err, out)
		}
	}
	opts := Options{Router: &multi.Router{}, SystemDir: sys}
	root := filepath.Join(sys, "restic-stage")
	path := func(name string) string { return stagePath(root, "repo", "", name) }
	if os.Getenv(child) != "" {
		s, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range []string{"clean", "dirty", "orphan", "bad"} {
			dir := path(b)
			if b != "orphan" {
				s.updateState(b, func(st *bucketState) { st.Stage = dir })
			}
			stageFixture(t, dir)
		}
		data, _ := json.Marshal(stamp{Repository: "repo", Bucket: "clean", Snapshot: "id"})
		if err := os.WriteFile(filepath.Join(path("clean"), "stamp.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path("bad"), "stamp.json"), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		tmp, err := New(Options{Router: opts.Router})
		if err != nil {
			t.Fatal(err)
		}
		dir, err := tmp.ensureStageRoot()
		if err != nil {
			t.Fatal(err)
		}
		stageFixture(t, dir)
		if err := os.WriteFile(filepath.Join(sys, "temp"), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(42)
	}
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	for _, b := range []string{"dirty", "bad", "clean"} {
		checkStagePath(t, filepath.Join(path(b), "work"), false)
		checkStagePath(t, filepath.Join(path(b), "tree", "object"), b == "clean")
	}
	checkStagePath(t, path("orphan"), false)
	checkStagePath(t, filepath.Join(path("clean"), "stamp.json"), true)
	lock := s.stageLock(path("dirty"))
	lock.Lock()
	defer lock.Unlock()
	stageFixture(t, path("dirty"))
	if err := s.recoverStages(); err != nil {
		t.Fatal(err)
	}
	checkStagePath(t, filepath.Join(path("dirty"), "tree", "object"), true)
	tmp, err := New(Options{Router: opts.Router})
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Stop()
	dead, err := os.ReadFile(filepath.Join(sys, "temp"))
	if err != nil {
		t.Fatal(err)
	}
	if filelock.Supported {
		checkStagePath(t, string(dead), false)
	}
	live, err := tmp.ensureStageRoot()
	if err != nil {
		t.Fatal(err)
	}
	stageFixture(t, live)
	if _, err := New(Options{Router: opts.Router}); err != nil {
		t.Fatal(err)
	}
	checkStagePath(t, filepath.Join(live, "tree", "object"), true)
}

func TestCustomStageOwnership(t *testing.T) {
	sys := t.TempDir()
	root := filepath.Join(sys, "restic-stage")
	other := filepath.Join(root, "0123456789abcdef", "reports")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(other, "report.csv")
	if err := os.WriteFile(report, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Router: &multi.Router{}, SystemDir: sys}
	owner, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	checkStagePath(t, report, true)
	if !filelock.Supported {
		return
	}
	if _, err := owner.useStage(); err != nil {
		t.Fatal(err)
	}
	stage := stagePath(root, "repo", "", "live")
	stageFixture(t, stage)
	owner.Stop()
	opts.SystemDir = t.TempDir()
	opts.StageDir = root
	second, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Stop()
	if _, err := second.ensureStageRoot(); !errors.Is(err, filelock.ErrLocked) {
		t.Fatalf("shared stage: %v", err)
	}
	checkStagePath(t, filepath.Join(stage, "tree", "object"), true)
	owner.doneStage()
	if err := second.recoverStages(); err != nil {
		t.Fatal(err)
	}
	checkStagePath(t, stage, false)

	before := stagePath(t.TempDir(), "repo", "", "old")
	stageFixture(t, before)
	second.updateState("old", func(st *bucketState) { st.Stage = before })
	second.removeStage("old")
	checkStagePath(t, filepath.Join(before, "tree", "object"), true)
}
