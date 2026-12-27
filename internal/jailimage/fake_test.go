package jailimage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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
	lockErr         error
	loadJailsErr    error
	loadJailsFile   *state.JailsFile
	loadImagesErr   error
	loadImagesErrAt int
	loadImagesCalls int
	saveImagesErr   error
	saveImagesAt    int
	saveImagesCalls int
	saveImagesHook  func(int, state.ImagesFile) error
	appendErr       error
	appends         int
	events          []state.Event
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()
	return &fakeStore{Store: state.New(t.TempDir())}
}

func (s *fakeStore) Lock(ctx context.Context) (state.Unlock, error) {
	if s.lockErr != nil {
		return nil, s.lockErr
	}
	return s.Store.Lock(ctx)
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
	s.loadImagesCalls++
	if s.loadImagesErr != nil && (s.loadImagesErrAt == 0 || s.loadImagesErrAt == s.loadImagesCalls) {
		return state.ImagesFile{}, s.loadImagesErr
	}
	return s.Store.LoadImages(ctx)
}

func (s *fakeStore) SaveImages(ctx context.Context, file state.ImagesFile) error {
	s.saveImagesCalls++
	if s.saveImagesHook != nil {
		if err := s.saveImagesHook(s.saveImagesCalls, file); err != nil {
			return err
		}
	}
	if s.saveImagesErr != nil && (s.saveImagesAt == 0 || s.saveImagesAt == s.saveImagesCalls) {
		return s.saveImagesErr
	}
	return s.Store.SaveImages(ctx, file)
}

func (s *fakeStore) AppendEvent(ctx context.Context, event state.Event) error {
	s.appends++
	if s.appendErr != nil {
		return s.appendErr
	}
	if err := s.Store.AppendEvent(ctx, event); err != nil {
		return err
	}
	s.events = append(s.events, event)
	return nil
}

type fakeDatasets struct {
	snapshots           map[string]bool
	datasets            map[string]bool
	mountpoints         map[string]string
	mounted             map[string]string
	diff                []zfs.DiffEntry
	diffErr             error
	existsErr           error
	snapshotExistsErr   error
	snapshotExistsErrAt string
	getErrAt            string
	getErr              error
	getHook             func(dataset, key string) (string, error)
	ensureErr           error
	ensureErrAt         string
	ensureHook          func(name string)
	snapshotErr         error
	destroySnapshotErr  error
	cloneErr            error
	cloneHook           func(snapshot, target string)
	sendReceiveErr      error
	layerSnapshotErr    error
	mountErr            error
	mountErrAt          string
	mountHook           func(dataset string)
	unmountErr          error
	unmountErrAt        string
	setPropertyErrAt    string
	setPropertyErr      error
	destroyErr          error
	destroyAt           string
	calls               []string
	properties          map[string]string
}

func newFakeDatasets() *fakeDatasets {
	return &fakeDatasets{
		snapshots: map[string]bool{}, datasets: map[string]bool{},
		mountpoints: map[string]string{}, mounted: map[string]string{},
		properties: map[string]string{},
	}
}

func (f *fakeDatasets) record(call string) { f.calls = append(f.calls, call) }

func (f *fakeDatasets) EnsureDataset(_ context.Context, name string) (bool, error) {
	f.record("ensure:" + name)
	if f.ensureErr != nil && (f.ensureErrAt == "" || f.ensureErrAt == name) {
		return false, f.ensureErr
	}
	created := !f.datasets[name]
	f.datasets[name] = true
	if f.ensureHook != nil {
		f.ensureHook(name)
	}
	return created, nil
}

func (f *fakeDatasets) Exists(_ context.Context, name string) (bool, error) {
	f.record("exists:" + name)
	return f.datasets[name], f.existsErr
}

func (f *fakeDatasets) List(context.Context) ([]string, error) { return nil, nil }

func (f *fakeDatasets) Snapshot(_ context.Context, dataset, snapshot string) error {
	f.record("snapshot:" + dataset + "@" + snapshot)
	if f.snapshotErr != nil {
		return f.snapshotErr
	}
	if f.layerSnapshotErr != nil && snapshot == "layer" {
		return f.layerSnapshotErr
	}
	key := dataset + "@" + snapshot
	if f.snapshots[key] {
		return zfs.ErrExists
	}
	f.snapshots[key] = true
	return nil
}

func (f *fakeDatasets) SnapshotExists(_ context.Context, dataset, snapshot string) (bool, error) {
	key := dataset + "@" + snapshot
	f.record("snapshot-exists:" + key)
	if f.snapshotExistsErr != nil && (f.snapshotExistsErrAt == "" || f.snapshotExistsErrAt == key) {
		return false, f.snapshotExistsErr
	}
	return f.snapshots[key], nil
}

func (f *fakeDatasets) ListSnapshots(context.Context, string) ([]string, error) { return nil, nil }

func (f *fakeDatasets) Clone(_ context.Context, snapshot, target string) error {
	f.record("clone:" + snapshot + "->" + target)
	if f.cloneErr != nil {
		return f.cloneErr
	}
	if !f.snapshots[snapshot] {
		return zfs.ErrNotFound
	}
	if f.datasets[target] {
		return zfs.ErrExists
	}
	f.datasets[target] = true
	if f.cloneHook != nil {
		f.cloneHook(snapshot, target)
	}
	return nil
}

func (f *fakeDatasets) Diff(context.Context, string, string) ([]string, error) { return nil, nil }

func (f *fakeDatasets) SendReceive(_ context.Context, snapshot, target string) error {
	f.record("send-receive:" + snapshot + "->" + target)
	if f.sendReceiveErr != nil {
		return f.sendReceiveErr
	}
	if !f.snapshots[snapshot] {
		return zfs.ErrNotFound
	}
	if f.datasets[target] {
		return zfs.ErrExists
	}
	f.datasets[target] = true
	if index := strings.Index(snapshot, "@"); index >= 0 {
		f.snapshots[target+snapshot[index:]] = true
	}
	return nil
}

func (f *fakeDatasets) DiffEntries(context.Context, string, string) ([]zfs.DiffEntry, error) {
	return append([]zfs.DiffEntry(nil), f.diff...), f.diffErr
}

func (f *fakeDatasets) Mount(_ context.Context, dataset string) error {
	f.record("mount:" + dataset)
	if f.mountErr != nil && (f.mountErrAt == "" || f.mountErrAt == dataset) {
		return f.mountErr
	}
	f.mounted[dataset] = "yes"
	if f.mountHook != nil {
		f.mountHook(dataset)
	}
	return nil
}

func (f *fakeDatasets) Unmount(_ context.Context, dataset string, _ bool) error {
	f.record("unmount:" + dataset)
	if f.unmountErr != nil && (f.unmountErrAt == "" || f.unmountErrAt == dataset) {
		return f.unmountErr
	}
	f.mounted[dataset] = "no"
	return nil
}

func (f *fakeDatasets) Destroy(_ context.Context, dataset string, _ bool) error {
	f.record("destroy:" + dataset)
	if f.destroyErr != nil && (f.destroyAt == "" || f.destroyAt == dataset) {
		return f.destroyErr
	}
	if !f.datasets[dataset] {
		return zfs.ErrNotFound
	}
	delete(f.datasets, dataset)
	for key := range f.snapshots {
		if strings.HasPrefix(key, dataset+"@") {
			delete(f.snapshots, key)
		}
	}
	return nil
}

func (f *fakeDatasets) DestroySnapshot(_ context.Context, dataset, snapshot string) error {
	f.record("destroy-snapshot:" + dataset + "@" + snapshot)
	if f.destroySnapshotErr != nil {
		return f.destroySnapshotErr
	}
	key := dataset + "@" + snapshot
	if !f.snapshots[key] {
		return zfs.ErrNotFound
	}
	delete(f.snapshots, key)
	return nil
}

func (f *fakeDatasets) Rename(context.Context, string, string) error { return nil }

func (f *fakeDatasets) GetProperty(_ context.Context, dataset, key string) (string, error) {
	f.record("get:" + dataset + ":" + key)
	if f.getHook != nil {
		value, err := f.getHook(dataset, key)
		if err != nil {
			return "", err
		}
		if value != "" {
			return value, nil
		}
	}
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

func (f *fakeDatasets) SetProperty(_ context.Context, dataset, key, value string) error {
	f.record("set:" + dataset + ":" + key)
	if f.setPropertyErrAt == key && f.setPropertyErr != nil {
		return f.setPropertyErr
	}
	f.properties[dataset+"|"+key] = value
	return nil
}

type fakeJails struct {
	execResult runner.Result
	execErr    error
	execHook   func(string, []string) (runner.Result, error)
	calls      [][]string
}

func (f *fakeJails) Start(context.Context, jail.Params) (int, error) { return 0, nil }
func (f *fakeJails) List(context.Context) ([]jail.Runtime, error)    { return nil, nil }
func (f *fakeJails) Exec(_ context.Context, ref string, command []string, _ bool) (runner.Result, error) {
	f.calls = append(f.calls, append([]string{ref}, command...))
	if f.execHook != nil {
		return f.execHook(ref, command)
	}
	return f.execResult, f.execErr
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
		Image: jail.ImageRef{
			Identity:   base.Identity,
			Repository: base.Repository,
			Tag:        base.Tag,
			Digest:     base.Digest,
		},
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
			readFile: os.ReadFile, readDir: os.ReadDir,
			lstat: os.Lstat, readLink: os.Readlink,
			open:       func(name string) (io.ReadCloser, error) { return os.Open(name) },
			createTemp: createImportTemp,
			removeFile: os.Remove,
		},
		store: store, datasets: datasets, jails: jails, record: record, base: base,
		root: root, datasetRoot: "tank/harry",
	}
	if configure != nil {
		configure(fixture)
	}
	return fixture
}

func (f *commitFixture) setDiff(paths ...zfs.DiffEntry) {
	f.datasets.diff = paths
}

func (f *commitFixture) diffPath(relative string) string {
	return filepath.Join(f.root, filepath.FromSlash(strings.TrimPrefix(relative, "/")))
}

func noError(t *testing.T, err error, label string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

var errBoom = errors.New("boom")
