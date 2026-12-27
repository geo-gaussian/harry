package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestCreateStopsAndPersistsCloneAndConfig(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Publish = []string{"8080:80"}
	record, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if record.State != jail.StateStopped || record.JID != 0 || record.Name != "demo" {
		t.Errorf("record = %+v", record)
	}
	if record.LogPath != filepath.Join(fixture.options.LogDir, "logs", record.ID+".log") {
		t.Errorf("LogPath = %q", record.LogPath)
	}
	if len(fixture.addresses.adds) != 0 || fixture.jails.starts != 0 {
		t.Errorf("create started host work: adds=%v starts=%d", fixture.addresses.adds, fixture.jails.starts)
	}
	wantClone := "zroot/harry/images/image@base -> zroot/harry/jails/a1b2c3d4e5"
	if len(fixture.datasets.clones) != 1 || fixture.datasets.clones[0] != wantClone {
		t.Errorf("clones = %v, want %q", fixture.datasets.clones, wantClone)
	}
	if _, err := os.Stat(record.ConfigPath); err != nil {
		t.Errorf("config not written: %v", err)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-start"))
	if err != nil || !strings.Contains(string(script), "sleep 60") {
		t.Errorf("start script = %q, %v", script, err)
	}
	if len(fixture.store.savedJails.Jails) != 1 || fixture.store.savedJails.Jails[0].State != jail.StateStopped {
		t.Errorf("saved jails = %+v", fixture.store.savedJails.Jails)
	}
	if len(fixture.store.savedPorts.Addresses) != 1 || len(fixture.store.savedPorts.Ports) != 1 {
		t.Errorf("allocations = %+v", fixture.store.savedPorts)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "jail.create" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess {
		t.Errorf("events = %+v", fixture.store.events)
	}
}

func TestCreateRejectsAttachedOptions(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	if _, err := fixture.runner.Create(context.Background(),
		"freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Create error = %v, want ErrInvalidOptions", err)
	}
	if len(fixture.datasets.clones) != 0 || fixture.store.jailsSaves != 0 {
		t.Error("attached create mutated resources")
	}
}

func TestCreateRollsBackProvisionAndRecordFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name     string
		mutate   func(*runFixture)
		want     error
		destroy  int
		removes  int
		wantAddr int
	}{
		{name: "clone", mutate: func(f *runFixture) { f.datasets.cloneErr = boom }, want: boom},
		{
			name: "mount check", mutate: func(f *runFixture) {
				f.datasets.getErrAt, f.datasets.getErr = "mounted", boom
			},
			want: boom, destroy: 1,
		},
		{
			name: "mountpoint", mutate: func(f *runFixture) {
				f.datasets.getErrAt, f.datasets.getErr = "mountpoint", boom
			},
			want: boom, destroy: 1,
		},
		{name: "relative mountpoint", mutate: func(f *runFixture) { f.datasets.mountpoint = "relative" }, destroy: 1},
		{name: "not mounted", mutate: func(f *runFixture) { f.datasets.mounted = "no" }, destroy: 1},
		{name: "start script write", mutate: func(f *runFixture) {
			f.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
				if strings.HasSuffix(path, ".harry-start") {
					return boom
				}
				return os.WriteFile(path, data, mode)
			}
		}, want: boom, destroy: 1},
		{name: "config directory", mutate: func(f *runFixture) {
			f.runner.mkdirAll = func(string, os.FileMode) error { return boom }
		}, want: boom, destroy: 1},
		{name: "config write", mutate: func(f *runFixture) {
			f.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
				if strings.HasSuffix(path, ".conf") {
					return boom
				}
				return os.WriteFile(path, data, mode)
			}
		}, want: boom, destroy: 1},
		{name: "mark created lock", mutate: func(f *runFixture) {
			f.store.lockErrAt = 2
			f.store.lockErr = boom
		}, want: boom, destroy: 1},
		{name: "mark created load", mutate: func(f *runFixture) {
			f.store.loadJailsAt = map[int]error{2: boom}
		}, want: boom, destroy: 1},
		{name: "mark created save", mutate: func(f *runFixture) {
			f.store.saveJailsAt = 2
			f.store.saveJailsErr = boom
		}, want: boom, destroy: 1},
		{name: "mark created event", mutate: func(f *runFixture) {
			f.store.appendErr = boom
		}, want: boom, destroy: 1},
		{name: "mark created disappeared", mutate: func(f *runFixture) {
			f.store.jailsOnLoad = map[int]state.JailsFile{2: {SchemaVersion: state.SchemaVersion}}
		}, want: ErrJailNotFound, destroy: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			testCase.mutate(fixture)
			_, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if err == nil {
				t.Fatal("Create returned no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) &&
				(testCase.name != "mark created disappeared" || !strings.Contains(err.Error(), "disappeared")) {
				t.Fatalf("Create error = %v, want %v", err, testCase.want)
			}
			if len(fixture.datasets.destroyed) != testCase.destroy {
				t.Errorf("destroyed = %v, want %d", fixture.datasets.destroyed, testCase.destroy)
			}
			if len(fixture.addresses.removes) != testCase.wantAddr {
				t.Errorf("address removes = %v, want %d", fixture.addresses.removes, testCase.wantAddr)
			}
			if len(fixture.store.jails.Jails) != 0 || len(fixture.store.ports.Addresses) != 0 {
				t.Errorf("state remains: %+v %+v", fixture.store.jails, fixture.store.ports)
			}
			if _, statErr := os.Stat(filepath.Join(fixture.options.DataDir, "jails",
				"a1b2c3d4e5.conf")); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("config remains: %v", statErr)
			}
		})
	}
}

func TestWriteJailFilesRejectsInvalidRender(t *testing.T) {
	fixture := newRunFixture(t)
	plan := runPlan{
		record: jail.Jail{Name: "demo", ConfigPath: filepath.Join(fixture.options.DataDir, "jails", "demo.conf")},
		launch: jail.LaunchOptions{WorkDir: "relative"},
	}
	if err := fixture.runner.writeJailFiles(context.Background(), plan); err == nil ||
		!strings.Contains(err.Error(), "rendering") {
		t.Fatalf("writeJailFiles error = %v, want render failure", err)
	}
}

func TestMarkCreatedReportsLockAndMissingRecord(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.jails.Jails = []jail.Jail{{ID: "a1b2c3d4e5", Name: "demo", State: jail.StateCreating}}
	fixture.store.lockErrAt = 1
	fixture.store.lockErr = errors.New("lock")
	if _, err := fixture.runner.markCreated(context.Background(),
		"a1b2c3d4e5"); err == nil || !strings.Contains(err.Error(), "lock") {
		t.Fatalf("markCreated lock error = %v", err)
	}
	fixture.store.lockErrAt = 0
	fixture.store.lockErr = nil
	if _, err := fixture.runner.markCreated(context.Background(), "ffffffffff"); err == nil ||
		!strings.Contains(err.Error(), "disappeared") {
		t.Fatalf("markCreated missing error = %v", err)
	}
}

func TestCreateReportsPrepareFailure(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.images.Images = nil
	if _, err := fixture.runner.Create(context.Background(),
		"freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, ErrImageNotRegistered) {
		t.Fatalf("Create error = %v, want ErrImageNotRegistered", err)
	}
}

func TestRunnerConfigurationSeams(t *testing.T) {
	runner := newRunFixture(t).runner
	if runner.WithDefaults(RunOptions{Name: "configured"}).defaults.Name != "configured" {
		t.Error("WithDefaults did not store defaults")
	}
	reconciler := &stubReconciler{}
	if runner.WithReconciler(reconciler).reconciler != reconciler {
		t.Error("WithReconciler did not store the reconciler")
	}
}

func TestRunReportsMarkRunningEventFailure(t *testing.T) {
	fixture := newRunFixture(t)
	boom := errors.New("event")
	fixture.store.appendErr = boom
	if _, err := fixture.runner.Run(context.Background(),
		"freebsd:14.5-RELEASE", fixture.options); !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
	if len(fixture.store.jails.Jails) != 0 || len(fixture.store.ports.Addresses) != 0 {
		t.Errorf("event failure left state: %+v %+v", fixture.store.jails, fixture.store.ports)
	}
}
