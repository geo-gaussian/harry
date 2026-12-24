package volume

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

var volumeTestTime = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

type fakeVolumeStore struct {
	state.Store
	volumes        state.VolumesFile
	jails          state.JailsFile
	lockErr        error
	loadVolumesErr error
	saveVolumesErr error
	loadJailsErr   error
	appendErr      error
	lockCalls      int
	saveCalls      int
	saved          state.VolumesFile
	events         []state.Event
}

func newFakeVolumeStore() *fakeVolumeStore {
	return &fakeVolumeStore{
		volumes: state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion},
		jails:   state.JailsFile{SchemaVersion: state.JailsSchemaVersion},
	}
}

func (f *fakeVolumeStore) Lock(context.Context) (state.Unlock, error) {
	f.lockCalls++
	if f.lockErr != nil {
		return nil, f.lockErr
	}
	return func() error { return nil }, nil
}

func (f *fakeVolumeStore) LoadVolumes(context.Context) (state.VolumesFile, error) {
	if f.loadVolumesErr != nil {
		return state.VolumesFile{}, f.loadVolumesErr
	}
	copied := f.volumes
	copied.Volumes = append([]jail.Volume(nil), f.volumes.Volumes...)
	return copied, nil
}

func (f *fakeVolumeStore) SaveVolumes(_ context.Context, file state.VolumesFile) error {
	f.saveCalls++
	if f.saveVolumesErr != nil {
		return f.saveVolumesErr
	}
	file.SchemaVersion = state.VolumesSchemaVersion
	f.saved = file
	f.volumes = file
	return nil
}

func (f *fakeVolumeStore) LoadJails(context.Context) (state.JailsFile, error) {
	if f.loadJailsErr != nil {
		return state.JailsFile{}, f.loadJailsErr
	}
	copied := f.jails
	copied.Jails = append([]jail.Jail(nil), f.jails.Jails...)
	return copied, nil
}

func (f *fakeVolumeStore) AppendEvent(_ context.Context, event state.Event) error {
	if f.appendErr != nil {
		return f.appendErr
	}
	f.events = append(f.events, event)
	return nil
}

type fakeVolumeZFS struct {
	zfs.Manager
	ensureErr     error
	ensureCreated bool
	ensureCalls   []string
	setErr        error
	setErrAt      string
	setCalls      []string
	destroyErr    error
	destroyCalls  []string
}

func (f *fakeVolumeZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	f.ensureCalls = append(f.ensureCalls, name)
	if f.ensureErr != nil {
		return false, f.ensureErr
	}
	return f.ensureCreated, nil
}

func (f *fakeVolumeZFS) SetProperty(_ context.Context, dataset, key, value string) error {
	f.setCalls = append(f.setCalls, dataset+" "+key+"="+value)
	if f.setErr != nil && (f.setErrAt == "" || f.setErrAt == key) {
		return f.setErr
	}
	return nil
}

func (f *fakeVolumeZFS) Destroy(_ context.Context, dataset string, recursive bool) error {
	f.destroyCalls = append(f.destroyCalls, dataset)
	if !recursive {
		return errors.New("volume destroy was not recursive")
	}
	return f.destroyErr
}

func newVolumeTestService(store state.Store, datasets zfs.Manager) *Service {
	service := New(store, datasets, "zroot/azkaban")
	service.now = func() time.Time { return volumeTestTime }
	service.newID = func() (string, error) { return "d1e2f3a4b5", nil }
	return service
}

func existingVolume(id, name string) jail.Volume {
	encoded := name
	return jail.Volume{
		ID: id, Name: name, Driver: "local",
		Dataset: "zroot/azkaban/volumes/" + encoded, Mountpoint: "/zroot/azkaban/volumes/" + encoded,
		Scope: "local", CreatedAt: volumeTestTime.Add(-time.Hour),
	}
}

func TestNewVolumeID(t *testing.T) {
	original := volumeIDRandRead
	t.Cleanup(func() { volumeIDRandRead = original })

	volumeIDRandRead = func(buffer []byte) (int, error) {
		copy(buffer, []byte{0xde, 0xad, 0xbe, 0xef, 0x01})
		return len(buffer), nil
	}
	id, err := newVolumeID()
	if err != nil || id != "deadbeef01" {
		t.Fatalf("newVolumeID = %q, %v, want deadbeef01", id, err)
	}

	boom := errors.New("random boom")
	volumeIDRandRead = func([]byte) (int, error) { return 0, boom }
	if _, err := newVolumeID(); !errors.Is(err, boom) {
		t.Fatalf("newVolumeID random error = %v, want boom", err)
	}
}

func TestValidateCreateOptions(t *testing.T) {
	valid := []CreateOptions{
		{},
		{Name: "data", Driver: "local"},
		{Name: "data.1-x", Driver: "zfs", Labels: map[string]string{"env": "dev"},
			Options: map[string]string{"compression": "LZ4"}},
	}
	for _, options := range valid {
		if err := ValidateCreateOptions(options); err != nil {
			t.Errorf("ValidateCreateOptions(%+v) error: %v", options, err)
		}
	}

	cases := []struct {
		name    string
		options CreateOptions
	}{
		{name: "invalid name", options: CreateOptions{Name: "-bad"}},
		{name: "invalid driver", options: CreateOptions{Name: "data", Driver: "other"}},
		{name: "empty label key", options: CreateOptions{Labels: map[string]string{"": "x"}}},
		{name: "invalid label key", options: CreateOptions{Labels: map[string]string{"-bad": "x"}}},
		{name: "label control", options: CreateOptions{Labels: map[string]string{"ok": "bad\nvalue"}}},
		{name: "unsupported option", options: CreateOptions{Options: map[string]string{"quota": "1g"}}},
		{name: "option control", options: CreateOptions{Options: map[string]string{"compression": "lz4\n"}}},
		{name: "invalid compression", options: CreateOptions{Options: map[string]string{"compression": "brotli"}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := ValidateCreateOptions(testCase.options); !errors.Is(err, ErrInvalidOptions) {
				t.Fatalf("ValidateCreateOptions error = %v, want ErrInvalidOptions", err)
			}
		})
	}
}

func TestNormalizeDatasetRoot(t *testing.T) {
	for _, root := range []string{"zroot/azkaban", "zroot/azkaban/", "zroot"} {
		clean, err := normalizeDatasetRoot(root)
		if err != nil || clean == "" {
			t.Errorf("normalizeDatasetRoot(%q) = %q, %v", root, clean, err)
		}
	}
	for _, root := range []string{"", "/zroot", ".", "..", "zroot/../azkaban", "zroot//azkaban", "zroot/az\x01root"} {
		if _, err := normalizeDatasetRoot(root); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("normalizeDatasetRoot(%q) error = %v, want ErrInvalidOptions", root, err)
		}
	}
}

func TestCreateVolume(t *testing.T) {
	store := newFakeVolumeStore()
	datasets := &fakeVolumeZFS{ensureCreated: true}
	service := newVolumeTestService(store, datasets)

	record, err := service.Create(context.Background(), CreateOptions{
		Name: "data", Driver: "zfs",
		Labels:  map[string]string{"env": "test"},
		Options: map[string]string{"compression": "LZ4"},
	})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if record.ID != "d1e2f3a4b5" || record.Name != "data" || record.Driver != "zfs" ||
		record.Dataset != "zroot/azkaban/volumes/data" ||
		record.Mountpoint != "/zroot/azkaban/volumes/data" ||
		record.Scope != "local" || !record.CreatedAt.Equal(volumeTestTime) ||
		record.Labels["env"] != "test" || record.Options["compression"] != "lz4" {
		t.Errorf("created record = %+v", record)
	}
	if strings.Join(datasets.ensureCalls, ",") != "zroot/azkaban/volumes/data" {
		t.Errorf("EnsureDataset calls = %v", datasets.ensureCalls)
	}
	wantProps := []string{
		"zroot/azkaban/volumes/data mountpoint=/zroot/azkaban/volumes/data",
		"zroot/azkaban/volumes/data compression=lz4",
	}
	if strings.Join(datasets.setCalls, "|") != strings.Join(wantProps, "|") {
		t.Errorf("SetProperty calls = %v, want %v", datasets.setCalls, wantProps)
	}
	if len(store.saved.Volumes) != 1 || store.saved.Volumes[0].Name != "data" || store.lockCalls != 1 {
		t.Errorf("saved volumes = %+v, lockCalls=%d", store.saved, store.lockCalls)
	}
	if len(store.events) != 1 || store.events[0].Action != "volume.create" ||
		store.events[0].Subject != record.ID || store.events[0].Outcome != state.OutcomeSuccess ||
		store.events[0].Detail["name"] != "data" || store.events[0].Detail["driver"] != "zfs" {
		t.Errorf("events = %+v", store.events)
	}
}

func TestCreateVolumeGeneratesNameAndDefaults(t *testing.T) {
	store := newFakeVolumeStore()
	datasets := &fakeVolumeZFS{ensureCreated: true}
	service := newVolumeTestService(store, datasets)

	record, err := service.Create(context.Background(), CreateOptions{})
	if err != nil {
		t.Fatalf("Create generated error: %v", err)
	}
	if record.Name != "volume-d1e2f3a4b5" || record.Driver != "local" ||
		record.Dataset != "zroot/azkaban/volumes/volume-d1e2f3a4b5" ||
		record.Labels != nil || record.Options != nil {
		t.Errorf("generated record = %+v", record)
	}
	if len(datasets.setCalls) != 1 {
		t.Errorf("SetProperty calls = %v, want only mountpoint", datasets.setCalls)
	}
}

func TestCreateVolumeValidationAndLockErrors(t *testing.T) {
	boom := errors.New("boom")

	store := newFakeVolumeStore()
	datasets := &fakeVolumeZFS{ensureCreated: true}
	service := newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "bad name"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid name error = %v", err)
	}
	if len(datasets.ensureCalls) != 0 || store.lockCalls != 0 {
		t.Error("invalid name mutated storage or state")
	}

	service = newVolumeTestService(store, datasets)
	service.datasetRoot = "/abs"
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid dataset root error = %v", err)
	}

	service = newVolumeTestService(store, datasets)
	service.newID = func() (string, error) { return "", boom }
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("id generation error = %v", err)
	}

	service = newVolumeTestService(store, datasets)
	service.newID = func() (string, error) { return "bad", nil }
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid generated id error = %v", err)
	}

	store = newFakeVolumeStore()
	store.lockErr = boom
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("lock error = %v", err)
	}

	store = newFakeVolumeStore()
	store.loadVolumesErr = boom
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("load volumes error = %v", err)
	}
}

func TestCreateVolumeDuplicateAndEncodingErrors(t *testing.T) {
	datasets := &fakeVolumeZFS{ensureCreated: true}

	store := newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{existingVolume("e1e2f3a4b5", "data")}
	service := newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate name error = %v", err)
	}

	store = newFakeVolumeStore()
	store.volumes.Volumes = []jail.Volume{existingVolume("d1e2f3a4b5", "other")}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate id error = %v", err)
	}

	store = newFakeVolumeStore()
	service = newVolumeTestService(store, datasets)
	longName := strings.Repeat("a", 201)
	if _, err := service.Create(context.Background(), CreateOptions{Name: longName}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("encoding budget error = %v, want ErrInvalidOptions", err)
	}
	if len(datasets.ensureCalls) != 0 {
		t.Errorf("failed validation called EnsureDataset: %v", datasets.ensureCalls)
	}
}

func TestCreateVolumeStorageAndSaveFailures(t *testing.T) {
	boom := errors.New("boom")

	store := newFakeVolumeStore()
	datasets := &fakeVolumeZFS{ensureErr: boom}
	service := newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("EnsureDataset error = %v", err)
	}

	store = newFakeVolumeStore()
	datasets = &fakeVolumeZFS{ensureCreated: false}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, ErrStorageExists) {
		t.Fatalf("unrecorded dataset error = %v", err)
	}

	for _, testCase := range []struct {
		name       string
		setErr     error
		setErrAt   string
		destroyErr error
		wantJoined bool
	}{
		{name: "mountpoint error", setErr: boom, setErrAt: "mountpoint"},
		{name: "compression error", setErr: boom, setErrAt: "compression"},
		{name: "cleanup not found", setErr: boom, setErrAt: "mountpoint", destroyErr: zfs.ErrNotFound},
		{name: "cleanup failure", setErr: boom, setErrAt: "mountpoint", destroyErr: errors.New("destroy boom"), wantJoined: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store = newFakeVolumeStore()
			datasets = &fakeVolumeZFS{
				ensureCreated: true, setErr: testCase.setErr, setErrAt: testCase.setErrAt,
				destroyErr: testCase.destroyErr,
			}
			service = newVolumeTestService(store, datasets)
			_, err := service.Create(context.Background(), CreateOptions{
				Name: "data", Options: map[string]string{"compression": "lz4"},
			})
			if !errors.Is(err, boom) {
				t.Fatalf("Create error = %v, want boom", err)
			}
			if len(datasets.destroyCalls) != 1 || store.saveCalls != 0 {
				t.Errorf("destroyCalls=%v saveCalls=%d", datasets.destroyCalls, store.saveCalls)
			}
			joined := strings.Contains(err.Error(), "removing partial volume dataset")
			if joined != testCase.wantJoined {
				t.Errorf("joined cleanup error = %v, want joined=%v", err, testCase.wantJoined)
			}
		})
	}

	store = newFakeVolumeStore()
	store.saveVolumesErr = boom
	datasets = &fakeVolumeZFS{ensureCreated: true}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("SaveVolumes error = %v", err)
	}
	if len(datasets.destroyCalls) != 1 {
		t.Errorf("SaveVolumes failure did not destroy dataset: %v", datasets.destroyCalls)
	}

	store = newFakeVolumeStore()
	store.appendErr = boom
	datasets = &fakeVolumeZFS{ensureCreated: true}
	service = newVolumeTestService(store, datasets)
	if _, err := service.Create(context.Background(), CreateOptions{Name: "data"}); !errors.Is(err, boom) {
		t.Fatalf("AppendEvent error = %v", err)
	}
}
