package fs

import (
	"github.com/seanmmitchell/gos3/internal/storage"
	"testing"
	"time"
)

func TestImportRecordFormat(t *testing.T) {
	for _, enc := range []string{"", storage.EncryptionAES256} {
		r := versionRecord{VersionID: "v", ImportedAt: time.Now().UTC(), Meta: storage.ObjectMeta{Encryption: enc}, Compression: "zstd", StoredSize: 10}
		data, err := encodeRecord(&r)
		if err != nil || data[0] != recordFormatVersionV4 {
			t.Fatalf("import format %v: %v", data, err)
		}
		var out versionRecord
		if err := decodeRecord(data, &out); err != nil || out.Meta.Encryption != enc || !out.ImportedAt.Equal(r.ImportedAt) || out.StoredSize != 10 {
			t.Fatalf("decode %+v %v", out, err)
		}
	}
}
