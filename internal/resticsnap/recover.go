package resticsnap

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/seanmmitchell/gos3/internal/filelock"
)

// recoverStages runs before publishing the Service or starting any jobs.
// Only enumerate the configured private root. A path from scheduler state
// alone is never authority to remove files elsewhere.
func (s *Service) recoverStages() error {
	if s.tempStage {
		return s.recoverTemporary()
	}
	if _, err := os.Lstat(s.stageDir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	root, err := s.ensureStageRoot()
	if err != nil {
		return err
	}
	refs := map[string]string{}
	for name, st := range s.state {
		if st.Stage != "" {
			refs[filepath.Clean(st.Stage)] = name
		}
	}
	groups, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var failures []error
	for _, group := range groups {
		if !group.IsDir() || len(group.Name()) != 16 {
			continue
		}
		if _, err := hex.DecodeString(group.Name()); err != nil {
			continue
		}
		base := filepath.Join(root, group.Name())
		dirs, err := os.ReadDir(base)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, d := range dirs {
			if !d.IsDir() || safeName(d.Name()) != d.Name() {
				continue
			}
			dir := filepath.Join(base, d.Name())
			if err := s.recoverStage(root, dir, refs[dir]); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func (s *Service) recoverStage(root, dir, bucket string) error {
	lock := s.stageLock(dir)
	if !lock.TryLock() {
		return nil
	}
	defer lock.Unlock()
	if bucket == "" {
		return os.RemoveAll(dir)
	}
	path := filepath.Join(dir, "stamp.json")
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Size() < 1<<20 {
		var st stamp
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &st) == nil && st.Snapshot != "" && st.Bucket == bucket && st.Repository != "" && stagePath(root, st.Repository, st.BucketID, bucket) == dir {
			return os.RemoveAll(filepath.Join(dir, "work"))
		}
	}
	return errors.Join(os.RemoveAll(filepath.Join(dir, "tree")), os.RemoveAll(filepath.Join(dir, "work")), os.RemoveAll(path))
}

const tempPrefix = "gos3-restic-stage-"

func tempParent() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(cache, "gos3-restic-stages")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return root, checkPrivateDir(root, true)
}

// Lock a sibling before publishing the temporary directory. The OS releases
// this lease on process exit, including a crash. The lock lives outside the
// tree so Windows can remove the directory while the lease is held.
func (s *Service) makeTemporary() error {
	parent, err := tempParent()
	if err != nil {
		return err
	}
	dir := filepath.Join(parent, tempPrefix+rand.Text())
	lease, err := filelock.Open(dir + ".lock")
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		releaseLease(lease)
		return err
	}
	s.stageDir, s.stageLease = dir, lease
	return nil
}
func releaseLease(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

func (s *Service) recoverTemporary() error {
	if !filelock.Supported {
		return nil
	}
	parent, err := tempParent()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	var failures []error
	for _, d := range entries {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), tempPrefix) {
			continue
		}
		dir := filepath.Join(parent, d.Name())
		if fi, err := os.Lstat(dir + ".lock"); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		lease, err := filelock.Open(dir + ".lock")
		if errors.Is(err, filelock.ErrLocked) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			failures = append(failures, err)
			_ = lease.Close()
		} else {
			releaseLease(lease)
		}
	}
	return errors.Join(failures...)
}
