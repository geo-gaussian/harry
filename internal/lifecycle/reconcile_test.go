package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/encode"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

var reconcileNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func newReconcileFixture(record jail.Jail) (*Reconciler, *fakeRunStore, *fakeRunJail, *fakeRunZFS) {
	store := &fakeRunStore{
		jails: state.JailsFile{
			SchemaVersion: state.SchemaVersion,
			Jails:         []jail.Jail{record},
		},
	}
	jails := &fakeRunJail{}
	datasets := &fakeRunZFS{}
	reconciler := NewReconciler(jails, datasets, store)
	reconciler.now = func() time.Time { return reconcileNow }
	return reconciler, store, jails, datasets
}

func runningRecord() jail.Jail {
	return jail.Jail{
		ID:          "a1b2c3d4e5",
		Name:        "demo",
		State:       jail.StateRunning,
		RuntimeMode: jail.RuntimeEntryPoint,
		JID:         4,
		Dataset:     "zroot/azkaban/jails/a1b2c3d4e5",
	}
}

func TestReconcilePrunesOrphanedAllocations(t *testing.T) {
	reconciler, store, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	store.ports = state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses: []state.AddressAllocation{
			{Address: "10.0.0.2", JailID: "a1b2c3d4e5"},
			{Address: "10.0.0.9", JailID: "ffffffffff"},
		},
		Ports: []state.PortAllocation{
			{HostPort: 8080, JailID: "a1b2c3d4e5"},
			{HostPort: 9090, JailID: "ffffffffff"},
		},
	}

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(store.ports.Addresses) != 1 || store.ports.Addresses[0].JailID != "a1b2c3d4e5" {
		t.Errorf("addresses = %+v", store.ports.Addresses)
	}
	if len(store.ports.Ports) != 1 || store.ports.Ports[0].JailID != "a1b2c3d4e5" {
		t.Errorf("ports = %+v", store.ports.Ports)
	}
	if store.jailsSaves != 0 || store.portsSaves != 1 || store.appends != 1 {
		t.Errorf("saves=%d ports=%d appends=%d", store.jailsSaves, store.portsSaves, store.appends)
	}
	if store.events[0].Action != "state.reconcile" || store.events[0].Detail["orphaned_addresses"] != 1 ||
		store.events[0].Detail["orphaned_ports"] != 1 {
		t.Errorf("event = %+v", store.events[0])
	}
}

func TestReconcileKeepsAllocationsForPartialRecords(t *testing.T) {
	record := runningRecord()
	record.State = jail.StatePartial
	reconciler, store, _, _ := newReconcileFixture(record)
	store.ports = state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.2", JailID: record.ID}},
		Ports:         []state.PortAllocation{{HostPort: 8080, JailID: record.ID}},
	}

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if store.portsSaves != 0 || store.appends != 0 {
		t.Errorf("ports saves=%d appends=%d, want none", store.portsSaves, store.appends)
	}
}

func TestReconcileReportsAllocationLoadFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	boom := errors.New("ports load")
	store.loadPortsAt = map[int]error{1: boom}

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}

func TestReconcileReportsAllocationSaveFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	store.ports = state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.9", JailID: "ffffffffff"}},
	}
	boom := errors.New("ports save")
	store.savePortsErr = boom

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}

func TestReconcileLeavesConsistentRunningRecordAlone(t *testing.T) {
	reconciler, store, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(records) != 1 || records[0].State != jail.StateRunning {
		t.Fatalf("records = %+v", records)
	}
	if store.jailsSaves != 0 || store.appends != 0 {
		t.Errorf("unexpected saves=%d appends=%d", store.jailsSaves, store.appends)
	}
}

func TestReconcileMarksMissingJailStopped(t *testing.T) {
	reconciler, store, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	record := records[0]
	if record.State != jail.StateStopped {
		t.Errorf("state = %q, want stopped", record.State)
	}
	if record.JID != 0 {
		t.Errorf("JID = %d, want 0", record.JID)
	}
	if record.FinishedAt == nil || !record.FinishedAt.Equal(reconcileNow) {
		t.Errorf("FinishedAt = %v, want %v", record.FinishedAt, reconcileNow)
	}
	if store.jailsSaves != 1 || store.appends != 1 {
		t.Errorf("saves=%d appends=%d", store.jailsSaves, store.appends)
	}
	assertReconcileEvent(t, store.events[0], "running", "stopped")
}

func TestReconcileWithoutAnExitFileMarksStopped(t *testing.T) {
	reconciler, _, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateStopped || records[0].ExitCode != nil {
		t.Errorf("record = %+v, want stopped without an exit code", records[0])
	}
}

func TestReconcileRecordsEntryPointExitCode(t *testing.T) {
	reconciler, store, jails, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-potter-exit"), []byte("7\n"), 0o600); err != nil {
		t.Fatalf("writing the exit status: %v", err)
	}
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	record := records[0]
	if record.State != jail.StateExited {
		t.Errorf("state = %q, want exited", record.State)
	}
	if record.ExitCode == nil || *record.ExitCode != 7 {
		t.Errorf("ExitCode = %v, want 7", record.ExitCode)
	}
	if record.JID != 0 {
		t.Errorf("JID = %d, want 0", record.JID)
	}
	if record.FinishedAt == nil || !record.FinishedAt.Equal(reconcileNow) {
		t.Errorf("FinishedAt = %v, want %v", record.FinishedAt, reconcileNow)
	}
	if jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", jails.removeCalls)
	}
	assertReconcileEvent(t, store.events[0], "running", "exited")
}

func TestReconcileDoesNotRemoveAReplacementJail(t *testing.T) {
	reconciler, _, jails, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-potter-exit"), []byte("7\n"), 0o600); err != nil {
		t.Fatalf("writing the exit status: %v", err)
	}
	jails.list = []jail.Runtime{{JID: 8, Name: "demo"}}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateExited {
		t.Errorf("state = %q, want exited", records[0].State)
	}
	if jails.removeCalls != 0 {
		t.Errorf("removed a replacement jail: %v", jails.removes)
	}
}

func TestReconcileAcceptsExitCodeZero(t *testing.T) {
	reconciler, _, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-potter-exit"), []byte("0\n"), 0o600); err != nil {
		t.Fatalf("writing the exit status: %v", err)
	}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateExited || records[0].ExitCode == nil || *records[0].ExitCode != 0 {
		t.Errorf("record = %+v, want exited with code 0", records[0])
	}
}

func TestReconcileIgnoresAMalformedExitCode(t *testing.T) {
	for _, value := range []string{"not-a-number", "-1", "256", ""} {
		t.Run(value, func(t *testing.T) {
			reconciler, _, _, datasets := newReconcileFixture(runningRecord())
			datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
			datasets.mountpoint = t.TempDir()
			if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-potter-exit"), []byte(value), 0o600); err != nil {
				t.Fatalf("writing the exit status: %v", err)
			}

			records, err := reconciler.Reconcile(context.Background())
			if err != nil {
				t.Fatalf("Reconcile error: %v", err)
			}
			if records[0].State != jail.StateStopped || records[0].ExitCode != nil {
				t.Errorf("record = %+v, want stopped without an exit code", records[0])
			}
		})
	}
}

func TestReconcileIgnoresTheExitFileForRunControl(t *testing.T) {
	record := runningRecord()
	record.RuntimeMode = jail.RuntimeRunControl
	reconciler, _, _, datasets := newReconcileFixture(record)
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-potter-exit"), []byte("7\n"), 0o600); err != nil {
		t.Fatalf("writing the exit status: %v", err)
	}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateStopped || records[0].ExitCode != nil {
		t.Errorf("record = %+v, want stopped without an exit code", records[0])
	}
}

func TestReconcileReportsAnExitFileReadFailure(t *testing.T) {
	reconciler, _, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	datasets.mountpoint = t.TempDir()
	boom := errors.New("read failed")
	reconciler.readFile = func(string) ([]byte, error) { return nil, boom }

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}

func TestReconcileReportsAMountpointFailure(t *testing.T) {
	reconciler, _, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	boom := errors.New("mountpoint failed")
	datasets.getErrAt = "mountpoint"
	datasets.getErr = boom

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}

func TestExitCodeIgnoresNonEntryPointRecords(t *testing.T) {
	reconciler, _, _, _ := newReconcileFixture(runningRecord())
	record := runningRecord()
	record.RuntimeMode = jail.RuntimeRunControl
	if code, err := reconciler.exitCode(context.Background(), record); err != nil || code != nil {
		t.Errorf("exitCode for run-control = %v, %v; want nil, nil", code, err)
	}
	record.RuntimeMode = jail.RuntimeEntryPoint
	record.Dataset = ""
	if code, err := reconciler.exitCode(context.Background(), record); err != nil || code != nil {
		t.Errorf("exitCode without a dataset = %v, %v; want nil, nil", code, err)
	}
}

func TestReconcileClearsTheExitCodeWhenAJailIsRunningAgain(t *testing.T) {
	record := runningRecord()
	record.State = jail.StateExited
	record.JID = 0
	exitCode := 7
	record.ExitCode = &exitCode
	reconciler, _, jails, datasets := newReconcileFixture(record)
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateRunning || records[0].ExitCode != nil {
		t.Errorf("record = %+v, want running without an exit code", records[0])
	}
}

func TestReconcileMarksMissingJailAndDatasetError(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	record := records[0]
	if record.State != jail.StateError {
		t.Errorf("state = %q, want error", record.State)
	}
	if record.JID != 0 {
		t.Errorf("JID = %d, want 0", record.JID)
	}
	assertReconcileEvent(t, store.events[0], "running", "error")
}

func TestReconcileMarksCreatingPartial(t *testing.T) {
	record := runningRecord()
	record.State = jail.StateCreating
	reconciler, store, _, _ := newReconcileFixture(record)

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StatePartial {
		t.Errorf("state = %q, want partial", records[0].State)
	}
	if records[0].JID != 0 {
		t.Errorf("JID = %d, want 0", records[0].JID)
	}
	assertReconcileEvent(t, store.events[0], "creating", "partial")
}

func TestReconcilePromotesStoppedRecord(t *testing.T) {
	record := runningRecord()
	record.State = jail.StateStopped
	record.JID = 0
	finished := reconcileNow.Add(-time.Hour)
	record.FinishedAt = &finished
	reconciler, store, jails, datasets := newReconcileFixture(record)
	jails.list = []jail.Runtime{{JID: 7, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	got := records[0]
	if got.State != jail.StateRunning {
		t.Errorf("state = %q, want running", got.State)
	}
	if got.JID != 7 {
		t.Errorf("JID = %d, want 7", got.JID)
	}
	if got.StartedAt == nil || !got.StartedAt.Equal(reconcileNow) {
		t.Errorf("StartedAt = %v, want %v", got.StartedAt, reconcileNow)
	}
	if got.FinishedAt != nil {
		t.Errorf("FinishedAt = %v, want nil", got.FinishedAt)
	}
	assertReconcileEvent(t, store.events[0], "stopped", "running")
}

func TestReconcileLeavesPartialAlone(t *testing.T) {
	record := runningRecord()
	record.State = jail.StatePartial
	record.JID = 0
	reconciler, store, _, _ := newReconcileFixture(record)

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StatePartial {
		t.Errorf("state = %q, want partial", records[0].State)
	}
	if store.jailsSaves != 0 || store.appends != 0 {
		t.Errorf("unexpected saves=%d appends=%d", store.jailsSaves, store.appends)
	}
}

func TestReconcileMatchesByJID(t *testing.T) {
	reconciler, _, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 5, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateStopped {
		t.Errorf("state = %q, want stopped", records[0].State)
	}
}

func TestReconcileMatchesNameWhenJIDUnknown(t *testing.T) {
	record := runningRecord()
	record.State = jail.StateStopped
	record.JID = 0
	reconciler, _, jails, datasets := newReconcileFixture(record)
	jails.list = []jail.Runtime{{JID: 9, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateRunning || records[0].JID != 9 {
		t.Errorf("record = %+v, want running JID 9", records[0])
	}
}

func TestReconcileIgnoresUnrelatedJail(t *testing.T) {
	reconciler, _, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 4, Name: "other"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateStopped {
		t.Errorf("state = %q, want stopped", records[0].State)
	}
}

func TestReconcileMatchesRuntimeWithUnknownJID(t *testing.T) {
	reconciler, _, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 0, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateRunning {
		t.Errorf("state = %q, want running", records[0].State)
	}
}

func TestReconcileKeepsExistingStartedAt(t *testing.T) {
	record := runningRecord()
	record.State = jail.StateStopped
	record.JID = 0
	started := reconcileNow.Add(-time.Hour)
	record.StartedAt = &started
	reconciler, _, jails, datasets := newReconcileFixture(record)
	jails.list = []jail.Runtime{{JID: 7, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].StartedAt == nil || !records[0].StartedAt.Equal(started) {
		t.Errorf("StartedAt = %v, want %v", records[0].StartedAt, started)
	}
}

func TestReconcileKeepsExistingFinishedAt(t *testing.T) {
	record := runningRecord()
	finished := reconcileNow.Add(-time.Hour)
	record.FinishedAt = &finished
	reconciler, _, _, datasets := newReconcileFixture(record)
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].FinishedAt == nil || !records[0].FinishedAt.Equal(finished) {
		t.Errorf("FinishedAt = %v, want %v", records[0].FinishedAt, finished)
	}
}

func TestReconcileRejectsLockFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	store.lockErr = errors.New("locked")

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileRejectsLoadFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	store.loadJailsAt = map[int]error{1: errors.New("load")}

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileRejectsJailListFailure(t *testing.T) {
	reconciler, _, jails, _ := newReconcileFixture(runningRecord())
	jails.listErr = errors.New("jls")

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileRejectsDatasetListFailure(t *testing.T) {
	reconciler, _, _, datasets := newReconcileFixture(runningRecord())
	datasets.listErr = errors.New("zfs")

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileRejectsSaveFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	store.saveJailsErr = errors.New("save")

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileRejectsEventFailure(t *testing.T) {
	reconciler, store, _, datasets := newReconcileFixture(runningRecord())
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	store.appendErr = errors.New("append")

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestReconcileEmptyState(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(jail.Jail{})
	store.jails.Jails = nil

	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(records) != 0 {
		t.Errorf("records = %+v, want none", records)
	}
	if store.jailsSaves != 0 || store.appends != 0 {
		t.Errorf("unexpected saves=%d appends=%d", store.jailsSaves, store.appends)
	}
}

func TestReconcilePrunesStaleAnchors(t *testing.T) {
	reconciler, _, jails, datasets := newReconcileFixture(runningRecord())
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	datasets.datasets = []string{"zroot/azkaban/jails/a1b2c3d4e5"}
	pruner := &fakeRedirectPruner{}
	reconciler.WithRedirects(pruner)

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if pruner.calls != 1 {
		t.Fatalf("prune calls = %d, want 1", pruner.calls)
	}
	if !pruner.keep["a1b2c3d4e5"] || len(pruner.keep) != 1 {
		t.Errorf("keep = %+v, want only the running jail", pruner.keep)
	}
}

func TestReconcilePrunesAfterCorrectingState(t *testing.T) {
	reconciler, _, _, _ := newReconcileFixture(runningRecord())
	pruner := &fakeRedirectPruner{}
	reconciler.WithRedirects(pruner)

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if len(pruner.keep) != 0 {
		t.Errorf("keep = %+v, want no running jails", pruner.keep)
	}
}

func TestReconcileReportsPruneFailures(t *testing.T) {
	reconciler, _, _, _ := newReconcileFixture(runningRecord())
	reconciler.WithRedirects(&fakeRedirectPruner{err: errors.New("prune failed")})

	if _, err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile returned no error")
	}
}

func TestRunningIDs(t *testing.T) {
	records := []jail.Jail{
		{ID: "a1b2c3d4e5", State: jail.StateRunning},
		{ID: "ffffffffff", State: jail.StateStopped},
		{ID: "0123456789", State: jail.StateError},
	}
	keep := runningIDs(records)
	if len(keep) != 1 || !keep["a1b2c3d4e5"] {
		t.Errorf("runningIDs = %+v, want only the running jail", keep)
	}
}

type fakeRedirectPruner struct {
	calls int
	keep  map[string]bool
	err   error
}

func (f *fakeRedirectPruner) PruneRedirects(_ context.Context, keep map[string]bool) error {
	f.calls++
	f.keep = make(map[string]bool, len(keep))
	for id, present := range keep {
		f.keep[id] = present
	}
	return f.err
}

func assertReconcileEvent(t *testing.T, event state.Event, from, to string) {
	t.Helper()
	if event.Action != "jail.reconcile" {
		t.Errorf("Action = %q", event.Action)
	}
	if event.Subject != "a1b2c3d4e5" {
		t.Errorf("Subject = %q", event.Subject)
	}
	if event.Outcome != state.OutcomeWarning {
		t.Errorf("Outcome = %q", event.Outcome)
	}
	if event.Detail["from"] != from || event.Detail["to"] != to {
		t.Errorf("Detail = %+v, want %s -> %s", event.Detail, from, to)
	}
}

type migrationRunZFS struct {
	*fakeRunZFS
	properties map[string]map[string]string
	renames    []string
}

func (z *migrationRunZFS) Exists(_ context.Context, name string) (bool, error) {
	_, ok := z.properties[name]
	return ok, nil
}

func (z *migrationRunZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	return z.properties[dataset][key], nil
}

func (z *migrationRunZFS) Rename(_ context.Context, from, to string) error {
	z.renames = append(z.renames, from+" -> "+to)
	z.properties[to] = z.properties[from]
	delete(z.properties, from)
	return nil
}

func (z *migrationRunZFS) SetProperty(_ context.Context, dataset, key, value string) error {
	if z.properties[dataset] == nil {
		z.properties[dataset] = map[string]string{}
	}
	z.properties[dataset][key] = value
	return nil
}

func TestReconcileMigratesImagesWithTheBinaryEncoder(t *testing.T) {
	identity := "freebsd:14.5-RELEASE@sha256:abc123"
	component, err := encode.Encode(identity)
	if err != nil {
		t.Fatalf("encoding %q: %v", identity, err)
	}
	dataset := "zroot/azkaban/potions/" + component
	store := &fakeRunStore{
		images: state.ImagesFile{
			SchemaVersion: state.SchemaVersion,
			Images: []jail.Image{{
				Identity:        identity,
				Dataset:         dataset,
				Snapshot:        "base",
				EncodingVersion: 0,
			}},
		},
	}
	datasets := &migrationRunZFS{
		fakeRunZFS: &fakeRunZFS{datasets: []string{dataset}},
		properties: map[string]map[string]string{
			dataset: {"harry-potter:identity": identity},
		},
	}
	reconciler := NewReconciler(&fakeRunJail{}, datasets, store)

	if _, err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}

	if len(datasets.renames) != 0 {
		t.Errorf("renames = %v, want none for the canonical name", datasets.renames)
	}
	if len(store.savedImages.Images) != 1 {
		t.Fatalf("saved images = %+v", store.savedImages.Images)
	}
	record := store.savedImages.Images[0]
	if record.Dataset != dataset || record.EncodingVersion != encode.Version {
		t.Errorf("record = %+v, want dataset %s version %d", record, dataset, encode.Version)
	}
	if got := datasets.properties[dataset]["harry-potter:encoding"]; got != strconv.Itoa(encode.Version) {
		t.Errorf("encoding property = %q, want %d", got, encode.Version)
	}
	if len(store.events) != 1 || store.events[0].Action != "encoding.migrate" || store.events[0].Subject != identity {
		t.Errorf("events = %+v", store.events)
	}
}

func TestReconcileReportsImageMigrationFailure(t *testing.T) {
	reconciler, store, _, _ := newReconcileFixture(runningRecord())
	boom := errors.New("image migration")
	store.loadImagesErr = boom

	if _, err := reconciler.Reconcile(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Reconcile error = %v, want boom", err)
	}
}
