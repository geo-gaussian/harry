package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func saveRepairJournal(t *testing.T, state *HelperState, journal OperationJournal) {
	t.Helper()
	if err := state.SaveJournal(journal); err != nil {
		t.Fatal(err)
	}
}

func repairJournal(id, operation, phase string, sentinels JournalSentinels) OperationJournal {
	return OperationJournal{
		ID: id, Operation: operation, OwnerUID: 1000, ResourceID: "abcdef0123",
		Phase: phase, Sentinels: sentinels, StartedAt: repairTime(), UpdatedAt: repairTime(),
	}
}

func TestRepairJournalReconciliation(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.datasets.datasets = []string{"zroot/harry", "zroot/harry/uncommitted"}
	f.datasets.snapshots["zroot/harry"] = []string{"layer"}
	saveRepairJournal(t, f.state, repairJournal("1111111111", "network.remove", JournalCommitted,
		JournalSentinels{}))
	pending := repairJournal("2222222222", "build.prepare", JournalPending, JournalSentinels{
		Datasets: []string{
			"zroot/harry/uncommitted", "zroot/harry/uncommitted", "zroot/harry/absent",
			"outside/ds", "zroot/harry",
		},
		Snapshots: []string{
			"zroot/harry@layer", "zroot/harry@layer", "zroot/harry@missing",
			"bad", "outside/ds@snap", "zroot/harry/missing@snap",
		},
		Interfaces: []string{"hv1"},
		Anchors:    []string{"harry/net-1"},
		Paths:      []string{"/var/run/harry/jails/x"},
	})
	saveRepairJournal(t, f.state, pending)
	journalDir := filepath.Join(f.stateDir, JournalsDirName)
	if err := os.Mkdir(filepath.Join(journalDir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(journalDir, "ignored.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run journal repair: %v", err)
	}
	for _, expected := range []string{
		"remove terminal journal 1111111111",
		"remove uncommitted journal 2222222222 (build.prepare)",
		"remove uncommitted dataset zroot/harry/uncommitted",
		"remove uncommitted snapshot zroot/harry@layer",
	} {
		if !repairHas(report.Changes, expected) {
			t.Errorf("changes missing %q: %v", expected, report.Changes)
		}
	}
	for _, expected := range []string{
		"journal 2222222222 references unmanaged dataset outside/ds",
		"journal 2222222222 references managed root zroot/harry",
		"journal 2222222222 has invalid snapshot sentinel bad",
		"journal 2222222222 references unmanaged snapshot outside/ds@snap",
		"journal 2222222222 has unresolved interface residue: hv1",
		"journal 2222222222 has unresolved anchor residue: harry/net-1",
		"journal 2222222222 has unresolved path residue: /var/run/harry/jails/x",
	} {
		if !repairContains(report.Warnings, expected) {
			t.Errorf("warnings missing %q: %v", expected, report.Warnings)
		}
	}
	if len(f.datasets.destroyed) != 0 || len(f.datasets.destroyedSnapshots) != 0 {
		t.Fatalf("dry-run destroyed datasets=%v snapshots=%v",
			f.datasets.destroyed, f.datasets.destroyedSnapshots)
	}
	if _, err := f.state.LoadJournal("2222222222"); err != nil {
		t.Fatalf("dry-run removed journal: %v", err)
	}
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true})
	if err != nil {
		t.Fatalf("journal repair: %v", err)
	}
	if len(f.datasets.destroyed) != 1 || f.datasets.destroyed[0] != "zroot/harry/uncommitted" ||
		len(f.datasets.destroyedSnapshots) != 1 ||
		f.datasets.destroyedSnapshots[0] != "zroot/harry@layer" {
		t.Fatalf("destroyed datasets=%v snapshots=%v",
			f.datasets.destroyed, f.datasets.destroyedSnapshots)
	}
	if _, err := f.state.LoadJournal("1111111111"); err == nil {
		t.Fatal("terminal journal kept")
	}
	if _, err := f.state.LoadJournal("2222222222"); err == nil {
		t.Fatal("pending journal kept")
	}
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true})
	if err != nil || len(report.Changes) != 0 || len(report.Warnings) != 0 {
		t.Fatalf("second journal repair = %+v, %v", report, err)
	}
}

func TestRepairJournalErrors(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, JournalsDirName, "aaaaaaaaaa.json"),
		[]byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "loading journal") {
		t.Fatalf("corrupt journal = %v", err)
	}
	f = newRepairFixture(t)
	if err := os.RemoveAll(filepath.Join(f.stateDir, JournalsDirName)); err != nil {
		t.Fatal(err)
	}
	if _, err := buildRepairPlan(ctx, f.state, f.policy, f.datasets, f.host); err == nil ||
		!strings.Contains(err.Error(), "listing journals") {
		t.Fatalf("missing journal directory = %v", err)
	}
	f = newRepairFixture(t)
	f.datasets.datasets = []string{"zroot/harry"}
	saveRepairJournal(t, f.state, repairJournal("2222222222", "network.remove", JournalApplying,
		JournalSentinels{Snapshots: []string{"zroot/harry@layer"}}))
	f.datasets.listSnapshotsErr = errors.New("snapshots")
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "listing snapshots") {
		t.Fatalf("list snapshots error = %v", err)
	}
}
