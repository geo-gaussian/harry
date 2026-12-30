// cspell:ignore hvb1b2c3d4a hvb1b2c3d4b

package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type pruneBackend struct {
	fakeNetworkBackend
	removeErrs map[string]error
}

func (b *pruneBackend) Remove(
	_ context.Context, record vnet.NetworkRecord, _ *helper.Policy,
) error {
	b.removeCalls = append(b.removeCalls, record)
	if b.onRemove != nil {
		b.onRemove()
	}
	if err := b.removeErrs[record.ID]; err != nil {
		return err
	}
	return b.removeErr
}

func pruneRecord(
	id, name, subnet, gateway string, owner uint32, labels map[string]string,
) vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: id, Name: name, Driver: vnet.DriverBridge, Subnet: subnet, Gateway: gateway,
		Bridge: "harry" + id[:8], OwnerUID: owner, Labels: labels, CreatedAt: fixedOpsTime(),
	}
}

func pruneOwner(id, name string, owner uint32) helper.OwnershipRecord {
	return membershipRecord("network", id, name, owner)
}

func pruneLease(networkID, address string, owner uint32) helper.AddressLease {
	return helper.AddressLease{
		NetworkID: networkID, Address: address, PrefixLen: 24, OwnerUID: owner,
		ResourceKind: "membership", ResourceID: "b1b2c3d4e5", AllocatedAt: fixedOpsTime(),
	}
}

func pruneFixture(
	t *testing.T, backend networkBackend, networks []vnet.NetworkRecord,
	ownership helper.OwnershipFile, leases ...helper.AddressLease,
) (*Registry, *Framework, string) {
	t.Helper()
	registry, framework, dir := networkOpsFixture(t, backend)
	if err := framework.State().SaveNetworks(helper.NetworksFile{Networks: networks}); err != nil {
		t.Fatal(err)
	}
	if err := framework.State().SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	if len(leases) > 0 {
		if err := framework.State().SaveLeases(helper.LeasesFile{Addresses: leases}); err != nil {
			t.Fatal(err)
		}
	}
	return registry, framework, dir
}

func pruneSelectionFixture(
	t *testing.T, backend networkBackend,
) (*Registry, *Framework, string) {
	t.Helper()
	app := pruneRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1", 1000,
		map[string]string{"role": "backend", "env": "dev"})
	db := pruneRecord("1234567890", "db", "10.60.0.0/24", "10.60.0.1", 1000,
		map[string]string{"role": "db"})
	def := pruneRecord("1111111111", "harry", "10.10.0.0/24", "10.10.0.1", 1000, nil)
	busy := pruneRecord("2222222222", "busy", "10.70.0.0/24", "10.70.0.1", 1000, nil)
	busy.Memberships = []vnet.NetworkMembership{{
		ID: "b1b2c3d4e5", NetworkID: busy.ID, JailID: "aaaaaaaaaa", OwnerUID: 1000,
		IPAddress: "10.70.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}}
	foreign := pruneRecord("3333333333", "foreign", "10.80.0.0/24", "10.80.0.1", 2000, nil)
	mismatch := pruneRecord("4444444444", "mismatch", "10.90.0.0/24", "10.90.0.1", 2000, nil)
	ownership := membershipOwnership(
		pruneOwner(app.ID, app.Name, 1000), pruneOwner(db.ID, db.Name, 1000),
		pruneOwner(def.ID, def.Name, 1000), pruneOwner(busy.ID, busy.Name, 1000),
		pruneOwner(foreign.ID, foreign.Name, 2000),
		pruneOwner(mismatch.ID, mismatch.Name, 1000),
		pruneOwner("ffffffffff", "orphan", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	)
	return pruneFixture(t, backend,
		[]vnet.NetworkRecord{app, db, def, busy, foreign, mismatch}, ownership,
		pruneLease(app.ID, "10.50.0.2", 1000),
		pruneLease(busy.ID, "10.70.0.2", 1000),
		pruneLease(foreign.ID, "10.80.0.2", 2000),
	)
}

func pruneSingleFixture(
	t *testing.T, backend networkBackend, leases ...helper.AddressLease,
) (*Registry, *Framework, string) {
	t.Helper()
	app := pruneRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1", 1000, nil)
	return pruneFixture(t, backend, []vnet.NetworkRecord{app}, membershipOwnership(
		pruneOwner(app.ID, app.Name, 1000),
	), leases...)
}

func TestNetworkPruneSelectionLeaseReleaseAndResults(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, framework, dir := pruneSelectionFixture(t, backend)
	result, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{Labels: []helper.NetworkLabelFilter{{
			Key: "role", Value: "backend", HasValue: true,
		}}})
	if err != nil {
		t.Fatalf("prune filtered error: %v", err)
	}
	pruned := result.(helper.NetworkPruneResult)
	if len(pruned.Removed) != 1 || pruned.Removed[0].ID != "abcdef0123" ||
		len(pruned.Failed) != 0 || len(backend.removeCalls) != 1 ||
		len(backend.createCalls) != 0 {
		t.Fatalf("filtered prune = %+v, removes=%+v creates=%+v",
			pruned, backend.removeCalls, backend.createCalls)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, helper.JournalsDirName)); err != nil ||
		len(entries) != 0 {
		t.Fatalf("journals = %v, %v", entries, err)
	}
	networks, err := framework.State().LoadNetworks()
	if err != nil || len(networks.Networks) != 5 || findNetworkByID(networks.Networks, "abcdef0123") >= 0 {
		t.Fatalf("networks after filtered prune = %+v, %v", networks, err)
	}
	ownership, err := framework.State().LoadOwnership()
	if err != nil {
		t.Fatal(err)
	}
	if _, found := FindOwnership(ownership, "network", "abcdef0123"); found {
		t.Fatal("pruned network ownership remains")
	}
	if found, ok := FindOwnership(ownership, "network", "1234567890"); !ok || found.Name != "db" {
		t.Fatal("unpruned network ownership missing")
	}
	leases, err := framework.State().LoadLeases()
	if err != nil || len(leases.Addresses) != 2 {
		t.Fatalf("leases after filtered prune = %+v, %v", leases, err)
	}
	for _, lease := range leases.Addresses {
		if lease.NetworkID == "abcdef0123" {
			t.Fatalf("pruned network lease remains: %+v", lease)
		}
	}
	result, err = networkDispatch(t, registry, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{Labels: []helper.NetworkLabelFilter{{Key: "role"}}})
	if err != nil {
		t.Fatalf("prune key-filtered error: %v", err)
	}
	pruned = result.(helper.NetworkPruneResult)
	if len(pruned.Removed) != 1 || pruned.Removed[0].ID != "1234567890" ||
		len(pruned.Failed) != 0 || len(backend.removeCalls) != 2 {
		t.Fatalf("key-filtered prune = %+v removes=%+v", pruned, backend.removeCalls)
	}
	leases, err = framework.State().LoadLeases()
	if err != nil || len(leases.Addresses) != 2 {
		t.Fatalf("leases after key-filtered prune = %+v, %v", leases, err)
	}
	result, err = networkDispatch(t, registry, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{})
	if err != nil {
		t.Fatalf("prune remaining error: %v", err)
	}
	pruned = result.(helper.NetworkPruneResult)
	if len(pruned.Removed) != 0 || len(pruned.Failed) != 0 || len(backend.removeCalls) != 2 {
		t.Fatalf("empty prune = %+v removes=%+v", pruned, backend.removeCalls)
	}
	networks, err = framework.State().LoadNetworks()
	if err != nil || len(networks.Networks) != 4 {
		t.Fatalf("protected networks changed = %+v, %v", networks, err)
	}
}

func TestNetworkPruneValidationAndStateErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, _, _ := pruneSelectionFixture(t, backend)
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("network.prune", `{"extra":true}`)); errorDetailCode(
		t, err) != protocol.CodeUnknownField {
		t.Fatalf("decode error = %v", err)
	}
	for _, filters := range [][]helper.NetworkLabelFilter{
		{{Key: ""}}, {{Key: " role"}}, {{Key: strings.Repeat("a", 65)}},
		{{Key: "\x01"}}, {{Key: "role", Value: strings.Repeat("a", 257)}},
		{{Key: "role", Value: "\x01"}},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
			helper.NetworkPruneParams{Labels: filters}); errorDetailCode(
			t, err) != protocol.CodeInvalidArgument {
			t.Fatalf("invalid filter %+v = %v", filters, err)
		}
	}
	corruptOwnership, _, ownershipDir := pruneSingleFixture(t, backend)
	if err := os.WriteFile(filepath.Join(ownershipDir, helper.OwnershipFileName),
		[]byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, corruptOwnership, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{}); err == nil {
		t.Fatal("prune ignored corrupt ownership")
	}
	corruptNetworks, _, networksDir := pruneSingleFixture(t, backend)
	if err := os.WriteFile(filepath.Join(networksDir, helper.NetworksFileName),
		[]byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, corruptNetworks, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{}); err == nil {
		t.Fatal("prune ignored corrupt networks")
	}
}

func TestNetworkPruneFailureContinueAndCancellation(t *testing.T) {
	ctx := context.Background()
	app := pruneRecord("abcdef0123", "app", "10.50.0.0/24", "10.50.0.1", 1000, nil)
	db := pruneRecord("1234567890", "db", "10.60.0.0/24", "10.60.0.1", 1000, nil)
	ownership := membershipOwnership(pruneOwner(app.ID, app.Name, 1000), pruneOwner(db.ID, db.Name, 1000))
	backend := &pruneBackend{removeErrs: map[string]error{app.ID: errors.New("remove")}}
	registry, framework, _ := pruneFixture(t, backend, []vnet.NetworkRecord{app, db}, ownership)
	result, err := networkDispatch(t, registry, ctx, 1000, "network.prune", helper.NetworkPruneParams{})
	if err != nil {
		t.Fatalf("partial prune error: %v", err)
	}
	pruned := result.(helper.NetworkPruneResult)
	if len(pruned.Removed) != 1 || pruned.Removed[0].ID != db.ID ||
		len(pruned.Failed) != 1 || pruned.Failed[0] != app.Name || len(backend.removeCalls) != 2 {
		t.Fatalf("partial prune = %+v removes=%+v", pruned, backend.removeCalls)
	}
	networks, err := framework.State().LoadNetworks()
	if err != nil || len(networks.Networks) != 1 || networks.Networks[0].ID != app.ID {
		t.Fatalf("networks after partial prune = %+v, %v", networks, err)
	}
	journalBackend := &fakeNetworkBackend{}
	journalRegistry, journalFramework, _ := pruneSingleFixture(t, journalBackend)
	journalFramework.newID = func() (string, error) { return "", errors.New("id") }
	result, err = networkDispatch(t, journalRegistry, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{})
	if err != nil {
		t.Fatalf("journal failure prune error: %v", err)
	}
	pruned = result.(helper.NetworkPruneResult)
	if len(pruned.Removed) != 0 || len(pruned.Failed) != 1 || pruned.Failed[0] != "app" ||
		len(journalBackend.removeCalls) != 0 {
		t.Fatalf("journal failure prune = %+v removes=%+v", pruned, journalBackend.removeCalls)
	}
	canceledBackend := &pruneBackend{
		fakeNetworkBackend: fakeNetworkBackend{removeErr: context.Canceled},
	}
	canceledRegistry, _, _ := pruneSingleFixture(t, canceledBackend)
	if _, err := networkDispatch(t, canceledRegistry, ctx, 1000, "network.prune",
		helper.NetworkPruneParams{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prune = %v", err)
	}
}

func TestNetworkPruneStateRollbacks(t *testing.T) {
	ctx := context.Background()
	lease := pruneLease("abcdef0123", "10.50.0.2", 1000)
	t.Run("networks save", func(t *testing.T) {
		backend := &fakeNetworkBackend{}
		registry, _, dir := pruneSingleFixture(t, backend, lease)
		backend.onRemove = func() {
			_ = os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600)
		}
		result, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
			helper.NetworkPruneParams{})
		if err != nil {
			t.Fatalf("networks rollback prune error: %v", err)
		}
		if pruned := result.(helper.NetworkPruneResult); len(pruned.Removed) != 0 ||
			len(pruned.Failed) != 1 || pruned.Failed[0] != "app" {
			t.Fatalf("networks rollback result = %+v", pruned)
		}
		if len(backend.removeCalls) != 1 || len(backend.createCalls) != 1 ||
			backend.createCalls[0].ID != "abcdef0123" {
			t.Fatalf("networks rollback backend removes=%d creates=%+v",
				len(backend.removeCalls), backend.createCalls)
		}
	})
	t.Run("leases save", func(t *testing.T) {
		backend := &fakeNetworkBackend{}
		registry, framework, dir := pruneSingleFixture(t, backend, lease)
		backend.onRemove = func() {
			_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
		}
		result, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
			helper.NetworkPruneParams{})
		if err != nil {
			t.Fatalf("leases rollback prune error: %v", err)
		}
		if pruned := result.(helper.NetworkPruneResult); len(pruned.Removed) != 0 ||
			len(pruned.Failed) != 1 || pruned.Failed[0] != "app" {
			t.Fatalf("leases rollback result = %+v", pruned)
		}
		if len(backend.removeCalls) != 1 || len(backend.createCalls) != 1 {
			t.Fatalf("leases rollback backend removes=%d creates=%d",
				len(backend.removeCalls), len(backend.createCalls))
		}
		networks, err := framework.State().LoadNetworks()
		if err != nil || len(networks.Networks) != 1 || networks.Networks[0].ID != "abcdef0123" {
			t.Fatalf("networks not restored after lease failure = %+v, %v", networks, err)
		}
	})
	t.Run("foreign lease", func(t *testing.T) {
		backend := &fakeNetworkBackend{}
		foreignLease := pruneLease("abcdef0123", "10.50.0.2", 2000)
		registry, framework, _ := pruneSingleFixture(t, backend, foreignLease)
		result, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
			helper.NetworkPruneParams{})
		if err != nil {
			t.Fatalf("foreign lease prune error: %v", err)
		}
		if pruned := result.(helper.NetworkPruneResult); len(pruned.Removed) != 0 ||
			len(pruned.Failed) != 1 || pruned.Failed[0] != "app" {
			t.Fatalf("foreign lease result = %+v", pruned)
		}
		if len(backend.removeCalls) != 1 || len(backend.createCalls) != 1 {
			t.Fatalf("foreign lease backend removes=%d creates=%d",
				len(backend.removeCalls), len(backend.createCalls))
		}
		networks, err := framework.State().LoadNetworks()
		if err != nil || len(networks.Networks) != 1 {
			t.Fatalf("networks after foreign lease = %+v, %v", networks, err)
		}
		leases, err := framework.State().LoadLeases()
		if err != nil || len(leases.Addresses) != 1 || leases.Addresses[0].OwnerUID != 2000 {
			t.Fatalf("foreign lease changed = %+v, %v", leases, err)
		}
	})
	t.Run("ownership save", func(t *testing.T) {
		backend := &fakeNetworkBackend{}
		registry, framework, dir := pruneSingleFixture(t, backend, lease)
		backend.onRemove = func() {
			_ = os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
		}
		result, err := networkDispatch(t, registry, ctx, 1000, "network.prune",
			helper.NetworkPruneParams{})
		if err != nil {
			t.Fatalf("ownership rollback prune error: %v", err)
		}
		if pruned := result.(helper.NetworkPruneResult); len(pruned.Removed) != 0 ||
			len(pruned.Failed) != 1 || pruned.Failed[0] != "app" {
			t.Fatalf("ownership rollback result = %+v", pruned)
		}
		if len(backend.removeCalls) != 1 || len(backend.createCalls) != 1 {
			t.Fatalf("ownership rollback backend removes=%d creates=%d",
				len(backend.removeCalls), len(backend.createCalls))
		}
		networks, err := framework.State().LoadNetworks()
		if err != nil || len(networks.Networks) != 1 || networks.Networks[0].ID != "abcdef0123" {
			t.Fatalf("networks not restored after ownership failure = %+v, %v", networks, err)
		}
		leases, err := framework.State().LoadLeases()
		if err != nil || len(leases.Addresses) != 1 ||
			leases.Addresses[0].Address != "10.50.0.2" {
			t.Fatalf("lease not restored after ownership failure = %+v, %v", leases, err)
		}
		if entries, err := os.ReadDir(filepath.Join(dir, helper.JournalsDirName)); err != nil ||
			len(entries) != 0 {
			t.Fatalf("rollback journals = %v, %v", entries, err)
		}
	})
}

func TestNetworkPruneHelperFunctions(t *testing.T) {
	ctx := context.Background()
	labels := map[string]string{"role": "backend"}
	if !matchesNetworkLabels(labels, nil) ||
		!matchesNetworkLabels(labels, []helper.NetworkLabelFilter{{Key: "role"}}) ||
		!matchesNetworkLabels(labels, []helper.NetworkLabelFilter{{
			Key: "role", Value: "backend", HasValue: true,
		}}) ||
		matchesNetworkLabels(labels, []helper.NetworkLabelFilter{{Key: "missing"}}) ||
		matchesNetworkLabels(labels, []helper.NetworkLabelFilter{{
			Key: "role", Value: "db", HasValue: true,
		}}) {
		t.Fatal("matchesNetworkLabels mismatch")
	}
	peer := helper.PeerIdentity{UID: 1000}
	if _, err := releaseNetworkLeases(&helper.LeasesFile{}, peer, "abcdef0123"); err == nil {
		t.Fatal("releaseNetworkLeases accepted invalid leases")
	}
	releasedFile := helper.LeasesFile{
		SchemaVersion: helper.HelperStateVersion,
		Addresses: []helper.AddressLease{
			pruneLease("abcdef0123", "10.50.0.2", 1000),
			pruneLease("1234567890", "10.60.0.2", 1000),
		},
	}
	released, err := releaseNetworkLeases(&releasedFile, peer, "abcdef0123")
	if err != nil || len(released) != 1 || released[0].Address != "10.50.0.2" ||
		len(releasedFile.Addresses) != 1 || releasedFile.Addresses[0].NetworkID != "1234567890" {
		t.Fatalf("releaseNetworkLeases = %+v, file=%+v, %v", released, releasedFile, err)
	}
	framework, _, _ := testFramework(t)
	call := &Call{Framework: framework, Peer: peer}
	if err := restoreNetworkLeases(ctx, call, nil); err != nil {
		t.Fatalf("restore empty leases = %v", err)
	}
	duplicate := pruneLease("abcdef0123", "10.50.0.2", 1000)
	if err := framework.State().SaveLeases(helper.LeasesFile{
		Addresses: []helper.AddressLease{duplicate},
	}); err != nil {
		t.Fatal(err)
	}
	if err := restoreNetworkLeases(ctx, call, []helper.AddressLease{duplicate}); err == nil {
		t.Fatal("restoreNetworkLeases accepted duplicate lease")
	}
}
