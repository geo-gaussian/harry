package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

type fakeBuildAddresses struct {
	err   error
	calls []string
}

func (f *fakeBuildAddresses) RemoveAddress(_ context.Context, ifName, cidr string) error {
	f.calls = append(f.calls, ifName+" "+cidr)
	return f.err
}

type failingSchemaStore struct {
	*fakeRunStore
	err     error
	jailErr error
}

func (f *failingSchemaStore) MigrateImagesSchema(context.Context) error { return f.err }
func (f *failingSchemaStore) MigrateJailsSchema(context.Context) error  { return f.jailErr }

func staleBuildRecord(t *testing.T, dataDir string) jail.BuildRecord {
	t.Helper()
	id := "a1b2c3d4e5"
	return jail.BuildRecord{
		ID:             id,
		SourcePath:     "/work/app/Jailfile",
		Mode:           "bsd",
		Step:           2,
		Parent:         "sha256:" + strings.Repeat("b", 64),
		WorkingDataset: "zroot/azkaban/build/" + id,
		JailName:       "hp-build-" + id,
		JailConfigPath: filepath.Join(dataDir, "build", id+".conf"),
		Address:        "10.0.0.9",
		StartedAt:      reconcileNow,
		UpdatedAt:      reconcileNow,
	}
}

func newBuildReconcileFixture(t *testing.T, record *jail.BuildRecord) (*Reconciler, *fakeRunStore, *fakeRunJail, *fakeRunZFS, *fakeBuildAddresses, string) {
	t.Helper()
	dataDir := t.TempDir()
	buildConfigDir := filepath.Join(dataDir, "build")
	if err := os.MkdirAll(buildConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := &fakeRunStore{
		jails: state.JailsFile{SchemaVersion: state.SchemaVersion},
		ports: state.PortsFile{SchemaVersion: state.SchemaVersion},
	}
	if record != nil {
		if record.JailConfigPath != "" {
			if err := os.MkdirAll(filepath.Dir(record.JailConfigPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(record.JailConfigPath, []byte("fake"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		store.builds = state.BuildsFile{SchemaVersion: state.BuildsSchemaVersion, Builds: []jail.BuildRecord{*record}}
	}
	jails := &fakeRunJail{}
	datasets := &fakeRunZFS{mountpoint: t.TempDir()}
	addresses := &fakeBuildAddresses{}
	reconciler := NewReconciler(jails, datasets, store).
		WithBuildCleanup(BuildReconcileOptions{
			DatasetRoot: "zroot/azkaban",
			DataDir:     dataDir,
			Interface:   "lo1",
			Subnet:      "10.0.0.0/24",
			Addresses:   addresses,
		})
	reconciler.sleep = func(time.Duration) {}
	reconciler.attempts = 3
	reconciler.delay = time.Millisecond
	reconciler.maxDelay = 4 * time.Millisecond
	return reconciler, store, jails, datasets, addresses, dataDir
}

func TestReconcileCleansStaleBuildAndResources(t *testing.T) {
	record := staleBuildRecord(t, t.TempDir())
	reconciler, store, jails, datasets, addresses, _ := newBuildReconcileFixture(t, &record)
	// Recreate the config under the fixture data directory.
	record.JailConfigPath = filepath.Join(reconciler.buildDataDir, "build", record.ID+".conf")
	if err := os.WriteFile(record.JailConfigPath, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.builds.Builds = []jail.BuildRecord{record}
	jails.list = []jail.Runtime{{JID: 7, Name: record.JailName}}
	datasets.datasets = []string{"zroot/azkaban", record.WorkingDataset}

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(jails.removes) != 1 || jails.removes[0] != record.JailName {
		t.Errorf("jail removes = %v", jails.removes)
	}
	if len(jails.unmounted) != 1 || !strings.HasSuffix(jails.unmounted[0], "/dev") {
		t.Errorf("unmounted = %v", jails.unmounted)
	}
	if len(datasets.destroyed) != 1 || datasets.destroyed[0] != record.WorkingDataset {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
	if len(addresses.calls) != 1 || addresses.calls[0] != "lo1 10.0.0.9/24" {
		t.Errorf("address calls = %v", addresses.calls)
	}
	if _, err := os.Stat(record.JailConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config still exists: %v", err)
	}
	if store.buildsSaves != 1 || len(store.savedBuilds.Builds) != 0 {
		t.Errorf("saved builds = %+v (saves=%d)", store.savedBuilds, store.buildsSaves)
	}
	if len(store.events) != 1 || store.events[0].Action != state.ActionBuildReconcile ||
		store.events[0].Subject != record.ID ||
		store.events[0].Detail["working_dataset"] != record.WorkingDataset {
		t.Errorf("events = %+v", store.events)
	}
}

func TestReconcileCleansMinimalStaleBuild(t *testing.T) {
	record := staleBuildRecord(t, t.TempDir())
	record.JailName = ""
	record.JailConfigPath = ""
	record.Address = ""
	reconciler, store, jails, datasets, _, _ := newBuildReconcileFixture(t, &record)
	datasets.datasets = []string{"zroot/azkaban"}

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(jails.removes) != 0 || len(jails.unmounted) != 0 || len(datasets.destroyed) != 0 {
		t.Errorf("unexpected cleanup: removes=%v unmounted=%v destroyed=%v",
			jails.removes, jails.unmounted, datasets.destroyed)
	}
	if store.buildsSaves != 1 {
		t.Errorf("builds saves = %d", store.buildsSaves)
	}
}

func TestReconcileCleansOrphanBuildResources(t *testing.T) {
	reconciler, store, jails, datasets, _, dataDir := newBuildReconcileFixture(t, nil)
	orphanConfig := filepath.Join(dataDir, "build", "b1b2c3d4e5.conf")
	if err := os.WriteFile(orphanConfig, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "build", "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dataDir, "build", "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	orphanDataset := "zroot/azkaban/build/b1b2c3d4e5"
	orphanLayer := "zroot/azkaban/layers/" + strings.Repeat("e", 64)
	datasets.datasets = []string{
		"zroot/azkaban",
		orphanDataset,
		orphanDataset + "/child",
		orphanLayer,
	}
	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if _, err := os.Stat(orphanConfig); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("orphan config still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "build", "keep.txt")); err != nil {
		t.Errorf("unrelated file removed: %v", err)
	}
	if len(datasets.destroyed) != 1 || datasets.destroyed[0] != orphanDataset {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
	if len(jails.unmounted) != 1 {
		t.Errorf("unmounted = %v", jails.unmounted)
	}
	if len(store.events) != 3 {
		t.Fatalf("events = %+v", store.events)
	}
	for _, event := range store.events {
		if event.Action != state.ActionBuildReconcile {
			t.Errorf("event = %+v", event)
		}
	}
	details := map[string]bool{}
	for _, event := range store.events {
		for key := range event.Detail {
			details[key] = true
		}
	}
	for _, key := range []string{"orphan_config", "orphan_dataset", "orphan_layer_dataset"} {
		if !details[key] {
			t.Errorf("missing orphan event detail %q in %+v", key, store.events)
		}
	}
}

func TestReconcileBuildsKeepsKeptConfigs(t *testing.T) {
	reconciler, _, _, _, _, dataDir := newBuildReconcileFixture(t, nil)
	kept := filepath.Join(dataDir, "build", "kept.conf")
	if err := os.WriteFile(kept, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := reconciler.cleanOrphanBuildConfigs(context.Background(), map[string]bool{kept: true})
	if err != nil || len(events) != 0 {
		t.Fatalf("cleanOrphanBuildConfigs = %+v, %v", events, err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("kept config removed: %v", err)
	}
}

func TestReconcileBuildCleanupFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		arrange func(*Reconciler, *fakeRunStore, *fakeRunJail, *fakeRunZFS, *fakeBuildAddresses, *jail.BuildRecord)
		want    error
	}{
		{
			name: "jail removal",
			arrange: func(_ *Reconciler, _ *fakeRunStore, jails *fakeRunJail, _ *fakeRunZFS, _ *fakeBuildAddresses, _ *jail.BuildRecord) {
				jails.removeErr = boom
			},
			want: boom,
		},
		{
			name: "config removal",
			arrange: func(r *Reconciler, _ *fakeRunStore, _ *fakeRunJail, _ *fakeRunZFS, _ *fakeBuildAddresses, _ *jail.BuildRecord) {
				r.removeFile = func(string) error { return boom }
			},
			want: boom,
		},
		{
			name: "mountpoint read",
			arrange: func(_ *Reconciler, _ *fakeRunStore, _ *fakeRunJail, datasets *fakeRunZFS, _ *fakeBuildAddresses, _ *jail.BuildRecord) {
				datasets.getErrAt = "mountpoint"
				datasets.getErr = boom
			},
			want: boom,
		},
		{
			name: "dataset destroy",
			arrange: func(_ *Reconciler, _ *fakeRunStore, _ *fakeRunJail, datasets *fakeRunZFS, _ *fakeBuildAddresses, _ *jail.BuildRecord) {
				datasets.destroyErr = boom
			},
			want: boom,
		},
		{
			name: "address removal",
			arrange: func(_ *Reconciler, _ *fakeRunStore, _ *fakeRunJail, _ *fakeRunZFS, addresses *fakeBuildAddresses, _ *jail.BuildRecord) {
				addresses.err = boom
			},
			want: boom,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			record := staleBuildRecord(t, t.TempDir())
			reconciler, store, jails, datasets, addresses, dataDir := newBuildReconcileFixture(t, &record)
			record.JailConfigPath = filepath.Join(dataDir, "build", record.ID+".conf")
			if err := os.WriteFile(record.JailConfigPath, []byte("fake"), 0o600); err != nil {
				t.Fatal(err)
			}
			store.builds.Builds = []jail.BuildRecord{record}
			jails.list = []jail.Runtime{{JID: 7, Name: record.JailName}}
			datasets.datasets = []string{record.WorkingDataset}
			testCase.arrange(reconciler, store, jails, datasets, addresses, &record)
			_, err := reconciler.Reconcile(context.Background())
			if !errors.Is(err, state.ErrBuildCleanup) || !errors.Is(err, testCase.want) {
				t.Fatalf("Reconcile error = %v, want ErrBuildCleanup wrapping %v", err, testCase.want)
			}
			if store.buildsSaves != 0 {
				t.Error("failed cleanup saved builds state")
			}
		})
	}
}

func TestReconcileBuildsReportsLoadAndSaveFailures(t *testing.T) {
	boom := errors.New("boom")
	reconciler, store, _, _, _, _ := newBuildReconcileFixture(t, nil)
	store.loadBuildsErr = boom
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "loading builds") {
		t.Fatalf("load builds error = %v", err)
	}

	// LoadImages is reached directly to cover its error branch after builds load.
	store.loadBuildsErr = nil
	store.loadImagesErr = boom
	if _, err := reconciler.reconcileBuilds(context.Background(), nil, nil); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "loading images") {
		t.Fatalf("load images error = %v", err)
	}

	record := staleBuildRecord(t, t.TempDir())
	reconciler, store, _, _, _, dataDir := newBuildReconcileFixture(t, &record)
	record.JailConfigPath = filepath.Join(dataDir, "build", record.ID+".conf")
	if err := os.WriteFile(record.JailConfigPath, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.builds.Builds = []jail.BuildRecord{record}
	store.saveBuildsErr = boom
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "saving reconciled builds") {
		t.Fatalf("save builds error = %v", err)
	}
}

func TestReconcileReportsSchemaMigrationFailures(t *testing.T) {
	boom := errors.New("schema migration")
	base := &fakeRunStore{jails: state.JailsFile{SchemaVersion: 1}, ports: state.PortsFile{SchemaVersion: 1}}
	store := &failingSchemaStore{fakeRunStore: base, err: boom}
	reconciler := NewReconciler(&fakeRunJail{}, &fakeRunZFS{}, store)
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "migrating image state schema") {
		t.Fatalf("Reconcile schema error = %v", err)
	}
}

func TestReconcileReportsJailSchemaMigrationFailure(t *testing.T) {
	boom := errors.New("jail schema migration")
	store := &failingSchemaStore{
		fakeRunStore: &fakeRunStore{jails: state.JailsFile{SchemaVersion: 1}, ports: state.PortsFile{SchemaVersion: 1}},
		jailErr:      boom,
	}
	reconciler := NewReconciler(&fakeRunJail{}, &fakeRunZFS{}, store)
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "migrating jail state schema") {
		t.Fatalf("Reconcile jail schema error = %v", err)
	}
}

func TestDestroyBuildDatasetRetriesBusyDatasets(t *testing.T) {
	reconciler, _, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
	attempts := 0
	datasets.destroyFunc = func(context.Context, string, bool) error {
		attempts++
		if attempts < 3 {
			return zfs.ErrBusy
		}
		return nil
	}
	reconciler.attempts = 4
	reconciler.delay = time.Millisecond
	reconciler.maxDelay = 3 * time.Millisecond
	sleeps := 0
	reconciler.sleep = func(time.Duration) { sleeps++ }
	if err := reconciler.destroyBuildDataset(context.Background(), "zroot/azkaban/build/a1b2c3d4e5"); err != nil {
		t.Fatalf("destroyBuildDataset retry error: %v", err)
	}
	if attempts != 3 || sleeps != 2 {
		t.Errorf("attempts=%d sleeps=%d, want 3 and 2", attempts, sleeps)
	}
	reconciler.attempts = 0
	if err := reconciler.destroyBuildDataset(context.Background(), "x"); err != nil {
		t.Fatalf("zero attempts error: %v", err)
	}
	reconciler.attempts = 1
	datasets.destroyFunc = func(context.Context, string, bool) error { return zfs.ErrNotFound }
	if err := reconciler.destroyBuildDataset(context.Background(), "x"); err != nil {
		t.Fatalf("not-found destroy error: %v", err)
	}
}

func TestReleaseBuildAddressFailures(t *testing.T) {
	reconciler, _, _, _, addresses, _ := newBuildReconcileFixture(t, nil)
	ctx := context.Background()
	if err := reconciler.releaseBuildAddress(ctx, "10.0.0.9"); err != nil {
		t.Fatalf("releaseBuildAddress error: %v", err)
	}
	reconciler.buildAddresses = nil
	if err := reconciler.releaseBuildAddress(ctx, "10.0.0.9"); err == nil {
		t.Error("missing adapter returned no error")
	}
	reconciler.buildAddresses = addresses
	reconciler.buildInterface = ""
	if err := reconciler.releaseBuildAddress(ctx, "10.0.0.9"); err == nil {
		t.Error("missing interface returned no error")
	}
	reconciler.buildInterface = "lo1"
	reconciler.buildSubnet = "bad"
	if err := reconciler.releaseBuildAddress(ctx, "10.0.0.9"); err == nil {
		t.Error("invalid subnet returned no error")
	}
}

func TestReconcileBuildDatasetValidationAndOrphans(t *testing.T) {
	boom := errors.New("snapshot")
	layerID := "sha256:" + strings.Repeat("b", 64)
	layerDataset := "zroot/azkaban/layers/" + strings.Repeat("b", 64)
	layer := jail.Layer{
		Identity: layerID, Parent: "base", Mode: "docker", Instruction: "COPY app /app",
		Dataset: layerDataset, Snapshot: "layer", CreatedAt: reconcileNow,
	}
	built := jail.Image{
		Identity: "demo:latest@sha256:" + strings.Repeat("b", 64), Repository: "demo", Tag: "latest",
		Digest: layerID, Kind: jail.ImageBuilt, BaseImage: "base", Layers: []string{layerID},
		Dataset: layerDataset, Snapshot: "layer",
	}
	validImages := state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion,
		Images:        []jail.Image{built},
		Layers:        []jail.Layer{layer},
	}

	t.Run("valid layers and built image", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = validImages
		datasets.datasets = []string{layerDataset}
		datasets.snapshotExists = func(context.Context, string, string) (bool, error) { return true, nil }
		if _, err := reconciler.Reconcile(context.Background()); err != nil {
			t.Fatalf("Reconcile error: %v", err)
		}
	})
	t.Run("missing layer dataset", func(t *testing.T) {
		reconciler, store, _, _, _, _ := newBuildReconcileFixture(t, nil)
		store.images = validImages
		_, err := reconciler.Reconcile(context.Background())
		if !errors.Is(err, state.ErrStateCorrupt) || !strings.Contains(err.Error(), "dataset") {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
	t.Run("layer snapshot error", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = validImages
		datasets.datasets = []string{layerDataset}
		datasets.snapshotExists = func(context.Context, string, string) (bool, error) { return false, boom }
		if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
	t.Run("layer snapshot missing", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = validImages
		datasets.datasets = []string{layerDataset}
		datasets.snapshotExists = func(context.Context, string, string) (bool, error) { return false, nil }
		if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, state.ErrStateCorrupt) {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
	t.Run("built image dataset missing", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = state.ImagesFile{SchemaVersion: 2, Images: []jail.Image{built}}
		datasets.datasets = nil
		if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, state.ErrStateCorrupt) {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
	t.Run("built image snapshot error", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = state.ImagesFile{SchemaVersion: 2, Images: []jail.Image{built}}
		datasets.datasets = []string{layerDataset}
		datasets.snapshotExists = func(context.Context, string, string) (bool, error) { return false, boom }
		if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
	t.Run("built image snapshot missing", func(t *testing.T) {
		reconciler, store, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
		store.images = state.ImagesFile{SchemaVersion: 2, Images: []jail.Image{built}}
		datasets.datasets = []string{layerDataset}
		datasets.snapshotExists = func(context.Context, string, string) (bool, error) { return false, nil }
		if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, state.ErrStateCorrupt) {
			t.Fatalf("Reconcile error = %v", err)
		}
	})
}

func TestReconcileOrphanScanFailures(t *testing.T) {
	boom := errors.New("scan")
	reconciler, _, _, _, _, _ := newBuildReconcileFixture(t, nil)
	reconciler.readDir = func(string) ([]os.DirEntry, error) { return nil, boom }
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("readDir error = %v", err)
	}
	reconciler, _, _, _, _, dataDir := newBuildReconcileFixture(t, nil)
	configPath := filepath.Join(dataDir, "build", "a1b2c3d4e5.conf")
	if err := os.WriteFile(configPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	reconciler.removeFile = func(string) error { return boom }
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("removeFile error = %v", err)
	}
	reconciler.removeFile = func(string) error { return os.ErrNotExist }
	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("removeFile absent error = %v", err)
	}
	reconciler, _, _, datasets, _, _ := newBuildReconcileFixture(t, nil)
	datasets.datasets = []string{"zroot/azkaban/build/a1b2c3d4e5"}
	datasets.destroyErr = boom
	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("orphan destroy error = %v", err)
	}
	reconciler, _, _, _, _, _ = newBuildReconcileFixture(t, nil)
	reconciler.buildDataDir = ""
	reconciler.buildDatasetRoot = ""
	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("empty cleanup config error = %v", err)
	}
	reconciler, _, _, _, _, _ = newBuildReconcileFixture(t, nil)
	reconciler.buildDataDir = t.TempDir()
	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("absent build config directory error = %v", err)
	}
}
