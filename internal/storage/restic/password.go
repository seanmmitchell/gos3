package restic

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/seanmmitchell/gos3/internal/storage"
)

// BucketKDF identifies the password derivation used by new bucket repositories.
// Zero is reserved for legacy repositories and independent auxiliary keys.
const BucketKDF = 1

func BucketPassword(master []byte, id string, version int) (string, error) {
	if version == 0 {
		return PasswordFromKey(master), nil
	}
	if version != BucketKDF || len(master) != 32 || id == "" {
		return "", fmt.Errorf("%w: invalid bucket password parameters (kdf %d)", storage.ErrEncryptionUnavailable, version)
	}
	key, err := hkdf.Key(sha256.New, master, nil, "gos3-restic-password-v1/"+id, 32)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(key), nil
}

// BucketLocation chooses a derivation before Prepare writes a new record.
// Existing records without a version continue to open with the old password.
func BucketLocation(loc Location, master []byte, id string, rec Record) (Location, error) {
	version := rec.KDF
	if rec == (Record{}) {
		version = BucketKDF
	}
	pw, err := BucketPassword(master, id, version)
	if err != nil {
		return Location{}, err
	}
	loc.Password, loc.KDF, loc.LegacyBucketPassword = pw, version, version == 0
	return loc, nil
}

// currentKey returns the repository key used by this password. Only exit
// status 12 denotes a password mismatch. Never include command output in errors.
func (rt *Runtime) currentKey(ctx context.Context, loc Location) (string, error) {
	cmd, err := rt.Command(ctx, loc, "key", "list", "--json")
	if err != nil {
		return "", err
	}
	out, err := cmd.Output()
	if err != nil {
		if exitCode(err) == 12 {
			return "", nil
		}
		return "", fmt.Errorf("restic: list repository keys: %w", err)
	}
	var keys []struct {
		ID      string
		Current bool
	}
	if err := json.Unmarshal(out, &keys); err != nil {
		return "", errors.New("restic: invalid key list")
	}
	for _, k := range keys {
		if k.Current && ValidSnapshot(k.ID) {
			return k.ID, nil
		}
	}
	return "", errors.New("restic: no current repository key")
}

// MigrateBucketPassword runs offline with exclusive operator access. Verify
// the new key and persist its derivation before retiring the old key so a
// crash always leaves the recorded password usable. Repeating the command
// finishes an interrupted rotation without adding another key.
func (rt *Runtime) MigrateBucketPassword(ctx context.Context, loc Location, master []byte, id string, save func(string) error) error {
	next, err := BucketPassword(master, id, BucketKDF)
	if err != nil {
		return err
	}
	old := loc
	old.Password = PasswordFromKey(master)
	loc.Password = next
	previous, err := rt.currentKey(ctx, old)
	if err != nil {
		return err
	}
	current, err := rt.currentKey(ctx, loc)
	if err != nil {
		return err
	}
	if current == "" {
		if previous == "" || loc.KDF != 0 {
			return errors.New("restic: recorded password cannot open repository")
		}
		cmd, err := rt.Command(ctx, old, "key", "add", "--new-password-file", "-")
		if err != nil {
			return err
		}
		cmd.Stdin = strings.NewReader(next + "\n")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("restic: add derived key: %w", err)
		}
		current, err = rt.currentKey(ctx, loc)
		if err != nil {
			return err
		}
	}
	if current == "" || current == previous {
		return errors.New("restic: failed to verify distinct derived key")
	}
	if err := save(next); err != nil {
		return err
	}
	if previous == "" {
		return nil
	}
	cmd, err := rt.Command(ctx, loc, "key", "remove", previous)
	if err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restic: remove legacy key: %w", err)
	}
	if remaining, err := rt.currentKey(ctx, old); err != nil {
		return err
	} else if remaining != "" {
		return errors.New("restic: another legacy key remains, repeat migration")
	}
	return nil
}
