package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

var engineFixedTime = time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)

type engineHarness struct {
	store      *fakeEngineStore
	realStore  *state.FileStore
	zfs        *fakeEngineZFS
	engine     *Engine
	publisher  *fakeLayerPublisher
	jails      *fakeBuildJail
	leases     *fakeAddressLeaser
	dataDir    string
	contextDir string
	workRoot   string
	base       jail.Image
}

func newEngineHarness(t *testing.T) *engineHarness {
	t.Helper()
	dataDir := t.TempDir()
	realStore := state.New(dataDir)
	store := &fakeEngineStore{Store: realStore}
	datasets := newFakeEngineZFS()
	contextDir := t.TempDir()
	workRoot := t.TempDir()
	h := &engineHarness{
		store: store, realStore: realStore, zfs: datasets,
		dataDir: dataDir, contextDir: contextDir, workRoot: workRoot,
	}
	h.publisher = &fakeLayerPublisher{}
	h.jails = &fakeBuildJail{}
	h.leases = &fakeAddressLeaser{address: "10.0.0.9"}
	h.base = h.seedBaseImage(t)
	h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
		h.makeWorkingDir(t, workDataset)
		return nil
	}
	h.publisher.onPublish = h.publishLayer
	h.engine = NewEngine(store, datasets, nil, h.jails)
	resolverPath := filepath.Join(workRoot, "resolv.conf")
	if err := os.WriteFile(resolverPath, []byte("nameserver 127.0.0.1\n"), 0o600); err != nil {
		t.Fatalf("write test resolver: %v", err)
	}
	h.engine.resolverPath = resolverPath
	h.engine.publisher = h.publisher
	h.engine.leases = h.leases
	h.engine.fileOps = ownerTrackingOps(new([]ownershipRecord))
	h.engine.now = func() time.Time { return engineFixedTime }
	h.engine.newID = func() (string, error) { return "a1b2c3d4e5", nil }
	return h
}

func (h *engineHarness) seedBaseImage(t *testing.T) jail.Image {
	t.Helper()
	digest := "sha256:" + strings.Repeat("a", 64)
	base := jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + digest, Repository: "freebsd", Tag: "14.5-RELEASE",
		Digest: digest, Kind: jail.ImagePulled, Dataset: "zroot/azkaban/potions/base",
		Snapshot: "base", EncodingVersion: 1, SizeBytes: 1024,
		Architecture: "amd64", Release: "14.5-RELEASE", CreatedAt: engineFixedTime,
	}
	if err := h.realStore.SaveImages(context.Background(), state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion, Images: []jail.Image{base},
	}); err != nil {
		t.Fatalf("seed base image: %v", err)
	}
	h.zfs.addSnapshot(base.Dataset, base.Snapshot)
	h.zfs.setProperty(base.Dataset, "mountpoint", filepath.Join(h.workRoot, "base"))
	h.zfs.setProperty(base.Dataset, "mounted", "yes")
	return base
}

func (h *engineHarness) makeWorkingDir(t *testing.T, dataset string) string {
	t.Helper()
	dir, err := os.MkdirTemp(h.workRoot, "working-")
	if err != nil {
		t.Fatalf("create working dir: %v", err)
	}
	h.zfs.setProperty(dataset, "mountpoint", dir)
	h.zfs.setProperty(dataset, "mounted", "yes")
	return dir
}

func (h *engineHarness) publishLayer(_ context.Context, workDataset, layerDataset, identity, parent, mode string) error {
	dir := h.zfs.property(workDataset, "mountpoint")
	h.zfs.addSnapshot(layerDataset, LayerSnapshotName)
	if dir != "" {
		h.zfs.setProperty(layerDataset, "mountpoint", dir)
		h.zfs.setProperty(layerDataset, "mounted", "yes")
	}
	h.zfs.setProperty(layerDataset, "harry-potter:layer", identity)
	h.zfs.setProperty(layerDataset, "harry-potter:parent", parent)
	h.zfs.setProperty(layerDataset, "harry-potter:mode", mode)
	return nil
}

func (h *engineHarness) options(tag string) Options {
	return Options{
		ContextDir: h.contextDir, Tag: tag,
		DatasetRoot: "zroot/azkaban", DataDir: h.dataDir,
	}
}

func readBuildFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "build", name))
	if err != nil {
		t.Fatalf("read build fixture %s: %v", name, err)
	}
	return string(data)
}

func (h *engineHarness) useFixture(t *testing.T, name string) {
	t.Helper()
	h.writeJailfile(t, "Jailfile", readBuildFixture(t, name))
}

func (h *engineHarness) writeJailfile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.contextDir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write build file: %v", err)
	}
}

func (h *engineHarness) writeContextFile(t *testing.T, relative, content string) {
	t.Helper()
	target := filepath.Join(h.contextDir, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("create context dir: %v", err)
	}
	if err := os.WriteFile(target, []byte(content), 0o640); err != nil {
		t.Fatalf("write context file: %v", err)
	}
}

func (h *engineHarness) loadsBuilds(t *testing.T) state.BuildsFile {
	t.Helper()
	builds, err := h.realStore.LoadBuilds(context.Background())
	if err != nil {
		t.Fatalf("load builds: %v", err)
	}
	return builds
}

func (h *engineHarness) loadsImages(t *testing.T) state.ImagesFile {
	t.Helper()
	images, err := h.realStore.LoadImages(context.Background())
	if err != nil {
		t.Fatalf("load images: %v", err)
	}
	return images
}

func (h *engineHarness) events() []state.Event {
	return append([]state.Event(nil), h.store.events...)
}

func hasEventAction(events []state.Event, action string) bool {
	for _, event := range events {
		if event.Action == action {
			return true
		}
	}
	return false
}

func eventActions(events []state.Event) []string {
	actions := make([]string, 0, len(events))
	for _, event := range events {
		actions = append(actions, event.Action)
	}
	return actions
}

func (h *engineHarness) directSession(planned plannedBuild) *buildSession {
	if planned.selection.Mode == "" {
		planned.selection = jailfile.Selection{Path: filepath.Join(h.contextDir, "Jailfile"), Mode: jailfile.ModeBSD}
	}
	if planned.base.Identity == "" {
		planned.base = h.base
	}
	return &buildSession{
		e: h.engine, ctx: context.Background(), options: h.options("demo:latest"),
		planned: planned, repo: "demo", tag: "latest", id: "a1b2c3d4e5",
		workingDataset: "zroot/azkaban/build/a1b2c3d4e5", jailName: "hp-build-a1b2c3d4e5",
		configPath:     filepath.Join(h.dataDir, "build", "a1b2c3d4e5.conf"),
		parentSnapshot: h.base.Dataset + "@" + h.base.Snapshot,
	}
}
