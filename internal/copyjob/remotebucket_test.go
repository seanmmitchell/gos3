package copyjob

import (
	"errors"
	"github.com/seanmmitchell/gos3/internal/jobs"
	"strings"
	"testing"
)

func TestRejectInvalidRemoteBucket(t *testing.T) {
	for _, name := range []string{"ab", "Upper", "bad/key", "a..b", "a.-b", "10.0.0.1", "xn--bad", "bad-s3alias", strings.Repeat("a", 64)} {
		var spec Spec
		spec.Source.Bucket = "src"
		spec.Target.Bucket = "dst"
		spec.Target.Create = &CreateSpec{RemoteBucket: name}
		err := normalize(&spec, KindCopy)
		if !errors.Is(err, jobs.ErrInvalidSpec) || !strings.Contains(err.Error(), "remoteBucket") {
			t.Errorf("%q: %v", name, err)
		}
	}
}
