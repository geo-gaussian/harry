package ops

import (
	"context"
	"errors"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func vnetJailHandlerFixture(
	t *testing.T, backend *handlerFakeJail,
) (*Registry, *Framework, *fakeEpairManager, *fakeMembershipJail, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	epairs := &fakeEpairManager{}
	jails := &fakeMembershipJail{}
	memberships, err := newMembershipRuntime(epairs, jails)
	if err != nil {
		t.Fatal(err)
	}
	handler := &JailHandler{backend: backend, memberships: memberships}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	return registry, framework, epairs, jails, dir
}

func TestJailHandlerVNETStartStopLifecycle(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{startResult: helper.JailStartResult{JID: 9}}
	registry, framework, epairs, jails, _ := vnetJailHandlerFixture(t, backend)
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	result, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params)
	if err != nil || result.(helper.JailStartResult).JID != 9 {
		t.Fatalf("VNET start = %+v, %v", result, err)
	}
	if backend.startParams.NetworkMode != jail.NetworkModeVNET ||
		len(backend.startParams.NetworkEndpoints) != 1 ||
		backend.startParams.NetworkEndpoints[0].EpairJail != "hvb1b2c3d4b" ||
		len(epairs.attaches) != 1 ||
		len(jails.execCalls) != 1 ||
		!strings.Contains(strings.Join(jails.execCalls[0], " "), "hvb1b2c3d4b inet 10.50.0.2/24 up") {
		t.Fatalf("start params=%+v attaches=%v exec=%v",
			backend.startParams, epairs.attaches, jails.execCalls)
	}
	ownership, err := framework.State().LoadOwnership()
	if err != nil || len(ownership.Records) != 1 || ownership.Records[0].Name != "demo" {
		t.Fatalf("ownership = %+v, %v", ownership, err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "demo"}); err != nil {
		t.Fatalf("VNET stop = %v", err)
	}
	if len(epairs.detaches) != 1 || epairs.detaches[0] != "harryabcdef01|hvb1b2c3d4a" {
		t.Fatalf("stop detaches = %v", epairs.detaches)
	}
	if err := framework.State().SaveOwnership(helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "missing"}); err != nil {
		t.Fatalf("missing stop = %v", err)
	}
}

func TestJailHandlerVNETStartValidationAndRollback(t *testing.T) {
	ctx := context.Background()
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	backend := &handlerFakeJail{startResult: helper.JailStartResult{JID: 9}}
	registry, framework, epairs, jails, dir := vnetJailHandlerFixture(t, backend)
	if err := framework.State().SaveNetworks(helper.NetworksFile{}); err != nil {
		t.Fatal(err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); errorCodeOf(err) !=
		protocol.CodeInvalidArgument || backend.startParams.Name != "" {
		t.Fatalf("missing membership start = %v", err)
	}
	ownership, _ := framework.State().LoadOwnership()
	if len(ownership.Records) != 0 {
		t.Fatalf("missing membership left ownership: %+v", ownership.Records)
	}
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); err == nil {
		t.Fatal("corrupt networks start succeeded")
	}
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	backend.startErr = errors.New("start")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); err == nil ||
		len(epairs.detaches) == 0 {
		t.Fatalf("backend start failure = %v detaches=%v", err, epairs.detaches)
	}
	backend.startErr = nil
	jails.execResult = runner.Result{ExitCode: 1}
	beforeDetaches := len(epairs.detaches)
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); err == nil ||
		backend.removeRef != "demo" || len(epairs.detaches) <= beforeDetaches {
		t.Fatalf("configure failure = %v remove=%q detaches=%v",
			err, backend.removeRef, epairs.detaches)
	}
	ownership, _ = framework.State().LoadOwnership()
	if len(ownership.Records) != 0 {
		t.Fatalf("configure failure left ownership: %+v", ownership.Records)
	}
	loopback := params
	loopback.NetworkMode = jail.NetworkLoopbackAlias
	if err := validateJailStart(&Call{Framework: framework}, loopback); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("loopback validation = %v", err)
	}
	unknown := params
	unknown.NetworkMode = "other"
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", unknown); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("unknown mode start = %v", err)
	}
}

func TestJailHandlerVNETWithoutRuntimeAndStopErrors(t *testing.T) {
	ctx := context.Background()
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	backend := &handlerFakeJail{startResult: helper.JailStartResult{JID: 1}}
	if err := (&JailHandler{backend: backend}).Register(registry); err != nil {
		t.Fatal(err)
	}
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("missing runtime start = %v", err)
	}
	corruptRegistry, _, _, _, corruptDir := vnetJailHandlerFixture(t, backend)
	if err := os.WriteFile(filepath.Join(corruptDir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := jailDispatch(t, corruptRegistry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "demo"}); err == nil {
		t.Fatal("corrupt ownership stop succeeded")
	}
	hookBackend := &handlerFakeJail{}
	hookRegistry, hookFramework, _, _, hookDir := vnetJailHandlerFixture(t, hookBackend)
	saveJailRecords(t, hookFramework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	hookBackend.stopHook = func() {
		_ = os.WriteFile(filepath.Join(hookDir, helper.OwnershipFileName), []byte("{"), 0o600)
	}
	if _, err := jailDispatch(t, hookRegistry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "demo"}); err == nil {
		t.Fatal("late ownership load error stop succeeded")
	}
	errorRegistry, errorFramework, errorEpairs, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
	errorEpairs.detachErr = errors.New("detach")
	saveJailRecords(t, errorFramework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	if _, err := jailDispatch(t, errorRegistry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "demo"}); err == nil {
		t.Fatal("detach failure stop succeeded")
	}
}

func TestJailBackendVNETStart(t *testing.T) {
	ctx := context.Background()
	operations, manager, _, _ := jailBackendFixture(t)
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	params.NetworkEndpoints = []jail.NetworkEndpoint{{
		NetworkID: "abcdef0123", NetworkName: "app",
		EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		IPAddress: "10.50.0.2",
	}}
	manager.startJID = 11
	if _, err := operations.Start(ctx, params, nil); err != nil {
		t.Fatalf("VNET backend Start = %v", err)
	}
	if manager.startParams.NetworkMode != jail.NetworkModeVNET ||
		len(manager.startParams.Networks) != 1 ||
		manager.startParams.Networks[0].EpairJail != "hvb1b2c3d4b" {
		t.Fatalf("start params = %+v", manager.startParams)
	}
}

func vnetMembershipOwnership(id, name string) helper.OwnershipRecord {
	return helper.OwnershipRecord{
		ID: id, Kind: "membership", Name: name, OwnerUID: 1000, State: "active",
		CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
	}
}

func seedVNETRemovalState(t *testing.T, framework *Framework, leases bool) {
	t.Helper()
	saveJailRecords(t, framework,
		jailOwnershipRecord("a1b2c3d4e5", "demo", 1000),
		vnetMembershipOwnership("b1b2c3d4e5", "app/demo"),
		vnetMembershipOwnership("c1c2c3d4e5", "app/other"))
	network := runtimeNetworkRecord()
	other := network.Memberships[0]
	other.ID, other.JailID, other.IPAddress = "c1c2c3d4e5", "ffffffffff", "10.50.0.3"
	other.EpairHost, other.EpairJail = "hvc1c2c3d4a", "hvc1c2c3d4b"
	network.Memberships = append(network.Memberships, other)
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		SchemaVersion: helper.HelperStateVersion, Networks: []vnet.NetworkRecord{network},
	}); err != nil {
		t.Fatal(err)
	}
	if !leases {
		return
	}
	if err := framework.State().SaveLeases(helper.LeasesFile{
		SchemaVersion: helper.HelperStateVersion,
		Addresses: []helper.AddressLease{{
			NetworkID: network.ID, Address: "10.50.0.2", PrefixLen: 24, OwnerUID: 1000,
			ResourceKind: "membership", ResourceID: "b1b2c3d4e5", AllocatedAt: fixedOpsTime(),
		}, {
			NetworkID: network.ID, Address: "10.50.0.3", PrefixLen: 24, OwnerUID: 1000,
			ResourceKind: "membership", ResourceID: "c1c2c3d4e5", AllocatedAt: fixedOpsTime(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestJailHandlerVNETShortLivedStart(t *testing.T) {
	ctx := context.Background()
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	registry, _, epairs, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
	result, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params)
	if err != nil || result.(helper.JailStartResult).JID != 0 ||
		len(epairs.detaches) != 1 || len(epairs.attaches) != 1 {
		t.Fatalf("short-lived start = %+v, %v attaches=%v detaches=%v",
			result, err, epairs.attaches, epairs.detaches)
	}
	errorRegistry, _, errorEpairs, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
	errorEpairs.detachErr = errors.New("detach")
	if _, err := jailDispatch(t, errorRegistry, ctx, 1000, "jail.start", params); err == nil {
		t.Fatal("short-lived start accepted detach failure")
	}
}

func TestJailHandlerVNETStopMissingAndRemoveCleanup(t *testing.T) {
	ctx := context.Background()
	t.Run("stop missing detaches", func(t *testing.T) {
		backend := &handlerFakeJail{stopErr: jail.ErrNotFound}
		registry, framework, epairs, _, _ := vnetJailHandlerFixture(t, backend)
		saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop",
			helper.JailStopParams{Ref: "demo"}); err != nil || len(epairs.detaches) != 1 {
			t.Fatalf("missing stop = %v detaches=%v", err, epairs.detaches)
		}
	})
	t.Run("remove cleans memberships", func(t *testing.T) {
		registry, framework, epairs, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
		seedVNETRemovalState(t, framework, true)
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
			helper.JailRefParams{Ref: "demo"}); err != nil {
			t.Fatalf("remove = %v", err)
		}
		if len(epairs.detaches) != 1 || epairs.detaches[0] != "harryabcdef01|hvb1b2c3d4a" {
			t.Fatalf("remove detaches = %v", epairs.detaches)
		}
		networks, err := framework.State().LoadNetworks()
		if err != nil || len(networks.Networks) != 1 ||
			len(networks.Networks[0].Memberships) != 1 ||
			networks.Networks[0].Memberships[0].ID != "c1c2c3d4e5" {
			t.Fatalf("networks after remove = %+v, %v", networks, err)
		}
		leases, err := framework.State().LoadLeases()
		if err != nil || len(leases.Addresses) != 1 ||
			leases.Addresses[0].ResourceID != "c1c2c3d4e5" {
			t.Fatalf("leases after remove = %+v, %v", leases, err)
		}
		ownership, err := framework.State().LoadOwnership()
		if err != nil || len(ownership.Records) != 1 ||
			ownership.Records[0].ID != "c1c2c3d4e5" {
			t.Fatalf("ownership after remove = %+v, %v", ownership, err)
		}
	})
	t.Run("remove without ownership or memberships", func(t *testing.T) {
		registry, _, _, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
			helper.JailRefParams{Ref: "missing"}); err != nil {
			t.Fatalf("unowned remove = %v", err)
		}
	})
	t.Run("remove without matching memberships", func(t *testing.T) {
		registry, framework, _, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
		saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
		if err := framework.State().SaveNetworks(helper.NetworksFile{
			SchemaVersion: helper.HelperStateVersion,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
			helper.JailRefParams{Ref: "demo"}); err != nil {
			t.Fatalf("memberless remove = %v", err)
		}
	})
	for _, name := range []string{
		"ownership load", "networks load", "leases load", "ownership update", "networks update",
	} {
		t.Run("remove cleanup error "+name, func(t *testing.T) {
			backend := &handlerFakeJail{}
			registry, framework, epairs, _, stateDir := vnetJailHandlerFixture(t, backend)
			seedVNETRemovalState(t, framework, true)
			switch name {
			case "ownership load":
				backend.removeHook = func() error {
					return os.WriteFile(filepath.Join(stateDir, helper.OwnershipFileName), []byte("{"), 0o600)
				}
			case "networks load":
				backend.removeHook = func() error {
					return os.WriteFile(filepath.Join(stateDir, helper.NetworksFileName), []byte("{"), 0o600)
				}
			case "leases load":
				epairs.detachHook = func() {
					_ = os.WriteFile(filepath.Join(stateDir, helper.LeasesFileName), []byte("{"), 0o600)
				}
			case "ownership update":
				epairs.detachHook = func() {
					_ = os.WriteFile(filepath.Join(stateDir, helper.OwnershipFileName), []byte("{"), 0o600)
				}
			case "networks update":
				epairs.detachHook = func() {
					_ = os.WriteFile(filepath.Join(stateDir, helper.NetworksFileName), []byte("{"), 0o600)
				}
			}
			if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
				helper.JailRefParams{Ref: "demo"}); err == nil {
				t.Fatalf("remove clean error %s succeeded", name)
			}
		})
	}
	t.Run("detach error", func(t *testing.T) {
		registry, framework, epairs, _, _ := vnetJailHandlerFixture(t, &handlerFakeJail{})
		seedVNETRemovalState(t, framework, true)
		epairs.detachErr = errors.New("detach")
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
			helper.JailRefParams{Ref: "demo"}); err == nil {
			t.Fatal("remove accepted detach failure")
		}
	})
}

func TestJailHandlerStopNotFoundWithoutMemberships(t *testing.T) {
	backend := &handlerFakeJail{stopErr: jail.ErrNotFound}
	registry, _, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	if _, err := jailDispatch(t, registry, context.Background(), 1000, "jail.stop",
		helper.JailStopParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("stop not found = %v", err)
	}
}
