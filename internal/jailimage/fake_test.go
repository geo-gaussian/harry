package jailimage

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeStore struct {
	state.Store
	loadJailsErr  error
	loadJailsFile *state.JailsFile
	loadImagesErr error
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()
	return &fakeStore{Store: state.New(t.TempDir())}
}

func (s *fakeStore) LoadJails(ctx context.Context) (state.JailsFile, error) {
	if s.loadJailsErr != nil {
		return state.JailsFile{}, s.loadJailsErr
	}
	if s.loadJailsFile != nil {
		return *s.loadJailsFile, nil
	}
	return s.Store.LoadJails(ctx)
}

func (s *fakeStore) LoadImages(ctx context.Context) (state.ImagesFile, error) {
	if s.loadImagesErr != nil {
		return state.ImagesFile{}, s.loadImagesErr
	}
	return s.Store.LoadImages(ctx)
}

type fakeDatasets struct {
	snapshots         map[string]bool
	datasets          map[string]bool
	mountpoints       map[string]string
	mounted           map[string]string
	diff              []zfs.DiffEntry
	diffErr           error
	existsErr         error
	snapshotExistsErr error
	getErrAt          string
	getErr            error
	calls             []string
}

func newFakeDatasets() *fakeDatasets {
	return &fakeDatasets{
		snapshots: map[string]bool{}, datasets: map[string]bool{},
		mountpoints: map[string]string{}, mounted: map[string]string{},
	}
}

func (f *fakeDatasets) record(call string) { f.calls = append(f.calls, call) }
func (f *fakeDatasets) EnsureDataset(context.Context, string) (bool, error) {
	return true, nil
}
func (f *fakeDatasets) Exists(_ context.Context, name string) (bool, error) {
	f.record("exists:" + name)
	return f.datasets[name], f.existsErr
}
func (f *fakeDatasets) List(context.Context) ([]string, error)         { return nil, nil }
func (f *fakeDatasets) Snapshot(context.Context, string, string) error { return nil }
func (f *fakeDatasets) SnapshotExists(_ context.Context, dataset, snapshot string) (bool, error) {
	key := dataset + "@" + snapshot
	f.record("snapshot-exists:" + key)
	return f.snapshots[key], f.snapshotExistsErr
}
func (f *fakeDatasets) ListSnapshots(context.Context, string) ([]string, error) { return nil, nil }
func (f *fakeDatasets) Clone(context.Context, string, string) error             { return nil }
func (f *fakeDatasets) Diff(context.Context, string, string) ([]string, error)  { return nil, nil }
func (f *fakeDatasets) DiffEntries(context.Context, string, string) ([]zfs.DiffEntry, error) {
	return append([]zfs.DiffEntry(nil), f.diff...), f.diffErr
}
func (f *fakeDatasets) Mount(context.Context, string) error                   { return nil }
func (f *fakeDatasets) Unmount(context.Context, string, bool) error           { return nil }
func (f *fakeDatasets) Destroy(context.Context, string, bool) error           { return nil }
func (f *fakeDatasets) DestroySnapshot(context.Context, string, string) error { return nil }
func (f *fakeDatasets) SendReceive(context.Context, string, string) error     { return nil }
func (f *fakeDatasets) Rename(context.Context, string, string) error          { return nil }
func (f *fakeDatasets) GetProperty(_ context.Context, dataset, key string) (string, error) {
	f.record("get:" + dataset + ":" + key)
	if f.getErrAt == key && f.getErr != nil {
		return "", f.getErr
	}
	switch key {
	case "mountpoint":
		return f.mountpoints[dataset], nil
	case "mounted":
		if value := f.mounted[dataset]; value != "" {
			return value, nil
		}
		return "yes", nil
	default:
		return "", nil
	}
}
func (f *fakeDatasets) SetProperty(context.Context, string, string, string) error { return nil }

type fakeJails struct{}

func (f *fakeJails) Start(context.Context, jail.Params) (int, error) { return 0, nil }
func (f *fakeJails) List(context.Context) ([]jail.Runtime, error)    { return nil, nil }
func (f *fakeJails) Exec(context.Context, string, []string, bool) (runner.Result, error) {
	return runner.Result{}, nil
}
func (f *fakeJails) Stop(context.Context, string, string, time.Duration) error { return nil }
func (f *fakeJails) Remove(context.Context, string) error                      { return nil }
func (f *fakeJails) Unmount(context.Context, string) error                     { return nil }

type commitFixture struct {
	ops         *Operations
	store       *fakeStore
	datasets    *fakeDatasets
	jails       *fakeJails
	record      jail.Jail
	base        jail.Image
	root        string
	datasetRoot string
}

func testBaseImage() jail.Image {
	return jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("a", 64),
		Kind: jail.ImagePulled, Dataset: "tank/harry/images/base", Snapshot: "base",
		EncodingVersion: 1, Config: jail.ImageConfig{Env: map[string]string{"BASE": "1"}},
		CreatedAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}
}

func newCommitFixture(t *testing.T, configure func(*commitFixture)) *commitFixture {
	t.Helper()
	store := newFakeStore(t)
	datasets := newFakeDatasets()
	jails := &fakeJails{}
	root := t.TempDir()
	base := testBaseImage()
	record := jail.Jail{
		ID: "a1b2c3d4e5", Name: "demo", State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		Image:         jail.ImageRef{Identity: base.Identity, Repository: base.Repository, Tag: base.Tag, Digest: base.Digest},
		Dataset:       "tank/harry/jails/a1b2c3d4e5",
		RestartPolicy: jail.RestartNo, Hostname: "demo",
	}
	ctx := context.Background()
	if err := store.SaveImages(ctx, state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion, Images: []jail.Image{base},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{record},
	}); err != nil {
		t.Fatal(err)
	}
	datasets.snapshots[base.Dataset+"@"+base.Snapshot] = true
	datasets.datasets[record.Dataset] = true
	datasets.mountpoints[record.Dataset] = root
	datasets.mounted[record.Dataset] = "yes"
	fixture := &commitFixture{
		ops: &Operations{
			store: store, datasets: datasets, jails: jails,
			now:      func() time.Time { return time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) },
			readFile: os.ReadFile, lstat: os.Lstat, readLink: os.Readlink,
			open: func(name string) (io.ReadCloser, error) { return os.Open(name) },
		},
		store: store, datasets: datasets, jails: jails, record: record, base: base,
		root: root, datasetRoot: "tank/harry",
	}
	if configure != nil {
		configure(fixture)
	}
	return fixture
}

func (f *commitFixture) setDiff(entries ...zfs.DiffEntry) { f.datasets.diff = entries }

func (f *commitFixture) diffPath(relative string) string {
	return fmt.Sprintf("%s/%s", strings.TrimRight(f.root, "/"), strings.TrimLeft(relative, "/"))
}

var errBoom = fmt.Errorf("boom")
