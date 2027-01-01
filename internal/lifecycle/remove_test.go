package lifecycle

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func removeJail(id, name string, state jail.State) jail.Jail {
	return jail.Jail{
		ID:         id,
		Name:       name,
		State:      state,
		Dataset:    "zroot/harry/jails/" + id,
		ConfigPath: "/var/db/harry/jails/" + id + ".conf",
	}
}

func newRemoveFixture(record jail.Jail) (*RemoveService, *fakeRunStore, *fakeRunJail, *fakeRunZFS) {
	store := &fakeRunStore{jails: state.JailsFile{
		SchemaVersion: state.SchemaVersion,
		Jails:         []jail.Jail{record},
	}}
	jails := &fakeRunJail{}
	datasets := &fakeRunZFS{}
	reconciler := &stubReconciler{records: []jail.Jail{record}}
	service := NewRemove(reconciler, jails, datasets, store, &fakeNetworkRelease{})
	service.sleep = func(time.Duration) {}
	service.removeFile = func(string) error { return nil }
	return service, store, jails, datasets
}

func TestRemoveStoppedJail(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.Mounts = []jail.Mount{{Destination: "/data"}}
	service, store, jails, datasets := newRemoveFixture(record)
	datasets.mountpoint = "/zroot/harry/jails/a1b2c3d4e5"

	removed, err := service.Remove(context.Background(), "demo")
	if err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if removed.ID != record.ID {
		t.Errorf("removed = %+v", removed)
	}
	if jails.removeCalls != 1 {
		t.Errorf("remove calls = %d, want 1", jails.removeCalls)
	}
	if strings.Join(
		jails.unmounted,
		",",
	) != "/zroot/harry/jails/a1b2c3d4e5/dev,/zroot/harry/jails/a1b2c3d4e5/dev,/zroot/harry/jails/a1b2c3d4e5/data" {
		t.Errorf("unmounted = %v", jails.unmounted)
	}
	if len(datasets.destroyed) != 1 || datasets.destroyed[0] != record.Dataset {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
	if len(store.jails.Jails) != 0 {
		t.Errorf("state still has %+v", store.jails.Jails)
	}
	if len(store.events) != 1 || store.events[0].Action != "jail.rm" {
		t.Errorf("events = %+v", store.events)
	}
}

func TestRemovePartialJailRemovesHostJail(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StatePartial)
	service, _, jails, _ := newRemoveFixture(record)
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if jails.removeCalls != 1 || jails.removes[0] != "demo" {
		t.Errorf("remove calls = %d %v", jails.removeCalls, jails.removes)
	}
}

func TestRemoveRefusesRunningJail(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, datasets := newRemoveFixture(record)

	_, err := service.Remove(context.Background(), "demo")
	if !errors.Is(err, ErrJailRunning) {
		t.Fatalf("Remove error = %v, want ErrJailRunning", err)
	}
	if jails.removeCalls != 0 || len(datasets.destroyed) != 0 {
		t.Errorf("unexpected host work")
	}
}

func TestRemoveRejectsUnknownAndAmbiguous(t *testing.T) {
	service, _, _, _ := newRemoveFixture(removeJail("a1b2c3d4e5", "demo", jail.StateStopped))
	if _, err := service.Remove(context.Background(), "missing"); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("Remove error = %v, want ErrJailNotFound", err)
	}

	records := []jail.Jail{
		removeJail("same", "first", jail.StateStopped),
		removeJail("second", "same", jail.StateStopped),
	}
	service = NewRemove(
		&stubReconciler{records: records},
		&fakeRunJail{},
		&fakeRunZFS{},
		&fakeRunStore{},
		&fakeNetworkRelease{},
	)
	if _, err := service.Remove(context.Background(), "same"); !errors.Is(err, ErrJailAmbiguous) {
		t.Fatalf("Remove error = %v, want ErrJailAmbiguous", err)
	}
}

func TestRemoveMissingDatasetIsSuccess(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, datasets := newRemoveFixture(record)
	datasets.destroyFunc = func(context.Context, string, bool) error { return zfs.ErrNotFound }

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(store.jails.Jails) != 0 {
		t.Error("record was not purged")
	}
}

func TestRemoveEmptyDatasetSkipsDatasetWork(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StatePartial)
	record.Dataset = ""
	service, _, _, datasets := newRemoveFixture(record)

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
}

func TestRemoveRetriesBusyDataset(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, datasets := newRemoveFixture(record)
	service.attempts = 3
	calls := 0
	datasets.destroyFunc = func(context.Context, string, bool) error {
		calls++
		if calls < 3 {
			return zfs.ErrBusy
		}
		return nil
	}

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if calls != 3 {
		t.Errorf("destroy calls = %d, want 3", calls)
	}
}

func TestRemoveUsesBoundedExponentialBackoff(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, datasets := newRemoveFixture(record)
	service.attempts = 5
	service.delay = 100 * time.Millisecond
	service.maxDelay = 250 * time.Millisecond

	var delays []time.Duration
	service.sleep = func(delay time.Duration) {
		delays = append(delays, delay)
	}
	calls := 0
	datasets.destroyFunc = func(context.Context, string, bool) error {
		calls++
		if calls < 5 {
			return zfs.ErrBusy
		}
		return nil
	}

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	want := []time.Duration{
		100 * time.Millisecond,
		200 * time.Millisecond,
		250 * time.Millisecond,
		250 * time.Millisecond,
	}
	if !reflect.DeepEqual(delays, want) {
		t.Errorf("backoff delays = %v, want %v", delays, want)
	}
}

func TestRemoveReportsExhaustedBusyDataset(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, datasets := newRemoveFixture(record)
	service.attempts = 2
	datasets.destroyFunc = func(context.Context, string, bool) error { return zfs.ErrBusy }

	_, err := service.Remove(context.Background(), "demo")
	if !errors.Is(err, zfs.ErrBusy) {
		t.Fatalf("Remove error = %v, want ErrBusy", err)
	}
	if len(store.jails.Jails) != 1 {
		t.Error("record was purged after a failed destroy")
	}
}

func TestRemoveReportsDatasetError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, datasets := newRemoveFixture(record)
	boom := errors.New("destroy")
	datasets.destroyFunc = func(context.Context, string, bool) error { return boom }

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveReportsMountpointError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, datasets := newRemoveFixture(record)
	boom := errors.New("property")
	datasets.getErrAt = "mountpoint"
	datasets.getErr = boom

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveReportsJailListError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, jails, _ := newRemoveFixture(record)
	jails.listErr = errors.New("jls")

	if _, err := service.Remove(context.Background(), "demo"); err == nil {
		t.Fatal("Remove returned no error")
	}
}

func TestRemoveReportsJailRemoveError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, jails, _ := newRemoveFixture(record)
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	boom := errors.New("remove")
	jails.removeErr = boom

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveClearsStoppedHostStateAndReportsErrors(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, jails, _ := newRemoveFixture(record)
	if _, err := service.Remove(context.Background(), "demo"); err != nil || jails.removeCalls != 1 {
		t.Fatalf("stopped remove = %v calls=%d", err, jails.removeCalls)
	}
	service, _, jails, _ = newRemoveFixture(record)
	boom := errors.New("remove")
	jails.removeErr = boom
	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("stopped remove error = %v", err)
	}
}

func TestRemoveIgnoresUnmountErrors(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, jails, datasets := newRemoveFixture(record)
	datasets.mountpoint = "/zroot/harry/jails/a1b2c3d4e5"
	jails.unmountErr = errors.New("not mounted")

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(jails.unmounted) == 0 {
		t.Error("no unmount was attempted")
	}
}

func TestRemoveReportsConfigFileError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, _ := newRemoveFixture(record)
	boom := errors.New("config")
	service.removeFile = func(string) error { return boom }

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveIgnoresMissingConfigFile(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.LogPath = "/var/log/harry/logs/a1b2c3d4e5.log"
	service, _, _, _ := newRemoveFixture(record)
	service.removeFile = func(path string) error {
		if strings.HasSuffix(path, ".log") {
			return os.ErrNotExist
		}
		return nil
	}

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
}

func TestRemoveReportsLogFileError(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.LogPath = "/var/log/harry/logs/a1b2c3d4e5.log"
	service, _, _, _ := newRemoveFixture(record)
	boom := errors.New("log")
	service.removeFile = func(path string) error {
		if strings.HasSuffix(path, ".log") {
			return boom
		}
		return nil
	}

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveReportsLockFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.lockErr = errors.New("lock")

	if _, err := service.Remove(context.Background(), "demo"); err == nil {
		t.Fatal("Remove returned no error")
	}
}

func TestRemoveReportsLoadFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.loadJailsAt = map[int]error{1: errors.New("load")}

	if _, err := service.Remove(context.Background(), "demo"); err == nil {
		t.Fatal("Remove returned no error")
	}
}

func TestRemoveReportsSaveFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.saveJailsErr = errors.New("save")

	if _, err := service.Remove(context.Background(), "demo"); err == nil {
		t.Fatal("Remove returned no error")
	}
}

func TestRemoveReportsEventFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.appendErr = errors.New("event")

	if _, err := service.Remove(context.Background(), "demo"); err == nil {
		t.Fatal("Remove returned no error")
	}
}

func TestRemoveReportsMissingStateRecord(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.jails.Jails = nil

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("Remove error = %v, want ErrJailNotFound", err)
	}
}

func TestRemoveAllAttemptsEveryReference(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, datasets := newRemoveFixture(record)

	err := service.RemoveAll(context.Background(), []string{"demo", "missing"})
	if err == nil {
		t.Fatal("RemoveAll returned no error")
	}
	if len(datasets.destroyed) != 1 {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
}

func TestRemoveAllSucceeds(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, _ := newRemoveFixture(record)

	if err := service.RemoveAll(context.Background(), []string{"demo"}); err != nil {
		t.Fatalf("RemoveAll error: %v", err)
	}
}

func TestUsableMountpoint(t *testing.T) {
	cases := map[string]bool{
		"":                        false,
		"none":                    false,
		"legacy":                  false,
		"relative/path":           false,
		"/zroot/harry/jails/demo": true,
	}
	for mountpoint, want := range cases {
		if got := usableMountpoint(mountpoint); got != want {
			t.Errorf("usableMountpoint(%q) = %v, want %v", mountpoint, got, want)
		}
	}
}

func TestRemoveReportsReconcileFailure(t *testing.T) {
	boom := errors.New("reconcile")
	service := NewRemove(
		&stubReconciler{err: boom},
		&fakeRunJail{},
		&fakeRunZFS{},
		&fakeRunStore{},
		&fakeNetworkRelease{},
	)

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
}

func TestRemoveSkipsOtherStateRecords(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	store.jails.Jails = []jail.Jail{
		removeJail("ffffffffff", "other", jail.StateStopped),
		record,
	}

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(store.jails.Jails) != 1 || store.jails.Jails[0].ID != "ffffffffff" {
		t.Errorf("remaining records = %+v", store.jails.Jails)
	}
}

func TestRemoveWithNoRetryAttempts(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, datasets := newRemoveFixture(record)
	service.attempts = 0

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v", datasets.destroyed)
	}
	if len(store.jails.Jails) != 0 {
		t.Error("record was not purged")
	}
}

func TestRemoveReleasesNetwork(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, _ := newRemoveFixture(record)
	release := &fakeNetworkRelease{}
	service.release = release

	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if release.calls != 1 || release.targets[0].ID != record.ID {
		t.Errorf("release calls=%d targets=%+v", release.calls, release.targets)
	}
}

func TestRemoveReportsReleaseFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	boom := errors.New("release")
	service.release = &fakeNetworkRelease{err: boom}

	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("Remove error = %v, want boom", err)
	}
	if len(store.jails.Jails) != 1 {
		t.Error("record was purged after a failed release")
	}
}

func TestRemoveVolumeCleanupOptionsAndFailure(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, _, _, _ := newRemoveFixture(record)
	calls := 0
	var cleaned jail.Jail
	service.WithVolumeCleanup(func(_ context.Context, target jail.Jail) error {
		calls++
		cleaned = target
		return nil
	})
	removed, err := service.removeWithOptions(context.Background(), "demo", "jail.rm", RemoveOptions{Volumes: true})
	if err != nil || calls != 1 || cleaned.ID != record.ID || removed.ID != record.ID {
		t.Fatalf("cleanup removed=%+v calls=%d cleaned=%+v err=%v", removed, calls, cleaned, err)
	}
	service, _, _, _ = newRemoveFixture(record)
	service.WithVolumeCleanup(func(context.Context, jail.Jail) error { return errors.New("unexpected cleanup") })
	if err := service.RemoveAllWithOptions(context.Background(), []string{"demo"}, RemoveOptions{}); err != nil {
		t.Fatalf("RemoveAllWithOptions error: %v", err)
	}
	boom := errors.New("cleanup")
	service, _, _, _ = newRemoveFixture(record)
	service.WithVolumeCleanup(func(context.Context, jail.Jail) error { return boom })
	if removed, err := service.removeWithOptions(context.Background(), "demo",
		"jail.rm", RemoveOptions{Volumes: true}); !errors.Is(
		err,
		boom,
	) ||
		removed.ID != record.ID {
		t.Fatalf("cleanup removed=%+v error=%v, want boom", removed, err)
	}
}

func TestVNETRestartDetachesNetworks(t *testing.T) {
	ctx := context.Background()
	fixture, _ := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = []NetworkSpec{{Name: "app"}}
	fixture.runner.WithDefaults(fixture.options)
	if _, err := fixture.runner.Create(ctx, "freebsd:14.5-RELEASE", fixture.options); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	fixture.jails.stopErr = errors.New("detach")
	if _, err := fixture.runner.Restart(ctx, []string{"demo"}, RestartOptions{}); err == nil ||
		!strings.Contains(err.Error(), "detaching networks") {
		t.Fatalf("VNET restart detach error = %v", err)
	}
}

func TestStopVNETDetachesRuntimeNetworks(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.NetworkMode = jail.NetworkModeVNET
	service, _, jails, _ := newStopFixture(record)
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil || jails.stopCalls != 1 {
		t.Fatalf("VNET stop = %v stops=%d", err, jails.stopCalls)
	}
	service, _, jails, _ = newStopFixture(record)
	jails.stopErr = errors.New("detach")
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil ||
		!strings.Contains(err.Error(), "detaching networks") {
		t.Fatalf("VNET stop detach error = %v", err)
	}
}

func TestRunRollbackRetriesBusyCloneDestroy(t *testing.T) {
	cause := errors.New("start")
	for _, fail := range []bool{false, true} {
		fixture := newRunFixture(t)
		fixture.runner.sleep = func(time.Duration) {}
		fixture.jails.startErr = cause
		attempts := 0
		fixture.datasets.destroyFunc = func(context.Context, string, bool) error {
			attempts++
			if fail || attempts == 1 {
				return zfs.ErrBusy
			}
			return nil
		}
		_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, cause) || errors.Is(err, zfs.ErrBusy) != fail {
			t.Fatalf("fail=%v Run error = %v", fail, err)
		}
		want := 2
		if fail {
			want = 5
		}
		if attempts != want {
			t.Fatalf("fail=%v destroy attempts = %d, want %d", fail, attempts, want)
		}
	}
}
