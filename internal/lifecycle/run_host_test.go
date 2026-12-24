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
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestRunRejectsInvalidLogDirectory(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.LogDir = "relative/log"
	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
	if fixture.jails.starts != 0 {
		t.Error("invalid log directory started a jail")
	}
}

func TestRunStartsAJail(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.LogDir = filepath.Join(t.TempDir(), "logs")

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if record.ID != "a1b2c3d4e5" || record.Name != "hp-a1b2c3d4e5" || record.Hostname != "hp-a1b2c3d4e5" {
		t.Errorf("id/name/hostname = %q/%q/%q", record.ID, record.Name, record.Hostname)
	}
	if record.State != jail.StateRunning || record.JID != 7 || record.StartedAt == nil {
		t.Errorf("state/jid/started = %v/%d/%v", record.State, record.JID, record.StartedAt)
	}
	if record.Address != "10.0.0.2" {
		t.Errorf("address = %q, want 10.0.0.2", record.Address)
	}
	if record.Dataset != "zroot/azkaban/jails/a1b2c3d4e5" {
		t.Errorf("dataset = %q", record.Dataset)
	}
	if record.ConfigPath != filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf") {
		t.Errorf("config path = %q", record.ConfigPath)
	}
	if record.LogPath != filepath.Join(fixture.options.LogDir, "logs", "a1b2c3d4e5.log") {
		t.Errorf("log path = %q", record.LogPath)
	}
	if record.Image.Identity != testRunImage().Identity || record.Image.Repository != "freebsd" {
		t.Errorf("image ref = %+v", record.Image)
	}
	if record.RuntimeMode != jail.RuntimeEntryPoint || record.NetworkMode != jail.NetworkLoopbackAlias {
		t.Errorf("modes = %q/%q", record.RuntimeMode, record.NetworkMode)
	}
	if strings.Join(record.Command, " ") != "/bin/sh -c sleep 60" {
		t.Errorf("command = %v", record.Command)
	}
	if !record.CreatedAt.Equal(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("CreatedAt = %v", record.CreatedAt)
	}

	wantClone := "zroot/azkaban/potions/image@base -> zroot/azkaban/jails/a1b2c3d4e5"
	if len(fixture.datasets.clones) != 1 || fixture.datasets.clones[0] != wantClone {
		t.Errorf("clones = %v, want %q", fixture.datasets.clones, wantClone)
	}
	if len(fixture.addresses.adds) != 1 || fixture.addresses.adds[0] != "lo1 10.0.0.2/24" {
		t.Errorf("address adds = %v, want lo1 10.0.0.2/24", fixture.addresses.adds)
	}
	if len(fixture.addresses.removes) != 0 {
		t.Errorf("address removes = %v, want none", fixture.addresses.removes)
	}
	if fixture.jails.starts != 1 {
		t.Fatalf("starts = %d, want 1", fixture.jails.starts)
	}
	if fixture.jails.params.Path != fixture.datasets.mountpoint {
		t.Errorf("jail path = %q, want %q", fixture.jails.params.Path, fixture.datasets.mountpoint)
	}
	if fixture.jails.params.IP4Addr != "10.0.0.2" || fixture.jails.params.DevfsRuleset != "10" {
		t.Errorf("params = %+v", fixture.jails.params)
	}
	if fixture.jails.params.ConfigPath != record.ConfigPath || fixture.jails.params.LogPath != record.LogPath {
		t.Errorf("params config/log paths = %q/%q", fixture.jails.params.ConfigPath, fixture.jails.params.LogPath)
	}
	if _, err := os.Stat(record.ConfigPath); err != nil {
		t.Errorf("config file was not written: %v", err)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-start"))
	if err != nil {
		t.Fatalf("start script was not written: %v", err)
	}
	if !strings.Contains(string(script), "daemon /bin/sh -c") || !strings.Contains(string(script), "sleep 60") {
		t.Errorf("start script = %q", script)
	}
	if !strings.Contains(string(script), `echo "$status" > /.harry-potter-exit`) {
		t.Errorf("start script does not record the exit status: %q", script)
	}

	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf("saved jails = %+v", fixture.store.savedJails.Jails)
	}
	if len(fixture.store.savedPorts.Addresses) != 1 || fixture.store.savedPorts.Addresses[0].Address != "10.0.0.2" {
		t.Errorf("saved addresses = %+v", fixture.store.savedPorts.Addresses)
	}
	if len(fixture.datasets.destroyed) != 0 || len(fixture.jails.removes) != 0 {
		t.Error("a successful run rolled back resources")
	}
}

func attachJailList(f *runFixture) {
	calls := 0
	f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []jail.Runtime{{JID: 7, Name: "hp-a1b2c3d4e5"}}, nil
	}
}

func TestRunAttached(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.execResult = runner.Result{ExitCode: 7}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.State != jail.StateExited || record.ExitCode == nil || *record.ExitCode != 7 {
		t.Errorf("record = %+v, want exited with code 7", record)
	}
	if !fixture.jails.execAttached {
		t.Error("attached run did not attach jexec")
	}
	if strings.Join(fixture.jails.execCommand, " ") != "/bin/sh -c sleep 60" {
		t.Errorf("exec command = %v", fixture.jails.execCommand)
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if fixture.release.calls != 1 || len(fixture.release.targets) != 1 || fixture.release.targets[0].ID != record.ID {
		t.Errorf("release = %+v", fixture.release)
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateExited {
		t.Errorf("saved jails = %+v", fixture.store.savedJails.Jails)
	}
	if fixture.store.savedJails.Jails[0].ExitCode == nil || *fixture.store.savedJails.Jails[0].ExitCode != 7 {
		t.Errorf("saved exit code = %v", fixture.store.savedJails.Jails[0].ExitCode)
	}
	if len(fixture.store.events) != 3 || fixture.store.events[0].Action != "jail.create" ||
		fixture.store.events[1].Action != "jail.start" || fixture.store.events[2].Action != "jail.exit" {
		t.Errorf("events = %+v", fixture.store.events)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-start"))
	if err != nil {
		t.Fatalf("start script was not written: %v", err)
	}
	if !strings.Contains(string(script), "sleep 3600") {
		t.Errorf("attached start script = %q, want the placeholder", script)
	}
	status, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-exit"))
	if err != nil {
		t.Fatalf("exit status was not written: %v", err)
	}
	if strings.TrimSpace(string(status)) != "7" {
		t.Errorf("exit status = %q, want 7", status)
	}
}

func TestRunAttachedRollsBackWhenExecFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	fixture.jails.execErr = errors.New("jexec failed")

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if len(fixture.datasets.destroyed) != 1 || len(fixture.addresses.removes) != 1 {
		t.Errorf("destroyed=%v address removes=%v", fixture.datasets.destroyed, fixture.addresses.removes)
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
	if len(fixture.store.savedJails.Jails) != 0 || len(fixture.store.savedPorts.Ports) != 0 {
		t.Errorf("state remains after rollback: %+v %+v", fixture.store.savedJails, fixture.store.savedPorts)
	}
}

func TestRunAttachedReportsRemoveFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.removeErr = errors.New("remove failed")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
}

func TestRunAttachedReportsReleaseFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	fixture.jails.execResult = runner.Result{ExitCode: 9}
	fixture.release.err = errors.New("release failed")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.release.calls != 1 {
		t.Errorf("release calls = %d, want 1", fixture.release.calls)
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateExited {
		t.Errorf("saved jails = %+v, want an exited record", fixture.store.savedJails.Jails)
	}
	if fixture.store.savedJails.Jails[0].ExitCode == nil || *fixture.store.savedJails.Jails[0].ExitCode != 9 {
		t.Errorf("saved exit code = %v, want 9", fixture.store.savedJails.Jails[0].ExitCode)
	}
}

func TestRunAttachedReportsExitStatusWriteFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("write failed")
	fixture.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if strings.HasSuffix(path, ".harry-potter-exit") {
			return boom
		}
		return os.WriteFile(path, data, mode)
	}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestWriteExitStatusRequiresAMountpoint(t *testing.T) {
	fixture := newRunFixture(t)
	if err := fixture.runner.writeExitStatus(runPlan{}, 0); err == nil {
		t.Fatal("writeExitStatus returned no error without a mountpoint")
	}
}

func TestRunAttachedReplacementJailIsLeftAlone(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	calls := 0
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []jail.Runtime{{JID: 8, Name: "hp-a1b2c3d4e5"}}, nil
	}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if fixture.jails.removeCalls != 0 {
		t.Errorf("removed a replacement jail: %v", fixture.jails.removes)
	}
	if record.State != jail.StateExited {
		t.Errorf("record = %+v, want exited", record)
	}
}

func TestRunAttachedReportsListFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	boom := errors.New("list failed")
	calls := 0
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return nil, boom
	}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
	if fixture.release.calls != 0 {
		t.Errorf("release calls = %d, want 0", fixture.release.calls)
	}
}

func TestRunAttachedReportsRecordCheckLockFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("lock failed")
	fixture.store.lockErrAt = 3
	fixture.store.lockErr = boom

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestRunAttachedReportsRecordCheckLoadFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	attachJailList(fixture)
	boom := errors.New("load failed")
	fixture.store.loadJailsAt = map[int]error{3: boom}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestAttachedRecordMatchesRejectsAChangedJail(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{{ID: target.ID, Name: target.Name, JID: 8, State: jail.StateRunning}}

	matches, err := fixture.runner.attachedRecordMatches(context.Background(), target)
	if err != nil {
		t.Fatalf("attachedRecordMatches error: %v", err)
	}
	if matches {
		t.Error("attachedRecordMatches accepted a changed JID")
	}
}

func TestRunAttachedSkipsAChangedRecord(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 7, Name: "hp-a1b2c3d4e5"}}, nil
	}
	target := jail.Jail{ID: "a1b2c3d4e5", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{{ID: target.ID, Name: target.Name, JID: 8, State: jail.StateRunning}}

	removed, err := fixture.runner.removeAttachedJail(context.Background(), target)
	if err != nil {
		t.Fatalf("removeAttachedJail error: %v", err)
	}
	if removed {
		t.Error("removeAttachedJail removed a changed record")
	}
}

func TestAttachedRecordMatchesReportsAMissingRecord(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "missing", Name: "hp-a1b2c3d4e5", JID: 7, State: jail.StateRunning}

	matches, err := fixture.runner.attachedRecordMatches(context.Background(), target)
	if err != nil {
		t.Fatalf("attachedRecordMatches error: %v", err)
	}
	if matches {
		t.Error("attachedRecordMatches accepted a missing record")
	}
}

func TestRunAttachedReportsMarkExitedFailure(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.options.Attach = true
	boom := errors.New("save failed")
	fixture.store.saveJailsAt = 3
	fixture.store.saveJailsErr = boom

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
}

func TestMarkExitedReportsLockFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("lock failed")
	fixture.store.lockErrAt = 1
	fixture.store.lockErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsLoadFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	boom := errors.New("load failed")
	fixture.store.loadJailsAt = map[int]error{1: boom}

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsSaveFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("save failed")
	fixture.store.saveJailsAt = 1
	fixture.store.saveJailsErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsEventFailure(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{ID: "a1b2c3d4e5"}
	fixture.store.jails.Jails = []jail.Jail{target}
	boom := errors.New("event failed")
	fixture.store.appendErr = boom

	if _, err := fixture.runner.markExited(context.Background(), target, 0); !errors.Is(err, boom) {
		t.Fatalf("markExited error = %v, want boom", err)
	}
}

func TestMarkExitedReportsAMissingRecord(t *testing.T) {
	fixture := newRunFixture(t)
	if _, err := fixture.runner.markExited(context.Background(), jail.Jail{ID: "missing"}, 0); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("markExited error = %v, want ErrJailNotFound", err)
	}
}

func TestMarkExitedSkipsOtherRecords(t *testing.T) {
	fixture := newRunFixture(t)
	other := jail.Jail{ID: "ffffffffff", State: jail.StateRunning}
	target := jail.Jail{ID: "a1b2c3d4e5", State: jail.StateRunning}
	fixture.store.jails.Jails = []jail.Jail{other, target}

	record, err := fixture.runner.markExited(context.Background(), target, 3)
	if err != nil {
		t.Fatalf("markExited error: %v", err)
	}
	if record.State != jail.StateExited || record.ExitCode == nil || *record.ExitCode != 3 {
		t.Errorf("record = %+v", record)
	}
	if fixture.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf("other record changed: %+v", fixture.store.savedJails.Jails[0])
	}
}

func TestRunRollsBackCloneAndStateOnFailure(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name        string
		mutate      func(*runFixture)
		want        error
		wantDestroy int
		wantRemove  int
	}{
		{
			name:       "alias add",
			mutate:     func(f *runFixture) { f.addresses.addErr = boom },
			want:       boom,
			wantRemove: 0,
		},
		{
			name:        "clone",
			mutate:      func(f *runFixture) { f.datasets.cloneErr = boom },
			want:        boom,
			wantDestroy: 0,
			wantRemove:  1,
		},
		{
			name:        "mount check",
			mutate:      func(f *runFixture) { f.datasets.getErrAt = "mounted"; f.datasets.getErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mountpoint",
			mutate:      func(f *runFixture) { f.datasets.getErrAt = "mountpoint"; f.datasets.getErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "relative mountpoint",
			mutate:      func(f *runFixture) { f.datasets.mountpoint = "relative" },
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "not mounted",
			mutate:      func(f *runFixture) { f.datasets.mounted = "no" },
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "start",
			mutate:      func(f *runFixture) { f.jails.startErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark running",
			mutate:      func(f *runFixture) { f.store.saveJailsAt = 2; f.store.saveJailsErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark lock",
			mutate:      func(f *runFixture) { f.store.lockErrAt = 2; f.store.lockErr = boom },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name:        "mark load",
			mutate:      func(f *runFixture) { f.store.loadJailsAt = map[int]error{2: boom} },
			want:        boom,
			wantDestroy: 1,
			wantRemove:  1,
		},
		{
			name: "mark disappeared",
			mutate: func(f *runFixture) {
				f.store.jailsOnLoad = map[int]state.JailsFile{2: {SchemaVersion: state.SchemaVersion}}
			},
			wantDestroy: 1,
			wantRemove:  1,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if err == nil {
				t.Fatal("Run returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Fatalf("Run error = %v, want %v", err, testCase.want)
			}
			if len(fixture.datasets.destroyed) != testCase.wantDestroy {
				t.Errorf("destroyed = %v, want %d", fixture.datasets.destroyed, testCase.wantDestroy)
			}
			if len(fixture.addresses.removes) != testCase.wantRemove {
				t.Errorf("address removes = %v, want %d", fixture.addresses.removes, testCase.wantRemove)
			}
			if len(fixture.store.savedJails.Jails) != 0 {
				t.Errorf("saved jails = %+v, want none", fixture.store.savedJails.Jails)
			}
			if len(fixture.store.savedPorts.Addresses) != 0 {
				t.Errorf("saved addresses = %+v, want none", fixture.store.savedPorts.Addresses)
			}
			config := filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf")
			if _, statErr := os.Stat(config); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("config file still exists: %v", statErr)
			}
		})
	}
}

func TestRunRemovesTheJailWhenMarkingRunningFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.saveJailsAt = 2
	fixture.store.saveJailsErr = errors.New("boom")

	_, _ = fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if len(fixture.jails.removes) != 1 || fixture.jails.removes[0] != "hp-a1b2c3d4e5" {
		t.Errorf("removes = %v, want the started jail", fixture.jails.removes)
	}
}

func TestRunRollbackKeepsOtherRecords(t *testing.T) {
	fixture := newRunFixture(t)
	other := jail.Jail{
		ID:          "bbbbbbbbbb",
		Name:        "other",
		State:       jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint,
		NetworkMode: jail.NetworkLoopbackAlias,
	}
	fixture.store.jails.Jails = []jail.Jail{other}
	fixture.store.ports.Addresses = []state.AddressAllocation{{Address: "10.0.0.5", JailID: other.ID}}
	fixture.store.ports.Ports = []state.PortAllocation{{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: other.ID,
	}}
	fixture.datasets.cloneErr = errors.New("boom")

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].ID != other.ID {
		t.Errorf("saved jails = %+v, want only the other jail", fixture.store.savedJails.Jails)
	}
	if len(fixture.store.savedPorts.Addresses) != 1 || fixture.store.savedPorts.Addresses[0].Address != "10.0.0.5" {
		t.Errorf("saved addresses = %+v", fixture.store.savedPorts.Addresses)
	}
	if len(fixture.store.savedPorts.Ports) != 1 || fixture.store.savedPorts.Ports[0].HostPort != 8080 {
		t.Errorf("saved ports = %+v", fixture.store.savedPorts.Ports)
	}
}

func TestRunJoinsRollbackFailures(t *testing.T) {
	cause := errors.New("cause")
	rollbackErr := errors.New("rollback")
	cases := []struct {
		name   string
		mutate func(*runFixture)
	}{
		{
			name: "jail remove",
			mutate: func(f *runFixture) {
				f.store.saveJailsAt = 2
				f.store.saveJailsErr = cause
				f.jails.removeErr = rollbackErr
			},
		},
		{
			name: "destroy",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.datasets.destroyErr = rollbackErr
			},
		},
		{
			name: "config remove",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.runner.remove = func(string) error { return rollbackErr }
			},
		},
		{
			name: "alias remove",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.addresses.removeErr = rollbackErr
			},
		},
		{
			name: "rollback lock",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.lockErrAt = 2
				f.store.lockErr = rollbackErr
			},
		},
		{
			name: "rollback jails",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.loadJailsAt = map[int]error{2: rollbackErr}
			},
		},
		{
			name: "rollback ports",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.loadPortsAt = map[int]error{2: rollbackErr}
			},
		},
		{
			name: "rollback save jails",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.saveJailsAt = 2
				f.store.saveJailsErr = rollbackErr
			},
		},
		{
			name: "rollback save ports",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				f.store.savePortsAt = 2
				f.store.savePortsErr = rollbackErr
			},
		},
		{
			name: "redirect remove",
			mutate: func(f *runFixture) {
				f.options.Publish = []string{"8080:80"}
				f.redirects.applyErr = cause
				f.redirects.removeErr = rollbackErr
			},
		},
		{
			name: "start script",
			mutate: func(f *runFixture) {
				f.runner.writeFile = func(string, []byte, os.FileMode) error { return cause }
				f.datasets.destroyErr = rollbackErr
			},
		},
		{
			name: "rollback list",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				calls := 0
				f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
					calls++
					if calls == 1 {
						return nil, nil
					}
					return nil, rollbackErr
				}
			},
		},
		{
			name: "rollback jail still present",
			mutate: func(f *runFixture) {
				f.jails.startErr = cause
				calls := 0
				f.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
					calls++
					if calls == 1 {
						return nil, nil
					}
					return []jail.Runtime{{Name: "hp-a1b2c3d4e5"}}, nil
				}
				f.jails.removeErr = rollbackErr
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, cause) {
				t.Fatalf("Run error = %v, want the cause", err)
			}
			if !errors.Is(err, rollbackErr) {
				t.Fatalf("Run error = %v, want the rollback failure", err)
			}
		})
	}
}
