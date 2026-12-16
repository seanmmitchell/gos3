package resticsnap

import (
	"errors"
	"github.com/seanmmitchell/gos3/internal/jobs"
	"github.com/seanmmitchell/gos3/internal/storage"
	"strings"
	"testing"
)

func TestRejectInvalidRemoteBucket(t *testing.T) {
	for _, name := range []string{"ab", "Upper", "bad/key", "a..b", "a.-b", "10.0.0.1", "xn--bad", "bad-s3alias", strings.Repeat("a", 64)} {
		raw := []byte(`{"bucket":"src","snapshot":"` + strings.Repeat("a", 64) + `","target":{"bucket":"dst","create":{"remoteBucket":"` + name + `"}}}`)
		_, _, err := (restoreRunner{s: &Service{}}).Validate(t.Context(), raw)
		if !errors.Is(err, jobs.ErrInvalidSpec) || !strings.Contains(err.Error(), "remoteBucket") {
			t.Errorf("%q: %v", name, err)
		}
	}
}
func TestPermanentRestoreTargetFailures(t *testing.T) {
	for _, err := range []error{storage.ErrInvalidBacking, storage.ErrInvalidTarget, storage.ErrInvalidName} {
		if !errors.Is(restoreFailure(err), jobs.ErrPermanent) {
			t.Errorf("retrying %v", err)
		}
	}
}
