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
