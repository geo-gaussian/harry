package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type repairFakeDatasets struct {
	datasets           []string
	snapshots          map[string][]string
	destroyed          []string
	destroyedSnapshots []string
	ensured            []string
	listErr            error
	listSnapshotsErr   error
	destroyErr         error
	ensureErr          error
	snapshotErr        error
}

func (f *repairFakeDatasets) EnsureDataset(_ context.Context, name string) (bool, error) {
	if f.ensureErr != nil {
		return false, f.ensureErr
	}
	f.ensured = append(f.ensured, name)
	f.datasets = append(f.datasets, name)
	return true, nil
}

func (f *repairFakeDatasets) List(context.Context) ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]string(nil), f.datasets...), nil
}

func (f *repairFakeDatasets) ListSnapshots(_ context.Context, dataset string) ([]string, error) {
	if f.listSnapshotsErr != nil {
		return nil, f.listSnapshotsErr
	}
	return append([]string(nil), f.snapshots[dataset]...), nil
}

func (f *repairFakeDatasets) Destroy(_ context.Context, dataset string, _ bool) error {
	if f.destroyErr != nil {
		return f.destroyErr
	}
	f.destroyed = append(f.destroyed, dataset)
	kept := make([]string, 0, len(f.datasets))
	for _, entry := range f.datasets {
		if entry != dataset && !strings.HasPrefix(entry, dataset+"/") {
			kept = append(kept, entry)
		}
	}
	f.datasets = kept
	return nil
}

func (f *repairFakeDatasets) DestroySnapshot(_ context.Context, dataset, snapshot string) error {
	if f.snapshotErr != nil {
		return f.snapshotErr
	}
	f.destroyedSnapshots = append(f.destroyedSnapshots, dataset+"@"+snapshot)
	existing := f.snapshots[dataset]
	kept := make([]string, 0, len(existing))
	for _, entry := range existing {
		if entry != snapshot {
			kept = append(kept, entry)
		}
	}
	f.snapshots[dataset] = kept
	return nil
}

type repairFixture struct {
	repair    *Repair
	datasets  *repairFakeDatasets
	host      *repairFakeHost
	confirmer *bootstrapConfirmer
	policy    *Policy
	state     *HelperState
	root      string
	stateDir  string
}

func newRepairFixture(t *testing.T) *repairFixture {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	policy := &Policy{
		Version: PolicyVersion,
		State: StatePolicy{
			Dir: stateDir, AuditLog: filepath.Join(stateDir, "audit.jsonl"), MaxAuditBytes: 1 << 20,
		},
		Managed: ManagedRoots{Datasets: []string{"zroot/harry"}},
	}
	state, err := OpenHelperState(stateDir, policy.State.AuditLog, policy.State.MaxAuditBytes)
	if err != nil {
		t.Fatal(err)
	}
	datasets := &repairFakeDatasets{snapshots: map[string][]string{}}
	host := &repairFakeHost{}
	confirmer := &bootstrapConfirmer{terminal: true, answer: true}
	repair := &Repair{
		isRoot:     func() bool { return true },
		loadPolicy: func(string) (*Policy, error) { return policy, nil },
		openState:  OpenHelperState,
		datasets:   datasets,
		host:       host,
		confirmer:  confirmer,
		policyPath: DefaultPolicyPath,
	}
	return &repairFixture{
		repair: repair, datasets: datasets, host: host, confirmer: confirmer, policy: policy,
		state: state, root: root, stateDir: stateDir,
	}
}

func repairTime() time.Time {
	return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
}

func repairOwnership(kind, id, name string, owner uint32) OwnershipRecord {
	now := repairTime()
	return OwnershipRecord{
		ID: id, Kind: kind, Name: name, OwnerUID: owner, State: "active",
		CreatedAt: now, UpdatedAt: now,
	}
}

func repairLease(networkID, address, kind, id string, owner uint32) AddressLease {
	return AddressLease{
		NetworkID: networkID, Address: address, PrefixLen: 24, OwnerUID: owner,
		ResourceKind: kind, ResourceID: id, AllocatedAt: repairTime(),
	}
}

func repairHas(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func repairContains(values []string, fragment string) bool {
	for _, value := range values {
		if strings.Contains(value, fragment) {
			return true
		}
	}
	return false
}

func TestRepairManagedRootsAndConfirmation(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.policy.Managed.Datasets = []string{"zroot/harry", "zroot/missing"}
	f.datasets.datasets = []string{"zroot/harry"}
	f.repair.confirmer = nil
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairConfirmationRequired) {
		t.Fatalf("nil confirmer = %v", err)
	}
	f.repair.confirmer = &bootstrapConfirmer{terminal: false, answer: true}
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairConfirmationRequired) {
		t.Fatalf("non-terminal = %v", err)
	}
	confirmErr := errors.New("confirm failed")
	f.repair.confirmer = &bootstrapConfirmer{terminal: true, answer: true, err: confirmErr}
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, confirmErr) {
		t.Fatalf("confirm error = %v", err)
	}
	f.repair.confirmer = &bootstrapConfirmer{terminal: true, answer: false}
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairDeclined) {
		t.Fatalf("declined = %v", err)
	}
	if len(f.datasets.ensured) != 0 {
		t.Fatalf("declined repair ensured %v", f.datasets.ensured)
	}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil || len(report.Changes) != 1 ||
		report.Changes[0] != "create managed dataset zroot/missing" ||
		!repairHas(report.Checks, "managed dataset: zroot/harry") || len(f.datasets.ensured) != 0 {
		t.Fatalf("dry-run repair = %+v, %v ensured=%v", report, err, f.datasets.ensured)
	}
	confirmer := &bootstrapConfirmer{terminal: true, answer: true}
	f.repair.confirmer = confirmer
	report, err = f.repair.Run(ctx, RepairOptions{})
	if err != nil || confirmer.calls != 1 || len(report.Changes) != 1 ||
		len(confirmer.changes) != 1 || len(f.datasets.ensured) != 1 ||
		f.datasets.ensured[0] != "zroot/missing" {
		t.Fatalf("confirmed repair = %+v, calls=%d, ensured=%v, %v",
			report, confirmer.calls, f.datasets.ensured, err)
	}
	confirmer = &bootstrapConfirmer{terminal: true, answer: true}
	f.repair.confirmer = confirmer
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true})
	if err != nil || confirmer.calls != 0 || len(report.Changes) != 0 ||
		!repairHas(report.Checks, "managed dataset: zroot/missing") {
		t.Fatalf("no-op repair = %+v, calls=%d, %v", report, confirmer.calls, err)
	}
}

func TestRepairServiceValidationAndPlanErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := NewRepair(nil, nil, func() bool { return true }).Run(ctx, RepairOptions{}); err == nil {
		t.Fatal("missing runner accepted")
	}
	production := NewRepair(runner.NewFake(), nil, func() bool { return true })
	if production.datasets == nil || production.host == nil {
		t.Fatal("production repair dependencies missing")
	}
	var nilRepair *Repair
	if _, err := nilRepair.Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairRoot) {
		t.Fatalf("nil repair = %v", err)
	}
	if _, err := (&Repair{}).Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairRoot) {
		t.Fatalf("empty repair = %v", err)
	}
	f := newRepairFixture(t)
	f.repair.isRoot = func() bool { return false }
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, ErrRepairRoot) {
		t.Fatalf("non-root = %v", err)
	}
	f = newRepairFixture(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.repair.Run(canceled, RepairOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v", err)
	}
	f = newRepairFixture(t)
	loadErr := errors.New("load policy")
	f.repair.loadPolicy = func(string) (*Policy, error) { return nil, loadErr }
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, loadErr) {
		t.Fatalf("policy error = %v", err)
	}
	f.repair.loadPolicy = func(string) (*Policy, error) { return nil, nil }
	if _, err := f.repair.Run(ctx, RepairOptions{}); err == nil {
		t.Fatal("nil policy accepted")
	}
	wrongPolicy := *f.policy
	wrongPolicy.Version = PolicyVersion + 1
	f.repair.loadPolicy = func(string) (*Policy, error) { return &wrongPolicy, nil }
	if _, err := f.repair.Run(ctx, RepairOptions{}); err == nil {
		t.Fatal("wrong policy accepted")
	}
	f.repair.loadPolicy = func(string) (*Policy, error) { return f.policy, nil }
	openErr := errors.New("open state")
	f.repair.openState = func(string, string, int64) (*HelperState, error) { return nil, openErr }
	if _, err := f.repair.Run(ctx, RepairOptions{}); !errors.Is(err, openErr) {
		t.Fatalf("open state error = %v", err)
	}
	f.repair.openState = OpenHelperState
	unlock, err := f.state.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{}); err == nil {
		t.Fatal("busy state accepted")
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	f = newRepairFixture(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "loading ownership") {
		t.Fatalf("corrupt ownership = %v", err)
	}
	f = newRepairFixture(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, LeasesFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "loading leases") {
		t.Fatalf("corrupt leases = %v", err)
	}
	f = newRepairFixture(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "loading networks") {
		t.Fatalf("corrupt networks = %v", err)
	}
	f = newRepairFixture(t)
	f.datasets.listErr = errors.New("list")
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); err == nil ||
		!strings.Contains(err.Error(), "listing datasets") {
		t.Fatalf("list datasets error = %v", err)
	}
	f = newRepairFixture(t)
	f.datasets.ensureErr = errors.New("ensure")
	if _, err := f.repair.Run(ctx, RepairOptions{Yes: true}); err == nil ||
		!strings.Contains(err.Error(), "creating managed dataset") {
		t.Fatalf("apply error through run = %v", err)
	}
}

func TestRepairApplyErrors(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.datasets.snapshotErr = errors.New("snapshot")
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		destroySnapshots: []repairSnapshot{{dataset: "zroot/harry", snapshot: "layer"}},
	}, f.datasets); err == nil {
		t.Fatal("snapshot destroy error ignored")
	}
	f.datasets.snapshotErr = nil
	f.datasets.destroyErr = errors.New("destroy")
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		destroyDatasets: []string{"zroot/harry/x"},
	}, f.datasets); err == nil {
		t.Fatal("dataset destroy error ignored")
	}
	f.datasets.destroyErr = zfs.ErrNotFound
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		destroyDatasets: []string{"zroot/harry/x"},
	}, f.datasets); err != nil {
		t.Fatalf("missing dataset destroy = %v", err)
	}
	f.datasets.destroyErr = nil
	f.datasets.ensureErr = errors.New("ensure")
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		ensureDatasets: []string{"zroot/harry"},
	}, f.datasets); err == nil {
		t.Fatal("ensure error ignored")
	}
	f.datasets.ensureErr = nil
	oldRemove := stateRemove
	stateRemove = func(string) error { return errors.New("remove") }
	defer func() { stateRemove = oldRemove }()
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		removeJournals: []string{"1111111111"},
	}, f.datasets); err == nil {
		t.Fatal("journal remove error ignored")
	}
	stateRemove = oldRemove
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		ownershipChanged: true, ownership: OwnershipFile{Records: []OwnershipRecord{{}}},
	}, f.datasets); err == nil {
		t.Fatal("invalid ownership save accepted")
	}
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		leasesChanged: true, leases: LeasesFile{Addresses: []AddressLease{{}}},
	}, f.datasets); err == nil {
		t.Fatal("invalid lease save accepted")
	}
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		ownershipChanged: true, leasesChanged: true,
		ownership: OwnershipFile{Records: []OwnershipRecord{repairOwnership("network", "abcdef0123", "app", 1000)}},
		leases: LeasesFile{Addresses: []AddressLease{
			repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
		}},
	}, f.datasets); err != nil {
		t.Fatalf("state save = %v", err)
	}
}
