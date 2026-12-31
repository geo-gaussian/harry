// cspell:ignore dbjail

package helper

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/vnet"
)

func repairFindOwnership(
	file OwnershipFile, kind, id string,
) (OwnershipRecord, bool) {
	for _, record := range file.Records {
		if record.Kind == kind && record.ID == id {
			return record, true
		}
	}
	return OwnershipRecord{}, false
}

func seedRepairState(t *testing.T, state *HelperState) {
	t.Helper()
	membershipApp := vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "aaaaaaaaaa", OwnerUID: 1000,
		IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: repairTime(),
	}
	membershipDB := vnet.NetworkMembership{
		ID: "c1c2c3d4e5", NetworkID: "1234567890", JailID: "bbbbbbbbbb", OwnerUID: 1000,
		IPAddress: "10.60.0.9", EpairHost: "hvc1c2c3d4a", EpairJail: "hvc1c2c3d4b",
		State: vnet.MembershipActive, CreatedAt: repairTime(),
	}
	membershipCache := vnet.NetworkMembership{
		ID: "d1d2c3d4e5", NetworkID: "7777777777", JailID: "cccccccccc", OwnerUID: 1000,
		IPAddress: "10.70.0.2", EpairHost: "hvd1d2c3d4a", EpairJail: "hvd1d2c3d4b",
		State: vnet.MembershipActive, CreatedAt: repairTime(),
	}
	networks := []vnet.NetworkRecord{
		{
			ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge, Subnet: "10.50.0.0/24",
			Gateway: "10.50.0.1", Bridge: "harryabcdef01", OwnerUID: 1000,
			CreatedAt: repairTime(), Memberships: []vnet.NetworkMembership{membershipApp},
		},
		{
			ID: "1234567890", Name: "db", Driver: vnet.DriverBridge, Subnet: "10.60.0.0/24",
			Gateway: "10.60.0.1", Bridge: "harry12345678", OwnerUID: 1000,
			CreatedAt: repairTime(), Memberships: []vnet.NetworkMembership{membershipDB},
		},
		{
			ID: "7777777777", Name: "cache", Driver: vnet.DriverBridge, Subnet: "10.70.0.0/24",
			Gateway: "10.70.0.1", Bridge: "harry77777777", OwnerUID: 1000,
			CreatedAt: repairTime(), Memberships: []vnet.NetworkMembership{membershipCache},
		},
	}
	if err := state.SaveNetworks(NetworksFile{Networks: networks}); err != nil {
		t.Fatal(err)
	}
	membershipOwnership := repairOwnership("membership", "b1b2c3d4e5", "app/web", 2000)
	membershipOwnership.ParentID = "abcdef0123"
	ownership := OwnershipFile{Records: []OwnershipRecord{
		repairOwnership("network", "abcdef0123", "app", 1000),
		repairOwnership("network", "1234567890", "db-stale", 2000),
		repairOwnership("network", "ffffffffff", "ghost", 1000),
		membershipOwnership,
		repairOwnership("membership", "eeeeeeeeee", "app/ghost", 1000),
		repairOwnership("volume", "2222222222", "keep", 1000),
		repairOwnership("volume", "3333333333", "missing", 1000),
		repairOwnership("jail", "aaaaaaaaaa", "web", 1000),
		repairOwnership("jail", "bbbbbbbbbb", "dbjail", 1000),
		repairOwnership("build", "dddddddddd", "build-1", 1000),
	}}
	if err := state.SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	leases := LeasesFile{Addresses: []AddressLease{
		repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
		repairLease("abcdef0123", "10.50.0.9", "membership", "9999999999", 1000),
		repairLease("abcdef0123", "10.50.0.3", "membership", "b1b2c3d4e5", 1000),
		repairLease("9999999999", "10.90.0.2", "jail", "aaaaaaaaaa", 1000),
		repairLease("abcdef0123", "10.50.0.8", "jail", "dddddddddd", 1000),
		repairLease("1234567890", "10.60.0.9", "jail", "aaaaaaaaaa", 2000),
		repairLease("abcdef0123", "10.50.0.7", "jail", "aaaaaaaaaa", 1000),
	}}
	if err := state.SaveLeases(leases); err != nil {
		t.Fatal(err)
	}
	terminal := OperationJournal{
		ID: "1111111111", Operation: "network.remove", OwnerUID: 1000, ResourceID: "abcdef0123",
		Phase: JournalCommitted, StartedAt: repairTime(), UpdatedAt: repairTime(),
	}
	if err := state.SaveJournal(terminal); err != nil {
		t.Fatal(err)
	}
	pending := OperationJournal{
		ID: "2222222222", Operation: "build.prepare", OwnerUID: 1000, ResourceID: "build-1",
		Phase: JournalPending, StartedAt: repairTime(), UpdatedAt: repairTime(),
		Sentinels: JournalSentinels{
			Datasets: []string{
				"zroot/harry/volumes/keep", "zroot/harry/volumes/orphan",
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
		},
	}
	if err := state.SaveJournal(pending); err != nil {
		t.Fatal(err)
	}
}

func TestRepairComprehensiveReconciliation(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.policy.Managed.Datasets = []string{"zroot/harry", "zroot/missing"}
	f.datasets.datasets = []string{
		"zroot/harry", "zroot/harry/volumes/", "zroot/harry/volumes/bad_name",
		"zroot/harry/volumes/keep", "zroot/harry/volumes/keep/child",
		"zroot/harry/volumes/orphan", "zroot/harry/volumes/orphan/child",
		"zroot/harry/volumes/unknown", "zroot/harry/uncommitted",
	}
	f.datasets.snapshots["zroot/harry"] = []string{"layer"}
	seedRepairState(t, f.state)
	journalDir := filepath.Join(f.stateDir, JournalsDirName)
	if err := os.Mkdir(filepath.Join(journalDir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(journalDir, "ignored.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeOwnership, err := f.state.LoadOwnership()
	if err != nil {
		t.Fatal(err)
	}
	beforeLeases, err := f.state.LoadLeases()
	if err != nil {
		t.Fatal(err)
	}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run repair: %v", err)
	}
	if f.confirmer.calls != 0 || len(f.datasets.destroyed) != 0 ||
		len(f.datasets.destroyedSnapshots) != 0 || len(f.datasets.ensured) != 0 {
		t.Fatalf("dry-run mutated state: calls=%d destroyed=%v snapshots=%v ensured=%v",
			f.confirmer.calls, f.datasets.destroyed, f.datasets.destroyedSnapshots,
			f.datasets.ensured)
	}
	for _, expected := range []string{
		"managed dataset: zroot/harry",
		"create managed dataset zroot/missing",
		"remove orphan network ownership ffffffffff (ghost)",
		"remove orphan membership ownership eeeeeeeeee (app/ghost)",
		"add missing network ownership 7777777777 (cache)",
		"add missing membership ownership c1c2c3d4e5 (db/dbjail)",
		"add missing membership ownership d1d2c3d4e5 (cache/cccccccccc)",
		"remove orphan volume ownership 3333333333 (missing)",
		"remove orphan volume dataset zroot/harry/volumes/bad_name",
		"remove orphan volume dataset zroot/harry/volumes/orphan",
		"remove orphan volume dataset zroot/harry/volumes/unknown",
		"remove orphan address lease abcdef0123/10.50.0.9",
		"remove mismatched address lease abcdef0123/10.50.0.3",
		"remove orphan address lease 9999999999/10.90.0.2",
		"remove orphan address lease abcdef0123/10.50.0.8",
		"update address lease owner 1234567890/10.60.0.9",
		"add missing address lease 7777777777/10.70.0.2",
		"remove terminal journal 1111111111",
		"remove uncommitted journal 2222222222 (build.prepare)",
		"remove uncommitted dataset zroot/harry/uncommitted",
		"remove uncommitted snapshot zroot/harry@layer",
	} {
		if expected == "managed dataset: zroot/harry" {
			continue
		}
		if !repairContains(report.Changes, expected) {
			t.Errorf("changes missing %q: %v", expected, report.Changes)
		}
	}
	for _, expected := range []string{
		"network ownership 1234567890 does not match network state",
		"membership ownership b1b2c3d4e5 does not match membership state",
		"journal 2222222222 references unmanaged dataset outside/ds",
		"journal 2222222222 references managed root zroot/harry",
		"journal 2222222222 has invalid snapshot sentinel bad",
		"journal 2222222222 references unmanaged snapshot outside/ds@snap",
		"journal 2222222222 has unresolved interface residue: hv1",
		"journal 2222222222 has unresolved anchor residue: harry/net-1",
		"journal 2222222222 has unresolved path residue: /var/run/harry/jails/x",
		"address lease 1234567890/10.60.0.9 conflicts with an existing lease",
	} {
		if !repairContains(report.Warnings, expected) {
			t.Errorf("warnings missing %q: %v", expected, report.Warnings)
		}
	}
	if !repairHas(report.Checks, "managed dataset: zroot/harry") {
		t.Fatalf("checks = %v", report.Checks)
	}
	afterOwnership, err := f.state.LoadOwnership()
	if err != nil || len(afterOwnership.Records) != len(beforeOwnership.Records) {
		t.Fatalf("dry-run changed ownership: %+v, %v", afterOwnership, err)
	}
	afterLeases, err := f.state.LoadLeases()
	if err != nil || len(afterLeases.Addresses) != len(beforeLeases.Addresses) {
		t.Fatalf("dry-run changed leases: %+v, %v", afterLeases, err)
	}
	if _, err := f.state.LoadJournal("2222222222"); err != nil {
		t.Fatalf("dry-run removed journal: %v", err)
	}
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if f.confirmer.calls != 0 {
		t.Fatalf("yes repair prompted %d times", f.confirmer.calls)
	}
	ownership, err := f.state.LoadOwnership()
	if err != nil {
		t.Fatal(err)
	}
	if len(ownership.Records) != 10 {
		t.Fatalf("ownership after repair = %+v", ownership.Records)
	}
	for _, expected := range []struct {
		kind, id, name string
		owner          uint32
	}{
		{"network", "abcdef0123", "app", 1000},
		{"network", "1234567890", "db-stale", 2000},
		{"network", "7777777777", "cache", 1000},
		{"membership", "b1b2c3d4e5", "app/web", 2000},
		{"membership", "c1c2c3d4e5", "db/dbjail", 1000},
		{"membership", "d1d2c3d4e5", "cache/cccccccccc", 1000},
		{"volume", "2222222222", "keep", 1000},
	} {
		record, ok := repairFindOwnership(ownership, expected.kind, expected.id)
		if !ok || record.Name != expected.name || record.OwnerUID != expected.owner {
			t.Errorf("ownership %s/%s = %+v, %v", expected.kind, expected.id, record, ok)
		}
	}
	if _, ok := repairFindOwnership(ownership, "network", "ffffffffff"); ok {
		t.Fatal("orphan network ownership kept")
	}
	if _, ok := repairFindOwnership(ownership, "volume", "3333333333"); ok {
		t.Fatal("orphan volume ownership kept")
	}
	leases, err := f.state.LoadLeases()
	if err != nil {
		t.Fatal(err)
	}
	if len(leases.Addresses) != 4 {
		t.Fatalf("leases after repair = %+v", leases.Addresses)
	}
	for _, expected := range []AddressLease{
		repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
		repairLease("1234567890", "10.60.0.9", "jail", "aaaaaaaaaa", 1000),
		repairLease("abcdef0123", "10.50.0.7", "jail", "aaaaaaaaaa", 1000),
		repairLease("7777777777", "10.70.0.2", "membership", "d1d2c3d4e5", 1000),
	} {
		found := false
		for _, lease := range leases.Addresses {
			if lease == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("lease missing %+v in %+v", expected, leases.Addresses)
		}
	}
	if !repairHas(f.datasets.destroyed, "zroot/harry/volumes/bad_name") ||
		!repairHas(f.datasets.destroyed, "zroot/harry/volumes/orphan") ||
		!repairHas(f.datasets.destroyed, "zroot/harry/uncommitted") ||
		repairHas(f.datasets.destroyed, "zroot/harry/volumes/keep") ||
		!repairHas(f.datasets.destroyedSnapshots, "zroot/harry@layer") ||
		!repairHas(f.datasets.ensured, "zroot/missing") {
		t.Fatalf("datasets applied destroyed=%v snapshots=%v ensured=%v",
			f.datasets.destroyed, f.datasets.destroyedSnapshots, f.datasets.ensured)
	}
	entries, err := os.ReadDir(filepath.Join(f.stateDir, JournalsDirName))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			t.Fatalf("journal after repair = %s", entry.Name())
		}
	}
	if len(report.Changes) == 0 {
		t.Fatal("repair report missing changes")
	}
	f.repair.confirmer = &bootstrapConfirmer{terminal: false}
	report, err = f.repair.Run(ctx, RepairOptions{})
	if err != nil || len(report.Changes) != 0 {
		t.Fatalf("second repair = %+v, %v", report, err)
	}
	if !repairContains(report.Warnings, "conflicts with an existing lease") ||
		!repairContains(report.Warnings, "does not match network state") {
		t.Fatalf("second repair warnings = %v", report.Warnings)
	}
	if !repairHas(report.Checks, "managed dataset: zroot/missing") {
		t.Fatalf("second repair checks = %v", report.Checks)
	}
}

func TestRepairMultipleMembershipOrdering(t *testing.T) {
	f := newRepairFixture(t)
	f.datasets.datasets = []string{"zroot/harry"}
	network := vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge, Subnet: "10.50.0.0/24",
		Gateway: "10.50.0.1", Bridge: "harryabcdef01", OwnerUID: 1000, CreatedAt: repairTime(),
		Memberships: []vnet.NetworkMembership{
			{
				ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "aaaaaaaaaa", OwnerUID: 1000,
				IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
				State: vnet.MembershipActive, CreatedAt: repairTime(),
			},
			{
				ID: "a1a2c3d4e5", NetworkID: "abcdef0123", JailID: "bbbbbbbbbb", OwnerUID: 1000,
				IPAddress: "10.50.0.3", EpairHost: "hva1a2c3d4a", EpairJail: "hva1a2c3d4b",
				State: vnet.MembershipActive, CreatedAt: repairTime(),
			},
		},
	}
	if err := f.state.SaveNetworks(NetworksFile{Networks: []vnet.NetworkRecord{network}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveOwnership(OwnershipFile{Records: []OwnershipRecord{
		repairOwnership("network", "abcdef0123", "app", 1000),
		repairOwnership("membership", "b1b2c3d4e5", "app/one", 1000),
		repairOwnership("membership", "a1a2c3d4e5", "app/two", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveLeases(LeasesFile{Addresses: []AddressLease{
		repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
		repairLease("abcdef0123", "10.50.0.3", "membership", "a1a2c3d4e5", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	f.host.interfaces = []string{network.Bridge}
	plan, err := buildRepairPlan(context.Background(), f.state, f.policy, f.datasets, f.host)
	if err != nil || len(plan.changes) != 0 {
		t.Fatalf("ordered plan = %+v, %v", plan, err)
	}
}
