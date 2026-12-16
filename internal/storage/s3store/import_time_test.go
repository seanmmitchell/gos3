package s3store

import (
	"encoding/json"
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/index"
	"testing"
	"time"
)

func TestReplayImportTime(t *testing.T) {
	for _, dm := range []bool{false, true} {
		now := time.Now().UTC()
		b := index.NewBucket[blobRef](storage.BucketInfo{Name: "bkt", Versioning: storage.VersioningEnabled}, func() (uint64, time.Time) { return 99, now })
		in := storage.ObjectInfo{VersionID: "foreign", LastModified: now.Add(-time.Hour * 100), DeleteMarker: dm}
		out, ch, err := b.Import("k", in, index.Content[blobRef]{})
		if err != nil || !out.ImportedAt.Equal(now) {
			t.Fatalf("local import: %+v %v", out, err)
		}
		data, err := json.Marshal(encodeChange(ch))
		if err != nil {
			t.Fatal(err)
		}
		var decoded changeRec
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		after := decoded.Added.version().Info("bkt", "k", true)
		if !after.ImportedAt.Equal(now) || !after.LastModified.Equal(in.LastModified) || after.DeleteMarker != dm {
			t.Fatalf("bad replay, importedAt=%s lastModified=%s", after.ImportedAt, after.LastModified)
		}
	}
}
