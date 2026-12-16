package lifecycle

import (
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/fs"
	"testing"
	"time"
)

func TestImportedSuccessorTime(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	b, err := fs.Open(dir, fs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if b != nil {
			_ = b.Close()
		}
	}()
	const bucket = "history"
	if err = b.CreateBucket(ctx, bucket, storage.CreateBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = b.SetBucketVersioning(ctx, bucket, storage.VersioningEnabled); err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(doc(fltAll + `<NoncurrentVersionExpiration><NoncurrentDays>2</NoncurrentDays></NoncurrentVersionExpiration>`)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PutBucketConfig(ctx, bucket, storage.ConfigLifecycle, data); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, key := range []string{"past", "future", "marker", "control"} {
		w, err := b.NewObjectWriter(ctx, bucket, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Commit(ctx, storage.ObjectMeta{}, storage.CommitOptions{}); err != nil {
			t.Fatal(err)
		}
		if key == "control" {
			w, err = b.NewObjectWriter(ctx, bucket, key)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Commit(ctx, storage.ObjectMeta{}, storage.CommitOptions{}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		v, err := b.NewVersionWriter(ctx, bucket, key)
		if err != nil {
			t.Fatal(err)
		}
		modified := now.AddDate(0, 0, -20)
		if key == "future" {
			modified = now.AddDate(0, 0, 20)
		}
		out, err := v.Commit(ctx, storage.ObjectInfo{VersionID: "foreign", LastModified: modified, DeleteMarker: key == "marker", ImportedAt: base})
		if err != nil || out.ImportedAt.Before(now) || !out.LastModified.Equal(modified) {
			t.Fatalf("%s: %+v %v", key, out, err)
		}
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	b, err = fs.Open(dir, fs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	worker := NewWorker(b, Options{Now: func() time.Time { return now }})
	defer worker.Stop()
	for _, tc := range []struct{ days, want int }{{1, 0}, {4, 3}, {25, 1}} {
		now = now.AddDate(0, 0, tc.days)
		stats, err := worker.RunOnce(ctx)
		if err != nil || int(stats.NoncurrentExpired) != tc.want {
			t.Fatalf("after %d days: %+v %v", tc.days, stats, err)
		}
	}
}

func TestReimportBeforeNoncurrentDelete(t *testing.T) {
	e := newEnv(t)
	e.bucket("b", storage.VersioningEnabled, false)
	e.lifecycle("b", fltAll+`<NoncurrentVersionExpiration><NoncurrentDays>1</NoncurrentDays></NoncurrentVersionExpiration>`)
	old := e.put("b", "k", 1, base, storage.ObjectMeta{})
	newer := e.put("b", "k", 1, base.Add(time.Hour), storage.ObjectMeta{})
	e.setNow(time.Now().UTC())
	e.b.beforeDelete = func(bucket, key, versionID string) {
		e.b.beforeDelete = nil
		w, err := e.b.Backend.(storage.VersionImporter).NewVersionWriter(e.ctx, bucket, key)
		if err != nil {
			t.Fatal(err)
		}
		_, err = w.Commit(e.ctx, newer)
		if err != nil {
			t.Fatal(err)
		}
	}
	stats := e.run()
	if _, err := e.b.Backend.GetObjectInfo(e.ctx, "b", "k", old.VersionID); err != nil {
		t.Fatalf("after reimport %+v, old: %v", stats, err)
	}
}
