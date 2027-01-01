package lifecycle

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func newMountFixture(t *testing.T) (*runFixture, jail.Volume, string) {
	t.Helper()
	fixture := newRunFixture(t)
	volume := jail.Volume{ID: "bbbbbbbbbb", Name: "data", Driver: "local",
		Dataset: "zroot/harry/volumes/data", Mountpoint: t.TempDir(), Scope: "local"}
	fixture.store.volumes.Volumes = []jail.Volume{volume}
	return fixture, volume, t.TempDir()
}
func TestRunAndCreatePersistAndMountResolvedVolumes(t *testing.T) {
	fixture, volume, bindSource := newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/image", "/data"}
	fixture.store.jails.Jails = []jail.Jail{{ID: "cccccccccc", Name: "source", State: jail.StateStopped,
		Mounts: []jail.Mount{{Source: "/host/source", Destination: "/inherited",
			Type: jail.MountTypeBind, Origin: jail.MountOriginExplicit}}}}
	fixture.options.Volumes = []string{"data:/data", bindSource + ":/bind:ro"}
	fixture.options.VolumesFrom = []string{"source"}
	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(record.Mounts) != 4 || fixture.mounts.mountCalls != 1 ||
		fixture.mounts.mountRoot != fixture.datasets.mountpoint ||
		len(fixture.mounts.mounted) != 4 || fixture.mounts.validateCalls != 4 || fixture.mounts.unmountCalls != 0 {
		t.Fatalf("mounts=%+v mountCalls=%d root=%q validates=%d", record.Mounts, fixture.mounts.mountCalls,
			fixture.mounts.mountRoot, fixture.mounts.validateCalls)
	}
	imageVolume := record.Mounts[3]
	want := []jail.Mount{
		{
			Source:      volume.Mountpoint,
			Destination: "/data",
			Type:        jail.MountTypeVolume,
			VolumeName:  "data",
			Origin:      jail.MountOriginExplicit,
		},
		{
			Source:      bindSource,
			Destination: "/bind",
			Type:        jail.MountTypeBind,
			Origin:      jail.MountOriginExplicit,
			ReadOnly:    true,
		},
		{Source: "/host/source", Destination: "/inherited", Type: jail.MountTypeBind, Origin: jail.MountOriginVolumesFrom},
		{Source: imageVolume.Source, Destination: "/image", Type: jail.MountTypeVolume, VolumeName: imageVolume.VolumeName,
			Anonymous: true, Origin: jail.MountOriginImageVolume},
	}
	for index := range want {
		if record.Mounts[index] != want[index] {
			t.Errorf("mount %d = %+v, want %+v", index, record.Mounts[index], want[index])
		}
	}
	if len(fixture.store.volumes.Volumes) != 2 || fixture.store.volumesSaves != 1 ||
		!fixture.store.volumes.Volumes[1].Anonymous ||
		!strings.HasPrefix(fixture.store.volumes.Volumes[1].Dataset, "zroot/harry/volumes/volume-") {
		t.Fatalf("volumes=%+v saves=%d", fixture.store.volumes.Volumes, fixture.store.volumesSaves)
	}

	createFixture, _, _ := newMountFixture(t)
	createFixture.options.Volumes = []string{"data:/data"}
	createdJail, err := createFixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", createFixture.options)
	if err != nil || len(createdJail.Mounts) != 1 || createFixture.mounts.mountCalls != 1 ||
		createFixture.jails.starts != 0 || createdJail.State != jail.StateStopped {
		t.Fatalf("Create record=%+v err=%v starts=%d", createdJail, err, createFixture.jails.starts)
	}
}
func TestResolveMountErrorsBeforeMutation(t *testing.T) {
	boom := errors.New("boom")
	fixture, _, _ := newMountFixture(t)
	fixture.options.Volumes = []string{"data:/data"}
	fixture.store.loadVolumesErr = boom
	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) || len(fixture.datasets.clones) != 0 || fixture.store.jailsSaves != 0 {
		t.Fatalf("load volumes err=%v", err)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.options.Volumes = []string{"bad"}
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil || !strings.Contains(err.Error(), "volume specification") || len(fixture.datasets.clones) != 0 {
		t.Fatalf("invalid mount err=%v", err)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
	fixture.options.DatasetRoot = "/absolute"
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil || fixture.store.volumesSaves != 0 || len(fixture.datasets.clones) != 0 {
		t.Fatalf("anonymous create err=%v", err)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
	fixture.mounts.validateErr = boom
	destroyBoom := errors.New("destroy")
	fixture.datasets.destroyErr = destroyBoom
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) || !errors.Is(err, destroyBoom) || len(fixture.datasets.destroyed) != 1 ||
		fixture.store.volumesSaves != 0 || fixture.store.jailsSaves != 0 {
		t.Fatalf("validate+cleanup err=%v destroyed=%v", err, fixture.datasets.destroyed)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
	fixture.runner.mounts = nil
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) || len(fixture.datasets.destroyed) != 1 || fixture.store.jailsSaves != 0 {
		t.Fatalf("missing mounter err=%v destroyed=%v", err, fixture.datasets.destroyed)
	}
}
func TestMountProvisionAndRollbackFailures(t *testing.T) {
	boom := errors.New("boom")
	fixture, _, _ := newMountFixture(t)
	fixture.options.Volumes = []string{"data:/data"}
	fixture.mounts.mountErr = boom
	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) || len(fixture.datasets.destroyed) != 1 ||
		len(fixture.store.jails.Jails) != 0 || len(fixture.store.ports.Addresses) != 0 {
		t.Fatalf("mount failure err=%v jails=%+v", err, fixture.store.jails)
	}
	for _, failUnmount := range []bool{false, true} {
		fixture, _, _ = newMountFixture(t)
		fixture.options.Volumes = []string{"data:/data"}
		writeBoom := errors.New("write")
		fixture.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
			if strings.HasSuffix(path, ".conf") {
				return writeBoom
			}
			return os.WriteFile(path, data, mode)
		}
		if failUnmount {
			fixture.mounts.unmountErr = errors.New("unmount")
		}
		_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, writeBoom) || (failUnmount && !strings.Contains(err.Error(), "unmounting volumes")) ||
			fixture.mounts.unmountCalls != 1 || fixture.mounts.unmountRoot != fixture.datasets.mountpoint ||
			len(fixture.mounts.unmounted) != 1 || fixture.mounts.unmounted[0].Destination != "/data" {
			t.Fatalf("write failure failUnmount=%v err=%v unmounts=%+v", failUnmount, err, fixture.mounts.unmounted)
		}
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
	fixture.datasets.cloneErr = boom
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) || len(fixture.store.volumes.Volumes) != 1 ||
		len(fixture.store.jails.Jails) != 0 || len(fixture.datasets.destroyed) != 1 {
		t.Fatalf("clone rollback err=%v volumes=%+v", err, fixture.store.volumes.Volumes)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
	fixture.datasets.cloneErr = boom
	fixture.datasets.destroyErr = errors.New("cleanup")
	_, err = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "removing anonymous volume dataset") {
		t.Fatalf("clone rollback cleanup err=%v", err)
	}
	plan := runPlan{
		record: jail.Jail{ID: "a1b2c3d4e5", Name: "demo", Dataset: "zroot/harry/jails/a1b2c3d4e5",
			Mounts: []jail.Mount{{Source: "/src", Destination: "/data", Type: jail.MountTypeBind}}},
		image: testRunImage(),
	}
	fixture, _, _ = newMountFixture(t)
	fixture.runner.mounts = nil
	if cloned, err := fixture.runner.provision(context.Background(), &plan); !cloned ||
		!errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("nil mount manager provision cloned=%v err=%v", cloned, err)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.datasets.destroyErr = zfs.ErrNotFound
	if err := fixture.runner.cleanupCreatedVolumes(context.Background(),
		[]jail.Volume{{Dataset: "missing"}}); err != nil {
		t.Fatalf("cleanup not-found error: %v", err)
	}
}
func TestRemoveCreatedVolumesAndRollbackErrors(t *testing.T) {
	boom := errors.New("boom")
	created := []jail.Volume{
		{ID: "bbbbbbbbbb", Name: "volume-bbbbbbbbbb", Dataset: "zroot/harry/volumes/volume-bbbbbbbbbb"},
	}
	fixture, _, _ := newMountFixture(t)
	if err := fixture.runner.removeCreatedVolumes(context.Background(), nil); err != nil {
		t.Fatalf("empty rollback error: %v", err)
	}
	fixture.store.lockErr = boom
	if err := fixture.runner.removeCreatedVolumes(context.Background(), created); !errors.Is(err, boom) {
		t.Fatalf("lock error = %v", err)
	}
	fixture.store.lockErr = nil
	fixture.store.loadVolumesErr = boom
	if err := fixture.runner.removeCreatedVolumes(context.Background(), created); !errors.Is(err, boom) {
		t.Fatalf("load error = %v", err)
	}
	fixture.store.loadVolumesErr = nil
	fixture.datasets.destroyErr = boom
	if err := fixture.runner.removeCreatedVolumes(context.Background(), created); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "removing anonymous volume dataset") {
		t.Fatalf("destroy error = %v", err)
	}
	fixture.datasets.destroyErr = nil
	fixture.store.saveVolumesErr = boom
	if err := fixture.runner.removeCreatedVolumes(context.Background(), created); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "removing rolled-back volume records") {
		t.Fatalf("save error = %v", err)
	}
	for _, setup := range []func(*runFixture){
		func(f *runFixture) { f.store.saveVolumesErr = boom },
		func(f *runFixture) { f.store.appendErr = boom },
		func(f *runFixture) {
			f.store.appendErr = boom
			f.store.saveJailsAt, f.store.saveJailsErr = 2, boom
			f.datasets.destroyErr = errors.New("destroy")
		},
		func(f *runFixture) {
			f.store.savePortsAt, f.store.savePortsErr = 1, errors.New("ports")
			f.store.saveVolumesAt, f.store.saveVolumesErr = 2, boom
		},
	} {
		fixture, _, _ = newMountFixture(t)
		fixture.store.images.Images[0].Config.Volumes = []string{"/img"}
		setup(fixture)
		if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(
			err,
			boom,
		) {
			t.Fatalf("rollback error = %v", err)
		}
	}
}

type fakeVolumeManager struct {
	record      jail.Volume
	createErr   error
	removeErr   error
	createCalls int
	removeRefs  []string
}

func (f *fakeVolumeManager) CreateAnonymous(context.Context) (jail.Volume, error) {
	f.createCalls++
	if f.createErr != nil {
		return jail.Volume{}, f.createErr
	}
	return f.record, nil
}

func (f *fakeVolumeManager) Remove(_ context.Context, ref string) (jail.Volume, error) {
	f.removeRefs = append(f.removeRefs, ref)
	if f.removeErr != nil {
		return jail.Volume{}, f.removeErr
	}
	return f.record, nil
}

func TestHelperVolumeManagerAnonymousCreateAndCleanup(t *testing.T) {
	ctx := context.Background()
	anonymous := jail.Volume{
		ID: "ccccccccc3", Name: "volume-ccccccccc3", Driver: "local", Anonymous: true,
		Dataset: "zroot/harry/volumes/volume-ccccccccc3", Mountpoint: "/zroot/harry/volumes/volume-ccccccccc3",
	}
	fixture, _, _ := newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/image"}
	volumes := &fakeVolumeManager{record: anonymous}
	fixture.runner.WithVolumes(volumes)
	record, err := fixture.runner.Run(ctx, "freebsd:14.5-RELEASE", fixture.options)
	if err != nil || volumes.createCalls != 1 || len(record.Mounts) != 1 ||
		len(fixture.store.volumes.Volumes) != 2 ||
		fixture.store.volumes.Volumes[1].ID != anonymous.ID {
		t.Fatalf("Run record=%+v err=%v createCalls=%d volumes=%+v",
			record, err, volumes.createCalls, fixture.store.volumes.Volumes)
	}

	boom := errors.New("boom")
	fixture, _, _ = newMountFixture(t)
	fixture.store.images.Images[0].Config.Volumes = []string{"/image"}
	volumes = &fakeVolumeManager{record: anonymous, createErr: boom}
	fixture.runner.WithVolumes(volumes)
	if _, err := fixture.runner.Run(ctx, "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("create error = %v", err)
	}

	for _, removeErr := range []error{nil, volume.ErrNotFound, boom} {
		fixture, _, _ = newMountFixture(t)
		fixture.store.images.Images[0].Config.Volumes = []string{"/image"}
		volumes = &fakeVolumeManager{record: anonymous, removeErr: removeErr}
		fixture.runner.WithVolumes(volumes)
		fixture.mounts.validateErr = errors.New("validate")
		_, err := fixture.runner.Run(ctx, "freebsd:14.5-RELEASE", fixture.options)
		if removeErr == nil || errors.Is(removeErr, volume.ErrNotFound) {
			if err == nil || len(volumes.removeRefs) != 1 || volumes.removeRefs[0] != anonymous.ID {
				t.Fatalf("validate cleanup err=%v removes=%v", err, volumes.removeRefs)
			}
		} else if !errors.Is(err, boom) {
			t.Fatalf("cleanup remove error = %v", err)
		}
	}

	created := []jail.Volume{anonymous}
	fixture, _, _ = newMountFixture(t)
	remover := &fakeVolumeManager{record: anonymous}
	fixture.runner.WithVolumes(remover)
	if err := fixture.runner.cleanupCreatedVolumes(ctx, created); err != nil ||
		len(remover.removeRefs) != 1 {
		t.Fatalf("cleanupCreatedVolumes = %v removes=%v", err, remover.removeRefs)
	}
	remover.removeErr = volume.ErrNotFound
	if err := fixture.runner.cleanupCreatedVolumes(ctx, created); err != nil {
		t.Fatalf("cleanupCreatedVolumes not found = %v", err)
	}
	remover.removeErr = boom
	if err := fixture.runner.cleanupCreatedVolumes(ctx, created); !errors.Is(err, boom) {
		t.Fatalf("cleanupCreatedVolumes error = %v", err)
	}

	fixture, _, _ = newMountFixture(t)
	fixture.store.volumes.Volumes = append(fixture.store.volumes.Volumes, anonymous)
	remover = &fakeVolumeManager{record: anonymous}
	fixture.runner.WithVolumes(remover)
	if err := fixture.runner.removeCreatedVolumes(ctx, created); err != nil ||
		len(remover.removeRefs) != 1 || len(fixture.store.volumes.Volumes) != 1 {
		t.Fatalf("removeCreatedVolumes = %v removes=%v volumes=%+v",
			err, remover.removeRefs, fixture.store.volumes.Volumes)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.volumes.Volumes = append(fixture.store.volumes.Volumes, anonymous)
	remover = &fakeVolumeManager{record: anonymous, removeErr: volume.ErrNotFound}
	fixture.runner.WithVolumes(remover)
	if err := fixture.runner.removeCreatedVolumes(ctx, created); err != nil ||
		len(fixture.store.volumes.Volumes) != 1 {
		t.Fatalf("removeCreatedVolumes not found = %v", err)
	}
	fixture, _, _ = newMountFixture(t)
	fixture.store.volumes.Volumes = append(fixture.store.volumes.Volumes, anonymous)
	remover = &fakeVolumeManager{record: anonymous, removeErr: boom}
	fixture.runner.WithVolumes(remover)
	if err := fixture.runner.removeCreatedVolumes(ctx, created); !errors.Is(err, boom) ||
		len(fixture.store.volumes.Volumes) != 2 {
		t.Fatalf("removeCreatedVolumes error = %v volumes=%+v", err, fixture.store.volumes.Volumes)
	}
}
