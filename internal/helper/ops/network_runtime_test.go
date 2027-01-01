package ops

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func runtimeNetworkFixture(
	t *testing.T, backend networkBackend, network vnet.NetworkRecord,
	ownership helper.OwnershipFile, runtimes []jail.Runtime,
) (*Registry, *Framework, *fakeEpairManager, *fakeMembershipJail, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.NetworkCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	epairs := &fakeEpairManager{}
	jails := &fakeMembershipJail{runtimes: runtimes}
	memberships, err := newMembershipRuntime(epairs, jails)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&NetworkHandler{backend: backend, memberships: memberships}).Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := framework.State().SaveNetworks(helper.NetworksFile{Networks: []vnet.NetworkRecord{network}}); err != nil {
		t.Fatal(err)
	}
	if err := framework.State().SaveOwnership(ownership); err != nil {
		t.Fatal(err)
	}
	return registry, framework, epairs, jails, dir
}

func runtimeConnectFixture(
	t *testing.T, backend networkBackend, runtimes []jail.Runtime,
) (*Registry, *Framework, *fakeEpairManager, *fakeMembershipJail, string) {
	t.Helper()
	return runtimeNetworkFixture(t, backend, membershipNetwork(), membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
	), runtimes)
}

func runtimeDisconnectFixture(
	t *testing.T, backend networkBackend, runtimes []jail.Runtime,
) (*Registry, *Framework, *fakeEpairManager, *fakeMembershipJail, string) {
	t.Helper()
	network := membershipNetwork()
	network.Memberships = []vnet.NetworkMembership{disconnectMembership(1000)}
	registry, framework, epairs, jails, dir := runtimeNetworkFixture(t, backend, network, membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
		membershipRecord("membership", "b1b2c3d4e5", "app/web", 1000),
	), runtimes)
	if err := framework.State().SaveLeases(helper.LeasesFile{Addresses: []helper.AddressLease{{
		NetworkID: "abcdef0123", Address: "10.50.0.2", PrefixLen: 24, OwnerUID: 1000,
		ResourceKind: "membership", ResourceID: "b1b2c3d4e5", AllocatedAt: fixedOpsTime(),
	}}}); err != nil {
		t.Fatal(err)
	}
	return registry, framework, epairs, jails, dir
}

func TestNetworkConnectRuntimePaths(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, epairs, jails, _ := runtimeConnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err != nil {
		t.Fatalf("running connect = %v", err)
	}
	if len(epairs.attaches) != 1 || len(epairs.moves) != 1 ||
		epairs.moves[0] != "hvb1b2c3d4b|web" || len(epairs.detaches) != 0 ||
		len(jails.execCalls) != 1 ||
		!strings.Contains(strings.Join(jails.execCalls[0], " "), "inet 10.50.0.2/24 up") {
		t.Fatalf("running connect attaches=%v moves=%v exec=%v",
			epairs.attaches, epairs.moves, jails.execCalls)
	}
	registry, framework, epairs, jails, _ = runtimeConnectFixture(t, backend, nil)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err != nil {
		t.Fatalf("stopped connect = %v", err)
	}
	if len(epairs.attaches) != 0 || len(epairs.moves) != 0 || len(jails.execCalls) != 0 {
		t.Fatalf("stopped connect attached epair: %v moves=%v", epairs.attaches, epairs.moves)
	}
	registry, framework, _, jails, _ = runtimeConnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	jails.listErr = errors.New("list")
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("connect ignored list error")
	}
	registry, framework, epairs, _, _ = runtimeConnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	epairs.attachErr = errors.New("attach")
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil || len(epairs.detaches) != 0 {
		t.Fatalf("attach error = %v detaches=%v", err, epairs.detaches)
	}
	registry, framework, epairs, jails, _ = runtimeConnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	jails.execResult.ExitCode = 1
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil || len(epairs.detaches) != 1 {
		t.Fatalf("configure error = %v detaches=%v", err, epairs.detaches)
	}
	registry, framework, epairs, _, dir := runtimeConnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	epairs.attachHook = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
	}
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil || len(epairs.detaches) != 1 {
		t.Fatalf("running rollback = %v detaches=%v", err, epairs.detaches)
	}
	registry, framework, epairs, jails, dir = runtimeConnectFixture(t, backend, nil)
	jails.listHook = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
	}
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect",
		helper.NetworkConnectParams{Network: "app", Jail: "web"}); err == nil || len(epairs.detaches) != 0 {
		t.Fatalf("stopped rollback = %v detaches=%v", err, epairs.detaches)
	}
}

func TestNetworkConnectClaimLifecycle(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	networkOnly := membershipOwnership(membershipRecord("network", "abcdef0123", "app", 1000))
	registry, framework, _ := membershipFixtureWith(t, backend, membershipNetwork(), networkOnly)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	params := helper.NetworkConnectParams{
		Network: "app", Jail: "a1b2c3d4e5", JailID: "a1b2c3d4e5", JailName: "claimed",
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", params); err != nil {
		t.Fatalf("claimed connect = %v", err)
	}
	ownership, _ := framework.State().LoadOwnership()
	if len(ownership.Records) != 3 {
		t.Fatalf("claimed ownership = %+v", ownership.Records)
	}
	invalid := params
	invalid.JailID = "bad"
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", invalid); errorDetailCode(
		t, err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid claimed identity = %v", err)
	}
	registry, framework, _ = membershipFixtureWith(t, backend, membershipNetwork(), networkOnly)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	missing := params
	missing.Network = "missing"
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", missing); errorDetailCode(
		t, err) != protocol.CodeNotFound {
		t.Fatalf("missing network claim = %v", err)
	}
	ownership, _ = framework.State().LoadOwnership()
	if len(ownership.Records) != 1 {
		t.Fatalf("claim cleanup ownership = %+v", ownership.Records)
	}
	existing := membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "a1b2c3d4e5", "claimed", 1000),
	)
	registry, framework, _ = membershipFixtureWith(t, backend, membershipNetwork(), existing)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	conflict := params
	conflict.JailName = "other"
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", conflict); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("claim conflict = %v", err)
	}
	twoJails := membershipOwnership(
		membershipRecord("network", "abcdef0123", "app", 1000),
		membershipRecord("jail", "aaaaaaaaaa", "web", 1000),
		membershipRecord("jail", "bbbbbbbbbb", "db", 1000),
	)
	registry, framework, _ = membershipFixtureWith(t, backend, membershipNetwork(), twoJails)
	setNetworkIDs(framework, "b1b2c3d4e5", "1111111111")
	mismatch := params
	mismatch.JailID, mismatch.JailName, mismatch.Jail = "aaaaaaaaaa", "web", "db"
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.connect", mismatch); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("identity mismatch = %v", err)
	}
}

func TestNetworkDisconnectRuntimePaths(t *testing.T) {
	ctx := context.Background()
	backend := &fakeMembershipBackend{}
	registry, framework, epairs, jails, dir := runtimeDisconnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err != nil {
		t.Fatalf("running disconnect = %v", err)
	}
	if len(epairs.detaches) != 1 {
		t.Fatalf("running disconnect detaches = %v", epairs.detaches)
	}
	registry, framework, epairs, _, _ = runtimeDisconnectFixture(t, backend, nil)
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err != nil || len(epairs.detaches) != 0 {
		t.Fatalf("stopped disconnect = %v detaches=%v", err, epairs.detaches)
	}
	registry, framework, _, jails, _ = runtimeDisconnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	jails.listErr = errors.New("list")
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored list error")
	}
	registry, framework, epairs, _, _ = runtimeDisconnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	epairs.detachErr = errors.New("detach")
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored detach error")
	}
	registry, framework, epairs, _, dir = runtimeDisconnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	epairs.detachHook = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
	}
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil ||
		len(epairs.attaches) != 1 || len(epairs.moves) != 1 {
		t.Fatalf("running rollback = %v attaches=%v moves=%v", err, epairs.attaches, epairs.moves)
	}
	registry, framework, epairs, _, dir = runtimeDisconnectFixture(t, backend, []jail.Runtime{{Name: "web"}})
	epairs.detachHook = func() {
		epairs.attachErr = errors.New("attach")
		_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
	}
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil {
		t.Fatal("disconnect ignored rollback attach error")
	}
	registry, framework, epairs, jails, dir = runtimeDisconnectFixture(t, backend, nil)
	jails.listHook = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.LeasesFileName), []byte("{"), 0o600)
	}
	setNetworkIDs(framework, "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.disconnect",
		helper.NetworkDisconnectParams{Network: "app", Jail: "web"}); err == nil || len(epairs.attaches) != 0 {
		t.Fatalf("stopped rollback = %v attaches=%v", err, epairs.attaches)
	}
}
