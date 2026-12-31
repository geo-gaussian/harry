package helper

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/vnet"
)

func TestParseOwnershipTransfer(t *testing.T) {
	const imageID = "demo:latest@sha256:" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	valid := map[string]OwnershipTransfer{
		"jail:aaaaaaaaaa=2000":       {Kind: "jail", ID: "aaaaaaaaaa", OwnerUID: 2000},
		"network:abcdef0123=0":       {Kind: "network", ID: "abcdef0123", OwnerUID: 0},
		"image:" + imageID + "=1000": {Kind: "image", ID: imageID, OwnerUID: 1000},
	}
	for value, want := range valid {
		got, err := ParseOwnershipTransfer(value)
		if err != nil || got != want {
			t.Errorf("ParseOwnershipTransfer(%q) = %+v, %v; want %+v", value, got, err, want)
		}
	}
	for _, value := range []string{
		"", "jail:aaaaaaaaaa", "jail:aaaaaaaaaa=", "=2000", "jail=2000",
		"bogus:aaaaaaaaaa=2000", "jail:bad=2000", "jail:aaaaaaaaaa=+2",
		"jail:aaaaaaaaaa=4294967296", "jail:aaaaaaaaaa= ", "jail:aaaaaaaaaa=abc",
		" jail:aaaaaaaaaa=1", "jail:aaaaaaaaaa =1",
	} {
		if _, err := ParseOwnershipTransfer(value); !errors.Is(err, ErrRepairInvalidTransfer) {
			t.Errorf("ParseOwnershipTransfer(%q) error = %v", value, err)
		}
	}
}

func repairTransferFixture(t *testing.T) *repairFixture {
	t.Helper()
	f := newRepairFixture(t)
	network := vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1",
		Bridge: "harryabcdef01", OwnerUID: 1000, CreatedAt: repairTime(),
		Memberships: []vnet.NetworkMembership{{
			ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "aaaaaaaaaa",
			OwnerUID: 1000, IPAddress: "10.50.0.2",
			EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
			State: vnet.MembershipActive, CreatedAt: repairTime(),
		}},
	}
	if err := f.state.SaveNetworks(NetworksFile{Networks: []vnet.NetworkRecord{network}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveOwnership(OwnershipFile{Records: []OwnershipRecord{
		repairOwnership("network", "abcdef0123", "app", 1000),
		repairOwnership("membership", "b1b2c3d4e5", "app/web", 1000),
		repairOwnership("jail", "dddddddddd", "web", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveLeases(LeasesFile{Addresses: []AddressLease{
		repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
		repairLease("abcdef0123", "10.50.0.3", "membership", "other", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRepairOwnershipTransfersAndAudit(t *testing.T) {
	ctx := context.Background()
	f := repairTransferFixture(t)
	transfers := []OwnershipTransfer{
		{Kind: "network", ID: "abcdef0123", OwnerUID: 2000},
		{Kind: "membership", ID: "b1b2c3d4e5", OwnerUID: 3000},
		{Kind: "jail", ID: "dddddddddd", OwnerUID: 3000},
	}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true, Transfers: transfers})
	if err != nil {
		t.Fatalf("dry-run transfer repair: %v", err)
	}
	for _, want := range []string{
		"transfer network ownership abcdef0123 (app) from 1000 to 2000",
		"transfer membership ownership b1b2c3d4e5 (app/web) from 1000 to 3000",
		"transfer jail ownership dddddddddd (web) from 1000 to 3000",
	} {
		if !repairHas(report.Changes, want) {
			t.Errorf("report changes missing %q: %v", want, report.Changes)
		}
	}
	if _, err := os.Stat(f.state.auditLog); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote audit log: %v", err)
	}
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true, Transfers: transfers})
	if err != nil {
		t.Fatalf("transfer repair: %v", err)
	}
	for _, transfer := range transfers {
		if !repairContains(report.Changes, "transfer "+transfer.Kind+" ownership "+transfer.ID) {
			t.Errorf("apply changes missing %s/%s: %v", transfer.Kind, transfer.ID, report.Changes)
		}
	}
	ownership, err := f.state.LoadOwnership()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		kind, id string
		owner    uint32
	}{
		{"network", "abcdef0123", 2000},
		{"membership", "b1b2c3d4e5", 3000},
		{"jail", "dddddddddd", 3000},
	} {
		record, ok := repairFindOwnership(ownership, want.kind, want.id)
		if !ok || record.OwnerUID != want.owner {
			t.Errorf("ownership %s/%s = %+v, %v", want.kind, want.id, record, ok)
		}
	}
	networks, err := f.state.LoadNetworks()
	if err != nil || networks.Networks[0].OwnerUID != 2000 ||
		networks.Networks[0].Memberships[0].OwnerUID != 3000 {
		t.Fatalf("networks after transfer = %+v, %v", networks, err)
	}
	leases, err := f.state.LoadLeases()
	if err != nil || len(leases.Addresses) != 1 || leases.Addresses[0].OwnerUID != 3000 {
		t.Fatalf("leases after transfer = %+v, %v", leases, err)
	}
	audit, err := os.ReadFile(f.state.auditLog)
	if err != nil {
		t.Fatal(err)
	}
	text := string(audit)
	for _, want := range []string{
		`"operation":"helper.repair"`, `"outcome":"success"`,
		"transfer network ownership from 1000 to 2000",
		"transfer membership ownership from 1000 to 3000",
		"transfer jail ownership from 1000 to 3000",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("audit missing %q:\n%s", want, text)
		}
	}
	report, err = f.repair.Run(ctx, RepairOptions{Yes: true, Transfers: transfers})
	if err != nil || len(report.Changes) != 0 {
		t.Fatalf("repeated transfer = %+v, %v", report, err)
	}
}

func TestRepairTransferErrorsAndStateFailures(t *testing.T) {
	ctx := context.Background()
	f := repairTransferFixture(t)
	_, err := f.repair.Run(ctx, RepairOptions{DryRun: true, Transfers: []OwnershipTransfer{
		{Kind: "network", ID: "abcdef0123", OwnerUID: 2000},
		{Kind: "network", ID: "abcdef0123", OwnerUID: 3000},
	}})
	if !errors.Is(err, ErrRepairInvalidTransfer) {
		t.Fatalf("duplicate transfer error = %v", err)
	}
	_, err = f.repair.Run(ctx, RepairOptions{DryRun: true, Transfers: []OwnershipTransfer{
		{Kind: "jail", ID: "3333333333", OwnerUID: 2000},
	}})
	if !errors.Is(err, ErrRepairInvalidTransfer) || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("missing ownership transfer error = %v", err)
	}
	if err := applyRepairPlan(ctx, f.state, repairPlan{
		networksChanged: true, networks: NetworksFile{Networks: []vnet.NetworkRecord{{}}},
	}, f.datasets); err == nil || !strings.Contains(err.Error(), "saving networks") {
		t.Fatalf("network save error = %v", err)
	}
	if err := os.Mkdir(f.state.auditLog, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := applyRepairPlan(ctx, f.state, repairPlan{audit: []AuditRecord{{
		RequestID: "helper-repair", Operation: "helper.repair", Outcome: AuditOutcomeSuccess,
	}}}, f.datasets); err == nil || !strings.Contains(err.Error(), "writing repair audit") {
		t.Fatalf("audit failure = %v", err)
	}
}
