package ops

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type volumeTestZFS struct {
	helper.ZFSManager
	ensureCreated bool
	ensureErr     error
	setErr        error
	destroyErr    error
	ensureCalls   []string
	setCalls      []string
	destroyCalls  []string
}

func (z *volumeTestZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	z.ensureCalls = append(z.ensureCalls, name)
	if z.ensureErr != nil {
		return false, z.ensureErr
	}
	return z.ensureCreated, nil
}

func (z *volumeTestZFS) SetProperty(_ context.Context, dataset, key, value string) error {
	z.setCalls = append(z.setCalls, dataset+" "+key+"="+value)
	return z.setErr
}

func (z *volumeTestZFS) Destroy(_ context.Context, dataset string, recursive bool) error {
	if !recursive {
		return errors.New("volume destroy was not recursive")
	}
	z.destroyCalls = append(z.destroyCalls, dataset)
	return z.destroyErr
}

type volumeTestMounter struct {
	validateErr error
	mountErr    error
	unmountErr  error
	validate    int
	mountRoots  []string
	unmountRoot []string
}

func (m *volumeTestMounter) Validate(context.Context, []jail.Mount) error {
	m.validate++
	return m.validateErr
}

func (m *volumeTestMounter) MountAll(_ context.Context, root string, _ []jail.Mount) error {
	m.mountRoots = append(m.mountRoots, root)
	return m.mountErr
}

func (m *volumeTestMounter) UnmountAll(_ context.Context, root string, _ []jail.Mount) error {
	m.unmountRoot = append(m.unmountRoot, root)
	return m.unmountErr
}

type volumeTestProber struct {
	calls []string
	err   error
}

func (p *volumeTestProber) Probe(
	_ context.Context, peer helper.PeerIdentity, kind helper.SourceKind, path string,
) error {
	p.calls = append(p.calls, strconv.FormatUint(uint64(peer.UID), 10)+":"+string(kind)+":"+path)
	return p.err
}

func newVolumeBackendFixture() (*volumeOperations, *volumeTestZFS, *volumeTestMounter, *volumeTestProber) {
	datasets := &volumeTestZFS{ensureCreated: true}
	mounter := &volumeTestMounter{}
	prober := &volumeTestProber{}
	operations, _ := newVolumeOperations(datasets, mounter, prober)
	return operations, datasets, mounter, prober
}

func TestNewVolumeOperationsAndHandler(t *testing.T) {
	datasets := &volumeTestZFS{}
	mounter := &volumeTestMounter{}
	prober := &volumeTestProber{}
	if _, err := newVolumeOperations(nil, mounter, prober); err == nil {
		t.Fatal("nil datasets accepted")
	}
	if _, err := newVolumeOperations(datasets, nil, prober); err == nil {
		t.Fatal("nil mounter accepted")
	}
	if _, err := newVolumeOperations(datasets, mounter, nil); err == nil {
		t.Fatal("nil prober accepted")
	}
	operations, err := newVolumeOperations(datasets, mounter, prober)
	if err != nil || operations.datasets != datasets || operations.mounter != mounter || operations.prober != prober {
		t.Fatalf("newVolumeOperations = %+v, %v", operations, err)
	}
}

func TestVolumeOperationsCreate(t *testing.T) {
	ctx := context.Background()
	operations, datasets, _, _ := newVolumeBackendFixture()
	record, err := operations.Create(ctx, helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "data", Driver: "zfs",
		Labels: map[string]string{"env": "test"}, Options: map[string]string{"compression": "LZ4"},
	}, nil)
	if err != nil || record.Name != "data" || record.Driver != "zfs" ||
		record.Dataset != "tank/harry/volumes/data" || record.Mountpoint != "/tank/harry/volumes/data" ||
		record.Labels["env"] != "test" || record.Options["compression"] != "lz4" {
		t.Fatalf("Create named = %+v, %v", record, err)
	}
	if len(datasets.ensureCalls) != 1 || len(datasets.setCalls) != 2 {
		t.Fatalf("named ZFS calls = %v %v", datasets.ensureCalls, datasets.setCalls)
	}
	record, err = operations.Create(ctx, helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Anonymous: true,
	}, []jail.Volume{{ID: "abcdef0123", Name: "existing"}})
	if err != nil || !record.Anonymous || !strings.HasPrefix(record.Name, "volume-") ||
		record.Dataset != "tank/harry/volumes/"+record.Name {
		t.Fatalf("Create anonymous = %+v, %v", record, err)
	}
	if _, err := operations.Create(ctx, helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "existing",
	}, []jail.Volume{{ID: "abcdef0123", Name: "existing"}}); !errors.Is(err, volume.ErrAlreadyExists) {
		t.Fatalf("Create duplicate error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := operations.Create(canceled, helper.VolumeCreateParams{DatasetRoot: "tank/harry"}, nil); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled Create error = %v", err)
	}
	operations, datasets, _, _ = newVolumeBackendFixture()
	datasets.ensureErr = errors.New("ensure failed")
	if _, err := operations.Create(ctx, helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "data",
	}, nil); err == nil {
		t.Fatal("Create ignored ZFS error")
	}
}

func TestVolumeRequestStore(t *testing.T) {
	ctx := context.Background()
	store := &volumeRequestStore{volumes: state.VolumesFile{
		SchemaVersion: state.VolumesSchemaVersion,
		Volumes:       []jail.Volume{{ID: "abcdef0123", Name: "data"}},
	}}
	unlock, err := store.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadVolumes(ctx)
	if err != nil || len(loaded.Volumes) != 1 || loaded.Volumes[0].Name != "data" {
		t.Fatalf("LoadVolumes = %+v, %v", loaded, err)
	}
	loaded.Volumes[0].Name = "changed"
	if store.volumes.Volumes[0].Name != "data" {
		t.Fatal("LoadVolumes did not copy")
	}
	if err := store.SaveVolumes(ctx, state.VolumesFile{Volumes: []jail.Volume{{Name: "next"}}}); err != nil {
		t.Fatal(err)
	}
	if store.volumes.SchemaVersion != state.VolumesSchemaVersion || store.volumes.Volumes[0].Name != "next" {
		t.Fatalf("SaveVolumes = %+v", store.volumes)
	}
	if err := store.AppendEvent(ctx, state.Event{Action: "volume.create"}); err != nil {
		t.Fatal(err)
	}
	if len(store.events) != 1 || store.events[0].Action != "volume.create" {
		t.Fatalf("events = %+v", store.events)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Lock(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Lock = %v", err)
	}
	if _, err := store.LoadVolumes(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LoadVolumes = %v", err)
	}
	if err := store.AppendEvent(canceled, state.Event{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled AppendEvent = %v", err)
	}
}

func TestVolumeOperationsDestroyMountAndUnmount(t *testing.T) {
	ctx := context.Background()
	operations, datasets, mounter, prober := newVolumeBackendFixture()
	record := jail.Volume{ID: "abcdef0123", Name: "data", Dataset: "tank/harry/volumes/data"}
	if err := operations.Destroy(ctx, record); err != nil {
		t.Fatal(err)
	}
	if len(datasets.destroyCalls) != 1 || datasets.destroyCalls[0] != record.Dataset {
		t.Fatalf("destroy calls = %v", datasets.destroyCalls)
	}
	if err := operations.Destroy(ctx, jail.Volume{}); !errors.Is(err, volume.ErrInvalidOptions) {
		t.Fatalf("empty Destroy error = %v", err)
	}
	datasets.destroyErr = zfs.ErrNotFound
	if err := operations.Destroy(ctx, record); err != nil {
		t.Fatalf("missing Destroy error = %v", err)
	}
	boom := errors.New("boom")
	datasets.destroyErr = boom
	if err := operations.Destroy(ctx, record); !errors.Is(err, boom) {
		t.Fatalf("Destroy error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := operations.Destroy(canceled, record); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Destroy = %v", err)
	}
	mounts := []jail.Mount{
		{Source: "/srv/data", Destination: "/data", Type: jail.MountTypeBind},
		{Source: "/tank/harry/volumes/vol", Destination: "/vol", Type: jail.MountTypeVolume},
	}
	if err := operations.ValidateMounts(ctx, helper.PeerIdentity{UID: 1000}, mounts); err != nil {
		t.Fatal(err)
	}
	if len(prober.calls) != 1 || mounter.validate != 1 {
		t.Fatalf("probe calls = %v validate = %d", prober.calls, mounter.validate)
	}
	prober.err = boom
	if err := operations.ValidateMounts(ctx, helper.PeerIdentity{UID: 1000}, mounts); !errors.Is(err, boom) {
		t.Fatalf("probe error = %v", err)
	}
	prober.err = nil
	if err := operations.ValidateMounts(ctx, helper.PeerIdentity{UID: 1000}, []jail.Mount{{
		Source: "/srv/data", Destination: "/data", Type: "other",
	}}); !errors.Is(err, volume.ErrInvalidMount) {
		t.Fatalf("unsupported mount error = %v", err)
	}
	mounter.validateErr = boom
	if err := operations.ValidateMounts(ctx, helper.PeerIdentity{UID: 1000}, nil); !errors.Is(err, boom) {
		t.Fatalf("mounter validate error = %v", err)
	}
	if err := operations.ValidateMounts(canceled, helper.PeerIdentity{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ValidateMounts = %v", err)
	}
	mounter.validateErr = nil
	if err := operations.Mount(ctx, "/tank/harry/jails/demo", mounts); err != nil {
		t.Fatal(err)
	}
	if len(mounter.mountRoots) != 1 || mounter.mountRoots[0] != "/tank/harry/jails/demo" {
		t.Fatalf("mount roots = %v", mounter.mountRoots)
	}
	mounter.mountErr = boom
	if err := operations.Mount(ctx, "/tank/harry/jails/demo", nil); !errors.Is(err, boom) {
		t.Fatalf("Mount error = %v", err)
	}
	if err := operations.Mount(canceled, "/tank/harry/jails/demo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Mount = %v", err)
	}
	mounter.mountErr = nil
	if err := operations.Unmount(ctx, "/tank/harry/jails/demo", mounts); err != nil {
		t.Fatal(err)
	}
	if len(mounter.unmountRoot) != 1 || mounter.unmountRoot[0] != "/tank/harry/jails/demo" {
		t.Fatalf("unmount roots = %v", mounter.unmountRoot)
	}
	mounter.unmountErr = boom
	if err := operations.Unmount(ctx, "/tank/harry/jails/demo", nil); !errors.Is(err, boom) {
		t.Fatalf("Unmount error = %v", err)
	}
	if err := operations.Unmount(canceled, "/tank/harry/jails/demo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Unmount = %v", err)
	}
}
