package build

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidLayerIdentity(t *testing.T) {
	if !ValidLayerIdentity("sha256:"+strings.Repeat("a", 64)) || ValidLayerIdentity("bad") {
		t.Fatal("ValidLayerIdentity returned unexpected result")
	}
}

func TestPublishBuildLayer(t *testing.T) {
	ctx := context.Background()
	root := "tank/harry"
	work := root + "/build/a1b2c3d4e5"
	layer := "sha256:" + strings.Repeat("b", 64)
	request := PublishRequest{
		DatasetRoot: root, WorkingDataset: work, LayerIdentity: layer,
		Parent: "sha256:" + strings.Repeat("a", 64), Mode: "docker",
	}
	fake := newFakeEngineZFS()
	fake.datasets[work] = true
	result, err := PublishBuildLayer(ctx, fake, request)
	if err != nil || !result.Published ||
		result.LayerDataset != root+"/layers/"+strings.Repeat("b", 64) {
		t.Fatalf("PublishBuildLayer = %+v, %v", result, err)
	}
	if !fake.datasets[result.LayerDataset] || fake.datasets[work] {
		t.Fatalf("datasets after publish = %+v", fake.datasets)
	}
	if fake.snapshots[result.LayerDataset][LayerSnapshotName] == false ||
		fake.property(result.LayerDataset, "harry:layer") != layer ||
		fake.property(result.LayerDataset, "harry:mode") != "docker" {
		t.Fatalf("snapshots = %+v properties = %+v", fake.snapshots, fake.properties)
	}
	scratch := request
	scratch.Parent = "scratch"
	scratchFake := newFakeEngineZFS()
	scratchFake.datasets[work] = true
	if _, err := PublishBuildLayer(ctx, scratchFake, scratch); err != nil {
		t.Fatalf("scratch parent publish error = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := PublishBuildLayer(cancelled, fake, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled publish = %v", err)
	}
	if _, err := PublishBuildLayer(ctx, nil, request); err == nil {
		t.Fatal("nil datasets accepted")
	}
	for _, mutate := range []func(*PublishRequest){
		func(r *PublishRequest) { r.DatasetRoot = " " },
		func(r *PublishRequest) { r.WorkingDataset = "" },
		func(r *PublishRequest) { r.Mode = "bad" },
		func(r *PublishRequest) { r.LayerIdentity = "bad" },
		func(r *PublishRequest) { r.Parent = "bad" },
	} {
		invalid := request
		mutate(&invalid)
		if _, err := PublishBuildLayer(ctx, fake, invalid); err == nil {
			t.Fatalf("invalid request %+v accepted", invalid)
		}
	}
	snapshotFailure := newFakeEngineZFS()
	snapshotFailure.fail("snapshot", errors.New("snapshot failed"))
	if result, err := PublishBuildLayer(ctx, snapshotFailure, request); err == nil ||
		!strings.Contains(err.Error(), "snapshot failed") || result.LayerDataset == "" {
		t.Fatalf("snapshot failure = %+v, %v", result, err)
	}
	renameFailure := newFakeEngineZFS()
	renameFailure.datasets[work] = true
	renameFailure.fail("rename", errors.New("rename failed"))
	if result, err := PublishBuildLayer(ctx, renameFailure, request); err == nil ||
		!strings.Contains(err.Error(), "rename failed") || result.Published {
		t.Fatalf("rename failure = %+v, %v", result, err)
	}
	propertyFailure := newFakeEngineZFS()
	propertyFailure.datasets[work] = true
	propertyFailure.fail("set:"+request.DatasetRoot+"/layers/"+strings.Repeat("b", 64)+":harry:layer",
		errors.New("property failed"))
	if result, err := PublishBuildLayer(ctx, propertyFailure, request); err == nil ||
		!strings.Contains(err.Error(), "property failed") || !result.Published {
		t.Fatalf("property failure = %+v, %v", result, err)
	}
}

func TestDestroyBuildDataset(t *testing.T) {
	ctx := context.Background()
	fake := newFakeEngineZFS()
	fake.datasets["tank/harry/build/a1b2c3d4e5"] = true
	if err := DestroyBuildDataset(ctx, fake, "tank/harry/build/a1b2c3d4e5"); err != nil {
		t.Fatalf("DestroyBuildDataset = %v", err)
	}
	if fake.datasets["tank/harry/build/a1b2c3d4e5"] {
		t.Fatal("dataset was not destroyed")
	}
	if err := DestroyBuildDataset(ctx, fake, "tank/harry/build/missing"); err != nil {
		t.Fatalf("missing dataset = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := DestroyBuildDataset(cancelled, fake, "ds"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled cleanup = %v", err)
	}
	if err := DestroyBuildDataset(ctx, nil, "ds"); err == nil {
		t.Fatal("nil datasets accepted")
	}
	if err := DestroyBuildDataset(ctx, fake, " "); err == nil {
		t.Fatal("blank dataset accepted")
	}
	failure := newFakeEngineZFS()
	failure.datasets["ds"] = true
	failure.fail("destroy", errors.New("destroy failed"))
	if err := DestroyBuildDataset(ctx, failure, "ds"); err == nil ||
		!strings.Contains(err.Error(), "destroy failed") {
		t.Fatalf("destroy error = %v", err)
	}
}
