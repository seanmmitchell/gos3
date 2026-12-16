package resticsnap

import (
	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/restic"
	"testing"
)

func TestAuxRepositoryIncarnation(t *testing.T) {
	e := newEnv(t, "mem", Options{Incremental: true})
	ctx := t.Context()
	const cfg = `{"enabled":false,"retention":{"keepLast":1},"target":{"kind":"backing","backing":"disk"}}`
	e.createBucket("b1", "", "")
	e.put("b1", "k", "old", storage.ObjectMeta{})
	e.configure("b1", cfg)
	old := e.location("b1")
	id := e.snapshot("b1").Snapshot
	if _, err := e.router.DeleteObject(ctx, "b1", "k", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.router.DeleteBucket(ctx, "b1"); err != nil {
		t.Fatal(err)
	}
	if list, err := e.svc.Snapshots(ctx, "b1"); err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("deleted: %+v %v", list, err)
	}
	e.createBucket("b1", "", "")
	if list, err := e.svc.Snapshots(ctx, "b1"); err != nil || len(list) != 0 {
		t.Fatalf("recreated: %+v %v", list, err)
	}
	e.configure("b1", cfg)
	fresh := e.location("b1")
	if fresh.Repository == old.Repository || fresh.SnapshotInstance == "" || fresh.SnapshotInstance == old.SnapshotInstance {
		t.Fatal("reused old incarnation")
	}
	e.put("b1", "k", "new", storage.ObjectMeta{})
	e.snapshot("b1")
	list, err := e.svc.rt.Snapshots(ctx, old, restic.SnapshotFilter{})
	if err != nil || len(list) != 1 || list[0].ID != id || !list[0].HasTag(restic.BucketIDTag(old.SnapshotInstance)) || snapshotGuard("b1", fresh.SnapshotInstance)(list[0]) {
		t.Fatalf("old snapshot: %+v %v", list, err)
	}
}
