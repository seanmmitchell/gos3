package resticsnap

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/seanmmitchell/gos3/internal/storage"
	"github.com/seanmmitchell/gos3/internal/storage/restic"
)

func TestAuxRepositoryIncarnation(t *testing.T) {
	e := newEnv(t, "mem", Options{Incremental: true})
	ctx := t.Context()
	const cfg = `{"enabled":false,"retention":{"keepLast":1},"target":{"kind":"backing","backing":"disk"}}`
	e.createBucket("b1", "", "")
	e.put("b1", "k", "old", storage.ObjectMeta{})
	e.configure("b1", cfg)
	old := e.location("b1")
	// Simulate a scheduler record written before instance IDs were persisted.
	e.svc.updateState("b1", func(st *bucketState) { st.InstanceID = "" })
	id := e.snapshot("b1").Snapshot
	data, statusErr := e.svc.Status(ctx, "b1")
	var upgraded statusDoc
	if statusErr != nil || json.Unmarshal(data, &upgraded) != nil || upgraded.LastSnapshot != id || id == "" {
		t.Fatalf("upgraded: %s %v", data, statusErr)
	}
	oldStage := e.svc.stateOf("b1").Stage
	if oldStage == "" {
		t.Fatal("no stage")
	}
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
	raw, err := e.svc.Status(ctx, "b1")
	var status statusDoc
	if err != nil || json.Unmarshal(raw, &status) != nil || status.LastSnapshot != "" || !status.LastSuccessAt.IsZero() || !status.LastAttemptAt.IsZero() {
		t.Fatalf("stale status: %s %v", raw, err)
	}
	e.configure("b1", cfg)
	if _, err := os.Stat(oldStage); !os.IsNotExist(err) {
		t.Fatalf("old stage: %v", err)
	}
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

func TestRetireLegacyStage(t *testing.T) {
	e := newEnv(t, "mem", Options{Incremental: true})
	e.createBucket("old", "", "")
	e.configure("old", `{"enabled":false,"target":{"kind":"backing","backing":"disk"}}`)
	e.put("old", "k", "v", storage.ObjectMeta{})
	loc := e.location("old")
	root, err := e.svc.ensureStageRoot()
	if err != nil {
		t.Fatal(err)
	}
	legacy := stagePath(root, loc.Repository, "", "old")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	e.svc.updateState("old", func(st *bucketState) { st.InstanceID = ""; st.Stage = legacy })
	e.snapshot("old")
	if err := e.svc.DeleteConfig(t.Context(), "old"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("prior stage remains after schedule removal, recorded stage=%q stat=%v", e.svc.stateOf("old").Stage, err)
	}
}
