// cspell:ignore hvb1b2c3d4a hvb1b2c3d4b

package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func disconnectMembership(owner uint32) vnet.NetworkMembership {
	return vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "aaaaaaaaaa", OwnerUID: owner,
		IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}
}

func disconnectFixture(
	t *testing.T, backend networkBackend,
) (*Registry, *Framework, string) {
	t.Helper()
	network := membershipNetwork()
	network.Memberships = []vnet.NetworkMembership{disconnectMembership(1000)}
	registry, framework, dir := membershipFixtureWith(t, backend, network, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
		membershipRecord("membership", "b1b2c3d4e5", "app/web", 1000),
	))
	if err := framework.State().SaveLeases(helper.LeasesFile{
		Addresses: []helper.AddressLease{{
			NetworkID: "abcdef0123", Address: "10.50.0.2", PrefixLen: 24, OwnerUID: 1000,
			ResourceKind: "membership", ResourceID: "b1b2c3d4e5", AllocatedAt: fixedOpsTime(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	return registry, framework, dir
}

func TestNetworkDisconnectSuccessAndForce(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, dir := disconnectFixture(t, backend)
	setNetworkIDs(framework, "3333333333")
	result, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"})
	if err != nil {
		t.Fatalf("disconnect error: %v", err)
	}
	if result.(helper.NetworkMembershipResult).Membership.ID != "b1b2c3d4e5" ||
		len(result.(helper.NetworkMembershipResult).Network.Memberships) != 0 {
		t.Fatalf("disconnect result = %+v", result)
	}
	if len(backend.detaches) != 1 || len(backend.attaches) != 0 {
		t.Fatalf("backend attach=%v detach=%v", backend.attaches, backend.detaches)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, helper.JournalsDirName)); err != nil || len(entries) != 0 {
		t.Fatalf("journals = %v, %v", entries, err)
	}
	networks, err := framework.State().LoadNetworks()
	if err != nil || len(networks.Networks[0].Memberships) != 0 {
		t.Fatalf("networks = %+v, %v", networks, err)
	}
	leases, err := framework.State().LoadLeases()
	if err != nil || len(leases.Addresses) != 0 {
		t.Fatalf("leases = %+v, %v", leases, err)
	}
	ownership, err := framework.State().LoadOwnership()
	if err != nil || len(ownership.Records) != 2 {
		t.Fatalf("ownership = %+v, %v", ownership, err)
	}
	forceBackend := &fakeMembershipBackend{}
	forceRegistry, _, _ := membershipFixture(t, forceBackend)
	forceResult, err := networkDispatch(t, forceRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web", Force: true})
	if err != nil || forceResult.(helper.NetworkMembershipResult).Membership.ID != "" ||
		len(forceBackend.detaches) != 0 {
		t.Fatalf("force disconnect = %+v, %v detach=%v", forceResult, err, forceBackend.detaches)
	}
}

func TestNetworkDisconnectErrorsAndRollback(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, _ := disconnectFixture(t, backend)
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("network.disconnect", `{"extra":true}`)); errorDetailCode(
		t, err) != protocol.CodeUnknownField {
		t.Fatalf("decode error = %v", err)
	}
	for _, params := range []helper.NetworkDisconnectParams{
		{Network: " app", Jail: "web"}, {Network: "app", Jail: ""},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect", params); errorDetailCode(
			t, err) != protocol.CodeInvalidArgument {
			t.Fatalf("invalid ref = %v", err)
		}
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "missing"}); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("missing jail = %v", err)
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "missing", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("missing network = %v", err)
	}
	corruptRegistry, _, corruptDir := disconnectFixture(t, backend)
	if err := os.WriteFile(filepath.Join(corruptDir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, corruptRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored corrupt ownership")
	}
	absentRegistry, _, _ := membershipFixture(t, backend)
	if _, err := networkDispatch(t, absentRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("absent membership = %v", err)
	}
	foreignNetwork := membershipNetwork()
	foreignNetwork.Memberships = []vnet.NetworkMembership{disconnectMembership(2000)}
	foreignRegistry, _, _ := membershipFixtureWith(t, backend, foreignNetwork, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
		membershipRecord("membership", "b1b2c3d4e5", "app/web", 1000),
	))
	if _, err := networkDispatch(t, foreignRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeNotOwner {
		t.Fatalf("foreign membership = %v", err)
	}
	inconsistent := membershipNetwork()
	inconsistent.Memberships = []vnet.NetworkMembership{disconnectMembership(1000)}
	inconsistentRegistry, _, _ := membershipFixtureWith(t, backend, inconsistent, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	))
	if _, err := networkDispatch(t, inconsistentRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); errorDetailCode(
		t, err) != protocol.CodeInternal {
		t.Fatalf("inconsistent membership = %v", err)
	}
	journalRegistry, journalFramework, _ := disconnectFixture(t, backend)
	journalFramework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := networkDispatch(t, journalRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored journal error")
	}
	detachBackend := &fakeMembershipBackend{detachErr: errors.New("detach")}
	detachRegistry, detachFramework, _ := disconnectFixture(t, detachBackend)
	if _, err := networkDispatch(t, detachRegistry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored detach error")
	}
	detachNetworks, _ := detachFramework.State().LoadNetworks()
	if len(detachNetworks.Networks[0].Memberships) != 1 || len(detachBackend.attaches) != 0 {
		t.Fatalf("detach error mutated state: %+v", detachNetworks)
	}
	for _, testCase := range []struct {
		name string
		file string
	}{
		{"leases rollback", helper.LeasesFileName},
		{"networks rollback", helper.NetworksFileName},
		{"ownership rollback", helper.OwnershipFileName},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rbBackend := &fakeMembershipBackend{}
			rbRegistry, rbFramework, rbDir := disconnectFixture(t, rbBackend)
			rbBackend.onDetach = func() {
				_ = os.WriteFile(filepath.Join(rbDir, testCase.file), []byte("{"), 0o600)
			}
			if _, err := networkDispatch(t, rbRegistry, ctx, 1000, "network.disconnect",
				helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
				t.Fatal("disconnect ignored state save error")
			}
			if len(rbBackend.detaches) != 1 || len(rbBackend.attaches) != 1 {
				t.Fatalf("rollback backend attach=%d detach=%d",
					len(rbBackend.attaches), len(rbBackend.detaches))
			}
			if testCase.file != helper.NetworksFileName {
				networks, _ := rbFramework.State().LoadNetworks()
				if len(networks.Networks[0].Memberships) != 1 {
					t.Fatalf("memberships not restored: %+v", networks)
				}
			}
			if testCase.file != helper.LeasesFileName {
				leases, _ := rbFramework.State().LoadLeases()
				if len(leases.Addresses) != 1 {
					t.Fatalf("lease not restored: %+v", leases)
				}
			}
		})
	}
	_ = framework
}
