package build

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

func newLayerPublisherFixture() (*zfsLayerPublisher, *fakeEngineZFS) {
	datasets := newFakeEngineZFS()
	publisher := &zfsLayerPublisher{
		datasets: datasets, attempts: 3, delay: time.Millisecond,
		maxDelay: 4 * time.Millisecond, sleep: func(time.Duration) {},
	}
	return publisher, datasets
}

func TestPrepareBuildDatasets(t *testing.T) {
	ctx := context.Background()
	datasets := newFakeEngineZFS()
	layers, builds, err := prepareBuildDatasets(ctx, datasets, "zroot/azkaban/")
	if err != nil || layers != "zroot/azkaban/layers" || builds != "zroot/azkaban/build" {
		t.Fatalf("prepareBuildDatasets = %q, %q, %v", layers, builds, err)
	}
	if !datasets.datasets["zroot/azkaban/layers"] || !datasets.datasets["zroot/azkaban/build"] {
		t.Errorf("datasets = %+v", datasets.datasets)
	}
	boom := errors.New("ensure")
	datasets.fail("ensure:zroot/azkaban/layers", boom)
	if _, _, err := prepareBuildDatasets(ctx, datasets, "zroot/azkaban"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "preparing build dataset") {
		t.Errorf("layers error = %v", err)
	}
	datasets = newFakeEngineZFS()
	datasets.fail("ensure:zroot/azkaban/build", boom)
	if _, _, err := prepareBuildDatasets(ctx, datasets, "zroot/azkaban"); !errors.Is(err, boom) {
		t.Errorf("build error = %v", err)
	}
}

func TestLayerPublisherCreateWorkingClone(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("clone")
	publisher, datasets := newLayerPublisherFixture()
	datasets.fail("clone", boom)
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "cloning") {
		t.Errorf("clone error = %v", err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.onClone = func(_ context.Context, _, target string) error {
		datasets.setProperty(target, "mounted", "yes")
		return nil
	}
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); err != nil {
		t.Fatalf("clone success error: %v", err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.fail("get:root/build/id:mounted", boom)
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "checking whether") {
		t.Errorf("mount property error = %v", err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("root/build/id", "mounted", "no")
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); err != nil {
		t.Fatalf("mount success error: %v", err)
	}
	if datasets.property("root/build/id", "mounted") != "yes" {
		t.Error("dataset was not mounted")
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("root/build/id", "mounted", "no")
	datasets.fail("mount:root/build/id", boom)
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "mounting build dataset") {
		t.Errorf("mount error = %v", err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("root/build/id", "mounted", "no")
	datasets.onGetProperty = func(context.Context, string, string) (string, error) {
		return "no", nil
	}
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); err == nil ||
		!strings.Contains(err.Error(), "is not mounted") {
		t.Errorf("still unmounted error = %v", err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("root/build/id", "mounted", "no")
	calls := 0
	datasets.onGetProperty = func(context.Context, string, string) (string, error) {
		calls++
		if calls == 1 {
			return "no", nil
		}
		return "", boom
	}
	if err := publisher.CreateWorkingClone(ctx, "root/base@base", "root/build/id"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "checking whether") {
		t.Errorf("second property error = %v", err)
	}
}

func TestLayerPublisherSnapshot(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("snapshot")
	publisher, datasets := newLayerPublisherFixture()
	datasets.fail("snapshot", boom)
	if err := publisher.Snapshot(ctx, "tank/work", "layer"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "snapshotting") {
		t.Errorf("snapshot error = %v", err)
	}
	publisher, datasets = newLayerPublisherFixture()
	if err := publisher.Snapshot(ctx, "tank/work", "layer"); err != nil {
		t.Fatalf("snapshot success error: %v", err)
	}
	if !datasets.snapshots["tank/work"]["layer"] {
		t.Error("snapshot was not created")
	}
}

func TestLayerPublisherPublish(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("publish")
	publisher, datasets := newLayerPublisherFixture()
	datasets.fail("rename", boom)
	if published, err := publisher.Publish(ctx, "tank/work", "tank/layer", "id", "parent", "bsd"); published || !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "renaming") {
		t.Errorf("rename error = published %v, err %v", published, err)
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.datasets["tank/work"] = true
	datasets.setProperty("tank/work", "mounted", "yes")
	if published, err := publisher.Publish(ctx, "tank/work", "tank/layer", "id", "parent", "bsd"); !published || err != nil {
		t.Fatalf("publish success = published %v, error %v", published, err)
	}
	if datasets.property("tank/layer", "harry-potter:layer") != "id" ||
		datasets.property("tank/layer", "harry-potter:parent") != "parent" ||
		datasets.property("tank/layer", "harry-potter:mode") != "bsd" {
		t.Errorf("properties = %+v", datasets.properties["tank/layer"])
	}

	for _, key := range []string{
		"harry-potter:layer", "harry-potter:parent", "harry-potter:mode",
	} {
		t.Run("set error "+key, func(t *testing.T) {
			publisher, datasets := newLayerPublisherFixture()
			datasets.datasets["tank/work"] = true
			datasets.setProperty("tank/work", "mounted", "yes")
			datasets.fail("set:tank/layer:"+key, boom)
			published, err := publisher.Publish(ctx, "tank/work", "tank/layer", "id", "parent", "bsd")
			if !published || !errors.Is(err, boom) || !strings.Contains(err.Error(), "setting "+key) {
				t.Fatalf("set property = published %v, error %v", published, err)
			}
			if len(publisherSnapshotCalls(datasets, "destroy:tank/layer:true")) == 0 {
				t.Errorf("rollback did not destroy layer; calls=%v", datasets.calls)
			}
		})
	}

	publisher, datasets = newLayerPublisherFixture()
	datasets.datasets["tank/work"] = true
	datasets.setProperty("tank/work", "mounted", "yes")
	datasets.fail("set:tank/layer:harry-potter:parent", boom)
	datasets.fail("unmount", errors.New("rollback"))
	if published, err := publisher.Publish(ctx, "tank/work", "tank/layer", "id", "parent", "bsd"); !published || err == nil ||
		!strings.Contains(err.Error(), "rolling back failed layer") {
		t.Errorf("rollback join = published %v, error %v", published, err)
	}
}

func publisherSnapshotCalls(datasets *fakeEngineZFS, call string) []string {
	matches := make([]string, 0)
	for _, recorded := range datasets.calls {
		if recorded == call {
			matches = append(matches, recorded)
		}
	}
	return matches
}

func TestLayerPublisherDestroyWorking(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("destroy")

	// Missing dataset is already clean.
	publisher, datasets := newLayerPublisherFixture()
	datasets.fail("get:tank/work:mounted", zfs.ErrNotFound)
	if err := publisher.DestroyWorking(ctx, "tank/work"); err != nil {
		t.Errorf("missing dataset error = %v", err)
	}

	// Property failure short-circuits cleanup.
	publisher, datasets = newLayerPublisherFixture()
	datasets.fail("get:tank/work:mounted", boom)
	if err := publisher.DestroyWorking(ctx, "tank/work"); !errors.Is(err, boom) {
		t.Errorf("property error = %v", err)
	}

	// Unmount failure is surfaced.
	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("tank/work", "mounted", "yes")
	datasets.fail("unmount", boom)
	if err := publisher.DestroyWorking(ctx, "tank/work"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "unmounting") {
		t.Errorf("unmount error = %v", err)
	}

	// Successful unmount and destroy.
	publisher, datasets = newLayerPublisherFixture()
	datasets.datasets["tank/work"] = true
	datasets.setProperty("tank/work", "mounted", "yes")
	if err := publisher.DestroyWorking(ctx, "tank/work"); err != nil {
		t.Fatalf("destroy success error: %v", err)
	}
	if datasets.datasets["tank/work"] {
		t.Error("dataset still exists")
	}

	// Destroy not-found is success; other errors fail.
	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("tank/work", "mounted", "no")
	datasets.fail("destroy", zfs.ErrNotFound)
	if err := publisher.DestroyWorking(ctx, "tank/work"); err != nil {
		t.Errorf("destroy not-found error = %v", err)
	}
	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("tank/work", "mounted", "no")
	datasets.fail("destroy", boom)
	if err := publisher.DestroyWorking(ctx, "tank/work"); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "destroying") {
		t.Errorf("destroy error = %v", err)
	}

	// Busy retries with backoff until success.
	publisher, datasets = newLayerPublisherFixture()
	datasets.setProperty("tank/work", "mounted", "no")
	delays := make([]time.Duration, 0)
	publisher.sleep = func(delay time.Duration) { delays = append(delays, delay) }
	calls := 0
	datasets.onDestroy = func(context.Context, string) error {
		calls++
		if calls < 3 {
			return zfs.ErrBusy
		}
		return nil
	}
	if err := publisher.DestroyWorking(ctx, "tank/work"); err != nil {
		t.Fatalf("busy retry error: %v", err)
	}
	if len(delays) != 2 || delays[0] != time.Millisecond || delays[1] != 2*time.Millisecond {
		t.Errorf("retry delays = %v", delays)
	}

	// Busy retries hit the cap and exhaust attempts.
	publisher, datasets = newLayerPublisherFixture()
	publisher.delay = 4 * time.Millisecond
	publisher.maxDelay = 5 * time.Millisecond
	datasets.setProperty("tank/work", "mounted", "no")
	delays = nil
	publisher.sleep = func(delay time.Duration) { delays = append(delays, delay) }
	datasets.onDestroy = func(context.Context, string) error { return zfs.ErrBusy }
	if err := publisher.DestroyWorking(ctx, "tank/work"); !errors.Is(err, zfs.ErrBusy) {
		t.Errorf("exhausted busy error = %v", err)
	}
	if len(delays) != 2 || delays[0] != 4*time.Millisecond || delays[1] != 5*time.Millisecond {
		t.Errorf("capped delays = %v", delays)
	}

	// A zero-attempt publisher returns after the loop.
	publisher, datasets = newLayerPublisherFixture()
	publisher.attempts = 0
	datasets.setProperty("tank/work", "mounted", "no")
	if err := publisher.DestroyWorking(ctx, "tank/work"); err != nil {
		t.Errorf("zero attempts error = %v", err)
	}
}
