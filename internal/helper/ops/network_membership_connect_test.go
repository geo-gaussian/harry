// cspell:ignore hvabcdef hvcdefgh iv

package ops

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type fakeMembershipBackend struct {
	attachErr, detachErr error
	attaches, detaches   []vnet.NetworkMembership
	onAttach, onDetach   func()
}

func (f *fakeMembershipBackend) Create(context.Context, vnet.NetworkRecord, *helper.Policy) error {
	return nil
}

func (f *fakeMembershipBackend) Remove(context.Context, vnet.NetworkRecord, *helper.Policy) error {
	return nil
}

func (f *fakeMembershipBackend) Attach(
	_ context.Context, _ vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	f.attaches = append(f.attaches, membership)
	if f.onAttach != nil {
		f.onAttach()
	}
	return f.attachErr
}

func (f *fakeMembershipBackend) Detach(
	_ context.Context, _ vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	f.detaches = append(f.detaches, membership)
	if f.onDetach != nil {
		f.onDetach()
	}
	return f.detachErr
}

func membershipNetwork() vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1",
		Bridge: "harryabcdef01", OwnerUID: 1000, CreatedAt: fixedOpsTime(),
	}
}

func membershipRecord(kind, id, name string, owner uint32) helper.OwnershipRecord {
	return helper.OwnershipRecord{
		ID: id, Kind: kind, Name: name, OwnerUID: owner, State: "active",
		CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
	}
}

func membershipOwnership(records ...helper.OwnershipRecord) helper.OwnershipFile {
	return helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records:       append([]helper.OwnershipRecord{}, records...),
	}
}

func membershipFixtureWith(
	t *testing.T, backend networkBackend, network vnet.NetworkRecord, ownership helper.OwnershipFile,
) (*Registry, *Framework, string) {
	t.Helper()
	registry, framework, dir := networkOpsFixture(t, backend)
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{network},
	}); err != nil {
		t.Fatal(err)
	}
	if err := framework.State().SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	return registry, framework, dir
}

func membershipFixture(t *testing.T, backend networkBackend) (*Registry, *Framework, string) {
	t.Helper()
	return membershipFixtureWith(t, backend, membershipNetwork(), membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	))
}

func TestNetworkConnectAutoAndStaticMembership(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, dir := membershipFixture(t, backend)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	result, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"})
	if err != nil {
		t.Fatalf("connect auto error: %v", err)
	}
	membership := result.(helper.NetworkMembershipResult).Membership
	if membership.ID != "b1b2c3d4e5" || membership.NetworkID != "abcdef0123" ||
		membership.JailID != "aaaaaaaaaa" || membership.OwnerUID != 1000 ||
		membership.IPAddress != "10.50.0.2" || membership.EpairHost != "hvb1b2c3d4a" ||
		membership.EpairJail != "hvb1b2c3d4b" || membership.State != vnet.MembershipActive {
		t.Fatalf("membership = %+v", membership)
	}
	if len(backend.attaches) != 1 || len(backend.detaches) != 0 {
		t.Fatalf("backend attach=%v detach=%v", backend.attaches, backend.detaches)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, helper.JournalsDirName)); err != nil || len(entries) != 0 {
		t.Fatalf("journals after connect = %v, %v", entries, err)
	}
	networks, err := framework.State().LoadNetworks()
	if err != nil || len(networks.Networks) != 1 || len(networks.Networks[0].Memberships) != 1 {
		t.Fatalf("networks = %+v, %v", networks, err)
	}
	leases, err := framework.State().LoadLeases()
	if err != nil || len(leases.Addresses) != 1 || leases.Addresses[0].Address != "10.50.0.2" ||
		leases.Addresses[0].PrefixLen != 24 || leases.Addresses[0].ResourceKind != "membership" ||
		leases.Addresses[0].ResourceID != "b1b2c3d4e5" || leases.Addresses[0].OwnerUID != 1000 {
		t.Fatalf("leases = %+v, %v", leases, err)
	}
	ownership, err := framework.State().LoadOwnership()
	if err != nil || len(ownership.Records) != 3 {
		t.Fatalf("ownership = %+v, %v", ownership, err)
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("duplicate connect = %v", err)
	}
	extraOwnership := membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
		membershipRecord("jail", "bbbbbbbbbb", "db", 1000),
	)
	backend = &fakeMembershipBackend{}
	registry, framework, _ = membershipFixtureWith(t, backend, membershipNetwork(), extraOwnership)
	setNetworkIDs(framework, "c1c2c3d4e5", "2222222222")
	result, err = networkDispatch(t, registry, ctx, 1000, "network.connect", helper.NetworkConnectParams{
		Network: "abcdef0123", Jail: "db", IPAddress: "10.50.0.20", Aliases: []string{"db", "pg"},
	})
	if err != nil {
		t.Fatalf("connect static error: %v", err)
	}
	static := result.(helper.NetworkMembershipResult).Membership
	if static.IPAddress != "10.50.0.20" || len(static.Aliases) != 2 || static.EpairHost != "hvc1c2c3d4a" {
		t.Fatalf("static membership = %+v", static)
	}
}

func TestNetworkConnectValidationErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, _ := membershipFixture(t, backend)
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("network.connect", `{"extra":true}`)); errorDetailCode(t, err) != protocol.CodeUnknownField {
		t.Fatalf("decode error = %v", err)
	}
	for _, params := range []helper.NetworkConnectParams{
		{Network: " app", Jail: "web"}, {Network: "app", Jail: " web"}, {Network: "", Jail: "web"},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", params); errorDetailCode(
			t, err) != protocol.CodeInvalidArgument {
			t.Fatalf("invalid ref error = %v", err)
		}
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "missing"}); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("missing jail = %v", err)
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "missing", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("missing network = %v", err)
	}
	foreignJail := membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 2000),
	)
	fjRegistry, _, _ := membershipFixtureWith(t, backend, membershipNetwork(), foreignJail)
	if _, err := networkDispatch(t, fjRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotOwner {
		t.Fatalf("foreign jail = %v", err)
	}
	foreignNetwork := membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 2000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	)
	fnRegistry, _, _ := membershipFixtureWith(t, backend, membershipNetwork(), foreignNetwork)
	if _, err := networkDispatch(t, fnRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotOwner {
		t.Fatalf("foreign network = %v", err)
	}
	mismatch := membershipNetwork()
	mismatch.OwnerUID = 2000
	mmRegistry, _, _ := membershipFixtureWith(t, backend, mismatch, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	))
	if _, err := networkDispatch(t, mmRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotOwner {
		t.Fatalf("mismatched network owner = %v", err)
	}
	incRegistry, incFramework, _ := networkOpsFixture(t, backend)
	if err := incFramework.State().SaveOwnership(membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	)); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, incRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeInternal {
		t.Fatalf("inconsistent network = %v", err)
	}
	if err := framework.UpdateLeases(ctx, func(*helper.LeasesFile) error { return nil }); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		run  func() error
	}{
		{"corrupt ownership", func() error {
			r, _, dir := membershipFixture(t, backend)
			if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := networkDispatch(t, r, ctx, 1000, "network.connect",
				helper.NetworkConnectParams{Network: "app", Jail: "web"})
			return err
		}},
		{"corrupt networks", func() error {
			r, fw, dir := membershipFixture(t, backend)
			if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = fw
			_, err := networkDispatch(t, r, ctx, 1000, "network.connect",
				helper.NetworkConnectParams{Network: "app", Jail: "web"})
			return err
		}},
		{"corrupt leases", func() error {
			r, fw, dir := membershipFixture(t, backend)
			if err := os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = fw
			_, err := networkDispatch(t, r, ctx, 1000, "network.connect",
				helper.NetworkConnectParams{Network: "app", Jail: "web"})
			return err
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.run(); err == nil {
				t.Fatal("connect ignored state corruption")
			}
		})
	}
}

func TestNetworkConnectMembershipAndRollbackErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, _ := membershipFixture(t, backend)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	for _, params := range []helper.NetworkConnectParams{
		{Network: "app", Jail: "web", IPAddress: "bad"},
		{Network: "app", Jail: "web", IPAddress: "10.50.0.1"},
		{Network: "app", Jail: "web", IPAddress: "10.50.0.20", Aliases: []string{"bad alias"}},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", params); err == nil {
			t.Fatalf("connect accepted invalid membership %+v", params)
		}
	}
	setNetworkIDs(framework, "c1c2c3d4e5")
	framework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect ignored id failure")
	}
	exhausted := membershipNetwork()
	exhausted.Subnet, exhausted.Gateway = "10.50.0.0/30", "10.50.0.1"
	exRegistry, exFramework, _ := membershipFixtureWith(t, backend, exhausted, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	))
	if err := exFramework.State().SaveLeases(helper.LeasesFile{Addresses: []helper.AddressLease{{
		NetworkID: "abcdef0123", Address: "10.50.0.2", PrefixLen: 30, OwnerUID: 2000,
		ResourceKind: "membership", ResourceID: "dddddddddd", AllocatedAt: fixedOpsTime(),
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, exRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("exhausted connect = %v", err)
	}
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	nowCalls := 0
	framework.now = func() time.Time {
		nowCalls++
		if nowCalls == 1 {
			return fixedOpsTime()
		}
		return time.Time{}
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect ignored ownership time error")
	}
	framework.now = func() time.Time { return fixedOpsTime() }
	callCount := 0
	framework.newID = func() (string, error) {
		callCount++
		if callCount == 1 {
			return "e1e2e3e4e5", nil
		}
		return "", errors.New("journal id")
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect ignored journal id error")
	}
	backend = &fakeMembershipBackend{attachErr: errors.New("attach")}
	registry, framework, _ = membershipFixture(t, backend)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect ignored attach error")
	}
	if len(backend.detaches) != 0 {
		t.Fatal("attach failure triggered detach")
	}
	for _, testCase := range []struct {
		name   string
		file   string
		attach int
	}{
		{"leases rollback", helper.LeasesFileName, 1},
		{"networks rollback", helper.NetworksFileName, 1},
		{"ownership rollback", helper.OwnershipFileName, 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			backend := &fakeMembershipBackend{}
			r, fw, dir := membershipFixture(t, backend)
			setNetworkIDs(fw, "b1b2c3d4e5", "1111111111")
			backend.onAttach = func() {
				_ = os.WriteFile(filepath.Join(dir, testCase.file), []byte("{"), 0o600)
			}
			if _, err := networkDispatch(t, r, ctx, 1000, "network.connect",
				helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
				t.Fatal("connect ignored state save error")
			}
			if len(backend.attaches) != testCase.attach || len(backend.detaches) != 1 {
				t.Fatalf("attach=%d detach=%d", len(backend.attaches), len(backend.detaches))
			}
			if testCase.file != helper.NetworksFileName {
				networks, _ := fw.State().LoadNetworks()
				if len(networks.Networks) != 1 || len(networks.Networks[0].Memberships) != 0 {
					t.Fatalf("networks not rolled back: %+v", networks)
				}
			}
			if testCase.file != helper.LeasesFileName {
				leases, _ := fw.State().LoadLeases()
				if len(leases.Addresses) != 0 {
					t.Fatalf("leases not rolled back: %+v", leases)
				}
			}
		})
	}
	duplicateIDNetwork := membershipNetwork()
	duplicateIDNetwork.Memberships = []vnet.NetworkMembership{{
		ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "cccccccccc", OwnerUID: 1000,
		IPAddress: "10.50.0.10", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}}
	dRegistry, dFramework, _ := membershipFixtureWith(t, backend, duplicateIDNetwork, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	))
	setNetworkIDs(dFramework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, dRegistry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect accepted duplicate membership id")
	}
}

func TestNetworkMembershipHelpers(t *testing.T) {
	converted := networkLeases("abcdef0123", []helper.AddressLease{
		{NetworkID: "ffffffffff", Address: "10.60.0.2", PrefixLen: 24},
		{NetworkID: "abcdef0123", Address: "10.50.0.2", PrefixLen: 24},
	})
	if len(converted) != 1 || converted[0].Address != "10.50.0.2" {
		t.Fatalf("networkLeases = %+v", converted)
	}
	network := membershipNetwork()
	membership := vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: network.ID, IPAddress: "10.50.0.2",
		OwnerUID: 1000, CreatedAt: fixedOpsTime(),
	}
	lease := membershipLease(network, membership)
	if lease.NetworkID != network.ID || lease.Address != "10.50.0.2" || lease.PrefixLen != 24 ||
		lease.ResourceKind != "membership" || lease.ResourceID != membership.ID {
		t.Fatalf("membershipLease = %+v", lease)
	}
	if membershipOwnershipName(network, membershipRecord("jail", "aaaaaaaaaa", "web", 1000)) != "app/web" {
		t.Fatal("membershipOwnershipName mismatch")
	}
	sentinels := membershipSentinels(network, membership)
	if len(sentinels.Interfaces) != 2 || len(sentinels.Leases) != 1 {
		t.Fatalf("sentinels = %+v", sentinels)
	}
	if err := replaceNetworkMemberships(&helper.NetworksFile{}, network); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("replace missing = %v", err)
	}
	prefix, _ := netip.ParsePrefix("10.50.0.0/24")
	if !prefix.IsValid() {
		t.Fatal("invalid prefix fixture")
	}
}
