package jailimage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestRegisterCommitAndFailureEventBranches(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	hex := strings.Repeat("b", 64)
	layerID := "sha256:" + hex
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	layer := jail.Layer{
		Identity: layerID, Parent: fixture.base.Digest, Mode: "docker",
		Instruction: "COMMIT demo", Dataset: "tank/harry/layers/" + hex, Snapshot: "layer", CreatedAt: now,
	}
	recordImage := jail.Image{
		Identity: "demo:latest@" + layerID, Repository: "demo", Tag: "latest", Digest: layerID,
		Kind: jail.ImageBuilt, BaseImage: fixture.base.Digest, Layers: []string{layerID},
		Config: fixture.base.Config, Dataset: layer.Dataset, Snapshot: "layer",
		EncodingVersion: encode.Version, CreatedAt: now,
	}
	saved, err := fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID)
	if err != nil || saved {
		t.Fatalf("registerCommit = %v, %v", saved, err)
	}
	images, err := fixture.store.Store.LoadImages(ctx)
	if err != nil || len(images.Images) != 2 || len(images.Layers) != 1 {
		t.Fatalf("images = %+v, %v", images, err)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.commit" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess {
		t.Fatalf("events = %+v", fixture.store.events)
	}
	saved, err = fixture.ops.registerCommit(ctx, recordImage, layer, true, fixture.record.ID)
	if err != nil || saved {
		t.Fatalf("reused registerCommit = %v, %v", saved, err)
	}
	images, _ = fixture.store.Store.LoadImages(ctx)
	if len(images.Layers) != 1 {
		t.Fatalf("reused layer duplicated: %+v", images.Layers)
	}

	fixture = newCommitFixture(t, nil)
	fixture.store.lockErr = errBoom
	if _, err := fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID); !errors.Is(err, errBoom) {
		t.Errorf("lock error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.store.loadImagesErr = errBoom
	if _, err := fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID); !errors.Is(err, errBoom) {
		t.Errorf("load images error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.store.saveImagesErr = errBoom
	if _, err := fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID); !errors.Is(err, errBoom) {
		t.Errorf("save images error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.store.appendErr = errBoom
	saved, err = fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID)
	if !saved || !errors.Is(err, errBoom) {
		t.Errorf("event error saved=%v err=%v", saved, err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.store.appendErr = errBoom
	fixture.store.saveImagesHook = func(call int, _ state.ImagesFile) error {
		if call == 3 {
			return errors.New("restore failed")
		}
		return nil
	}
	_, err = fixture.ops.registerCommit(ctx, recordImage, layer, false, fixture.record.ID)
	if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "restore failed") {
		t.Errorf("restore failure error = %v", err)
	}

	fixture = newCommitFixture(t, nil)
	if err := fixture.ops.commitFailureEvent(ctx, fixture.record.ID, errBoom); err != nil {
		t.Errorf("commitFailureEvent error: %v", err)
	}
	fixture.store.lockErr = errors.New("locked")
	if err := fixture.ops.commitFailureEvent(ctx, fixture.record.ID, errBoom); err == nil ||
		!strings.Contains(err.Error(), "locked") {
		t.Errorf("failure event lock error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.store.appendErr = errBoom
	if err := fixture.ops.commitFailureEvent(ctx, fixture.record.ID, errBoom); !errors.Is(err, errBoom) {
		t.Errorf("failure event append error = %v", err)
	}
}

func TestSignalBranches(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	if err := fixture.ops.signal(ctx, fixture.record, "-STOP", "pausing"); err != nil {
		t.Errorf("signal success error = %v", err)
	}
	if len(fixture.jails.calls) != 1 || strings.Join(fixture.jails.calls[0], " ") != "demo /bin/kill -STOP -1" {
		t.Errorf("calls = %+v", fixture.jails.calls)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) { f.jails.execErr = errBoom })
	if err := fixture.ops.signal(ctx, fixture.record, "-STOP", "pausing"); !errors.Is(err, errBoom) {
		t.Errorf("signal exec error = %v", err)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.jails.execResult = runner.Result{ExitCode: 1, Stderr: []byte("denied")}
	})
	if err := fixture.ops.signal(ctx, fixture.record, "-STOP", "pausing"); err == nil ||
		!strings.Contains(err.Error(), "denied") {
		t.Errorf("signal stderr error = %v", err)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.jails.execResult = runner.Result{ExitCode: 7}
	})
	if err := fixture.ops.signal(ctx, fixture.record, "-STOP", "pausing"); err == nil ||
		!strings.Contains(err.Error(), "exit status 7") {
		t.Errorf("signal exit error = %v", err)
	}
}
