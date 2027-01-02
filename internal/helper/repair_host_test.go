// cspell:ignore harryabcdef harryfedcba hvffffffffa Epairs

package helper

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type repairFakeHost struct {
	interfaces            []string
	anchors               []string
	deletedInterfaces     []string
	deletedAnchors        []string
	ensuredBridges        []string
	ensuredRules          []string
	listInterfacesErr     error
	listAnchorsErr        error
	deleteInterfaceErr    error
	deleteAnchorErr       error
	ensureBridgeErr       error
	ensureNetworkRulesErr error
}

func (f *repairFakeHost) ListInterfaces(context.Context) ([]string, error) {
	if f.listInterfacesErr != nil {
		return nil, f.listInterfacesErr
	}
	return append([]string(nil), f.interfaces...), nil
}

func (f *repairFakeHost) DeleteInterface(_ context.Context, name string) error {
	if f.deleteInterfaceErr != nil {
		return f.deleteInterfaceErr
	}
	f.deletedInterfaces = append(f.deletedInterfaces, name)
	kept := f.interfaces[:0]
	for _, current := range f.interfaces {
		if current != name {
			kept = append(kept, current)
		}
	}
	f.interfaces = kept
	return nil
}

func (f *repairFakeHost) EnsureBridge(_ context.Context, name, gatewayCIDR string) error {
	if f.ensureBridgeErr != nil {
		return f.ensureBridgeErr
	}
	f.ensuredBridges = append(f.ensuredBridges, name+"="+gatewayCIDR)
	found := false
	for _, current := range f.interfaces {
		if current == name {
			found = true
			break
		}
	}
	if !found {
		f.interfaces = append(f.interfaces, name)
	}
	return nil
}

func (f *repairFakeHost) ListAnchors(context.Context) ([]string, error) {
	if f.listAnchorsErr != nil {
		return nil, f.listAnchorsErr
	}
	return append([]string(nil), f.anchors...), nil
}

func (f *repairFakeHost) DeleteAnchor(_ context.Context, anchor string) error {
	if f.deleteAnchorErr != nil {
		return f.deleteAnchorErr
	}
	f.deletedAnchors = append(f.deletedAnchors, anchor)
	kept := f.anchors[:0]
	for _, current := range f.anchors {
		if current != anchor {
			kept = append(kept, current)
		}
	}
	f.anchors = kept
	return nil
}

func (f *repairFakeHost) EnsureNetworkRules(
	_ context.Context, networkID, externalInterface, subnet string,
) error {
	if f.ensureNetworkRulesErr != nil {
		return f.ensureNetworkRulesErr
	}
	f.ensuredRules = append(f.ensuredRules,
		networkID+":"+externalInterface+":"+subnet)
	f.anchors = append(f.anchors, network.DefaultAnchor+"/net-"+networkID)
	return nil
}

func TestRepairHostAdapterInterfacesAndBridges(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	fake := runner.NewFake(
		runner.Response{Stdout: []byte("lo0 em0\nharryabcdef01\n")},
		runner.Response{Err: boom},
		runner.Response{ExitCode: 1, Stderr: []byte("failed")},
	)
	adapter := newRepairHostAdapter(fake)
	interfaces, err := adapter.ListInterfaces(ctx)
	if err != nil || strings.Join(interfaces, ",") != "lo0,em0,harryabcdef01" {
		t.Fatalf("ListInterfaces = %v, %v", interfaces, err)
	}
	if _, err := adapter.ListInterfaces(ctx); !errors.Is(err, boom) {
		t.Fatalf("ListInterfaces runner error = %v", err)
	}
	if _, err := adapter.ListInterfaces(ctx); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("ListInterfaces exit error = %v", err)
	}
	if err := adapter.DeleteInterface(ctx, "harryabcdef01"); err != nil {
		t.Fatalf("DeleteInterface = %v", err)
	}
	failing := newRepairHostAdapter(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("busy")}))
	if err := failing.DeleteInterface(ctx, "harryabcdef01"); err == nil {
		t.Fatal("DeleteInterface error ignored")
	}
	missing := newRepairHostAdapter(runner.NewFake(
		runner.Response{ExitCode: 1, Stderr: []byte("does not exist")},
		runner.Response{Stdout: []byte("harryabcdef01\n")},
		runner.Response{},
		runner.Response{},
	))
	if err := missing.EnsureBridge(ctx, "harryabcdef01", "10.50.0.1/24"); err != nil {
		t.Fatalf("EnsureBridge = %v", err)
	}
	if err := missing.EnsureBridge(ctx, "harryabcdef01", "bad"); err == nil {
		t.Fatal("EnsureBridge invalid gateway accepted")
	}
	failedBridge := newRepairHostAdapter(runner.NewFake(runner.Response{Err: boom}))
	if err := failedBridge.EnsureBridge(ctx, "harryabcdef01", "10.50.0.1/24"); !errors.Is(err, boom) {
		t.Fatalf("EnsureBridge runner error = %v", err)
	}
}

func TestRepairHostAdapterAnchorsAndRules(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	adapter := newRepairHostAdapter(runner.NewFake(
		runner.Response{Stdout: []byte("harry/net-abcdef0123\nharry/aaaaaaaaaa\n" +
			"harry/test/e2e-fixture\nharry/net-bad\nharry/bad\nother/anchor\n\n")},
		runner.Response{ExitCode: 1, Stderr: []byte("pf not enabled")},
		runner.Response{ExitCode: 1, Stderr: []byte("no such anchor")},
		runner.Response{Err: boom},
		runner.Response{ExitCode: 1, Stderr: []byte("failed")},
	))
	anchors, err := adapter.ListAnchors(ctx)
	if err != nil || strings.Join(anchors, ",") != "harry/net-abcdef0123,harry/aaaaaaaaaa" {
		t.Fatalf("ListAnchors = %v, %v", anchors, err)
	}
	for index := 0; index < 2; index++ {
		if anchors, err := adapter.ListAnchors(ctx); err != nil || len(anchors) != 0 {
			t.Fatalf("ListAnchors tolerant case %d = %v, %v", index, anchors, err)
		}
	}
	if _, err := adapter.ListAnchors(ctx); !errors.Is(err, boom) {
		t.Fatalf("ListAnchors runner error = %v", err)
	}
	if _, err := adapter.ListAnchors(ctx); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("ListAnchors exit error = %v", err)
	}
	remove := newRepairHostAdapter(runner.NewFake(runner.Response{}, runner.Response{}, runner.Response{}))
	if err := remove.DeleteAnchor(ctx, "harry/net-abcdef0123"); err != nil {
		t.Fatalf("DeleteAnchor network = %v", err)
	}
	if err := remove.DeleteAnchor(ctx, "harry/aaaaaaaaaa"); err != nil {
		t.Fatalf("DeleteAnchor jail = %v", err)
	}
	if err := remove.DeleteAnchor(ctx, "other/anchor"); err == nil {
		t.Fatal("DeleteAnchor accepted unsupported anchor")
	}
	badID := newRepairHostAdapter(runner.NewFake())
	if err := badID.DeleteAnchor(ctx, "harry/net-bad"); err == nil {
		t.Fatal("DeleteAnchor accepted invalid network id")
	}
	if err := badID.DeleteAnchor(ctx, "harry/bad"); err == nil {
		t.Fatal("DeleteAnchor accepted invalid jail id")
	}
	rules := newRepairHostAdapter(runner.NewFake(runner.Response{}))
	if err := rules.EnsureNetworkRules(ctx, "abcdef0123", "em0", "10.50.0.0/24"); err != nil {
		t.Fatalf("EnsureNetworkRules = %v", err)
	}
	if err := rules.EnsureNetworkRules(ctx, "abcdef0123", "em0", "bad"); err == nil {
		t.Fatal("EnsureNetworkRules accepted invalid subnet")
	}
}

func TestRepairHostReconciliationPlanAndApply(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.datasets.datasets = []string{"zroot/harry"}
	f.policy.Managed.PublishedInterfaces = []string{"em0"}
	external := vnet.NetworkRecord{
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
	internal := vnet.NetworkRecord{
		ID: "1234567890", Name: "db", Driver: vnet.DriverBridge,
		Subnet: "10.60.0.0/24", Gateway: "10.60.0.1",
		Bridge: "harry12345678", Internal: true, OwnerUID: 1000, CreatedAt: repairTime(),
	}
	missingAnchor := vnet.NetworkRecord{
		ID: "2222222222", Name: "cache", Driver: vnet.DriverBridge,
		Subnet: "10.70.0.0/24", Gateway: "10.70.0.1",
		Bridge: "harry22222222", OwnerUID: 1000, CreatedAt: repairTime(),
	}
	if err := f.state.SaveNetworks(NetworksFile{Networks: []vnet.NetworkRecord{
		external, internal, missingAnchor,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveOwnership(OwnershipFile{Records: []OwnershipRecord{
		repairOwnership("network", "abcdef0123", "app", 1000),
		repairOwnership("network", "1234567890", "db", 1000),
		repairOwnership("network", "2222222222", "cache", 1000),
		repairOwnership("membership", "b1b2c3d4e5", "app/web", 1000),
		repairOwnership("jail", "aaaaaaaaaa", "web", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveLeases(LeasesFile{Addresses: []AddressLease{
		repairLease("abcdef0123", "10.50.0.2", "membership", "b1b2c3d4e5", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	f.host.interfaces = []string{
		"lo0", "harryabcdef01", "harry22222222", "harryfedcba98", "hvffffffffa",
		"hvb1b2c3d4a", "hvb1b2c3d4b",
	}
	f.host.anchors = []string{
		"harry/net-abcdef0123", "harry/aaaaaaaaaa", "harry/bbbbbbbbbb",
		"harry/net-ffffffffff", "other/anchor",
	}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run host repair: %v", err)
	}
	for _, want := range []string{
		"create bridge harry12345678",
		"ensure pf anchor harry/net-2222222222",
		"remove orphan bridge harryfedcba98",
		"remove orphan interface hvffffffffa",
		"remove orphan pf anchor harry/bbbbbbbbbb",
		"remove orphan pf anchor harry/net-ffffffffff",
	} {
		if !repairHas(report.Changes, want) {
			t.Errorf("changes missing %q: %v", want, report.Changes)
		}
	}
	for _, want := range []string{
		"bridge: harryabcdef01", "bridge: harry22222222",
		"pf anchor: harry/net-abcdef0123", "pf redirect anchor: harry/aaaaaaaaaa",
	} {
		if !repairHas(report.Checks, want) {
			t.Errorf("checks missing %q: %v", want, report.Checks)
		}
	}
	if len(f.host.deletedInterfaces) != 0 || len(f.host.deletedAnchors) != 0 ||
		len(f.host.ensuredBridges) != 0 || len(f.host.ensuredRules) != 0 {
		t.Fatalf("dry-run mutated host: %+v", f.host)
	}
	if _, err := f.repair.Run(ctx, RepairOptions{Yes: true}); err != nil {
		t.Fatalf("host repair: %v", err)
	}
	if len(f.host.ensuredBridges) != 1 || f.host.ensuredBridges[0] != "harry12345678=10.60.0.1/24" ||
		len(f.host.ensuredRules) != 1 || f.host.ensuredRules[0] != "2222222222:em0:10.70.0.0/24" ||
		len(f.host.deletedInterfaces) != 2 || len(f.host.deletedAnchors) != 2 {
		t.Fatalf("host mutations = %+v", f.host)
	}
	report, err = f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil || len(report.Changes) != 0 {
		t.Fatalf("second host repair = %+v, %v", report, err)
	}
}

func TestRepairHostPlanWarningsAndErrors(t *testing.T) {
	ctx := context.Background()
	f := newRepairFixture(t)
	f.datasets.datasets = []string{"zroot/harry"}
	networkRecord := vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1",
		Bridge: "harryabcdef01", OwnerUID: 1000, CreatedAt: repairTime(),
	}
	if err := f.state.SaveNetworks(NetworksFile{Networks: []vnet.NetworkRecord{networkRecord}}); err != nil {
		t.Fatal(err)
	}
	if err := f.state.SaveOwnership(OwnershipFile{Records: []OwnershipRecord{
		repairOwnership("network", "abcdef0123", "app", 1000),
	}}); err != nil {
		t.Fatal(err)
	}
	f.host.interfaces = []string{"harryabcdef01"}
	report, err := f.repair.Run(ctx, RepairOptions{DryRun: true})
	if err != nil || !repairContains(report.Warnings, "no published interface") {
		t.Fatalf("missing published interface = %+v, %v", report, err)
	}
	boom := errors.New("boom")
	f = newRepairFixture(t)
	f.host.listInterfacesErr = boom
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); !errors.Is(err, boom) {
		t.Fatalf("list interfaces error = %v", err)
	}
	f = newRepairFixture(t)
	f.host.listAnchorsErr = boom
	if _, err := f.repair.Run(ctx, RepairOptions{DryRun: true}); !errors.Is(err, boom) {
		t.Fatalf("list anchors error = %v", err)
	}
	invalid := &repairPlan{networks: NetworksFile{Networks: []vnet.NetworkRecord{{
		ID: "abcdef0123", Name: "app", Bridge: "harryabcdef01", Subnet: "bad", Gateway: "10.50.0.1",
	}}}}
	if err := planHostResources(ctx, f.policy, invalid, &repairFakeHost{}); err == nil ||
		!strings.Contains(err.Error(), "invalid") {
		t.Fatalf("invalid network plan error = %v", err)
	}
	badGateway := &repairPlan{networks: NetworksFile{Networks: []vnet.NetworkRecord{{
		ID: "abcdef0123", Name: "app", Bridge: "harryabcdef01",
		Subnet: "10.50.0.0/24", Gateway: "bad",
	}}}}
	if err := planHostResources(ctx, f.policy, badGateway, &repairFakeHost{}); err == nil {
		t.Fatal("invalid gateway accepted")
	}
	plan := repairPlan{host: f.host, createBridges: []repairBridgePlan{{
		name: "harryabcdef01", gatewayCIDR: "10.50.0.1/24",
	}}}
	f.host.ensureBridgeErr = boom
	if err := applyRepairHost(ctx, plan); !errors.Is(err, boom) {
		t.Fatalf("apply bridge error = %v", err)
	}
	if err := applyRepairPlan(ctx, f.state, plan, f.datasets); !errors.Is(err, boom) {
		t.Fatalf("repair plan host error = %v", err)
	}
	plan = repairPlan{host: f.host, ensureNetworkRules: []repairNetworkRulesPlan{{
		networkID: "abcdef0123", externalInterface: "em0", subnet: "10.50.0.0/24",
	}}}
	f.host.ensureNetworkRulesErr = boom
	if err := applyRepairHost(ctx, plan); !errors.Is(err, boom) {
		t.Fatalf("apply rules error = %v", err)
	}
	plan = repairPlan{host: f.host, destroyInterfaces: []string{"hvffffffffa"}}
	f.host.deleteInterfaceErr = boom
	if err := applyRepairHost(ctx, plan); !errors.Is(err, boom) {
		t.Fatalf("apply interface error = %v", err)
	}
	plan = repairPlan{host: f.host, destroyAnchors: []string{"harry/bbbbbbbbbb"}}
	f.host.deleteAnchorErr = boom
	if err := applyRepairHost(ctx, plan); !errors.Is(err, boom) {
		t.Fatalf("apply anchor error = %v", err)
	}
	if err := applyRepairHost(ctx, repairPlan{}); err != nil {
		t.Fatalf("nil host apply = %v", err)
	}
}
