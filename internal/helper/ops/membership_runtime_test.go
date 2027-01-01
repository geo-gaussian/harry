package ops

import (
	"context"
	"errors"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeEpairManager struct {
	attaches   []string
	detaches   []string
	moves      []string
	attachErr  error
	moveErr    error
	detachErr  error
	attachFail int
	attachHook func()
	detachHook func()
}

func (f *fakeEpairManager) AttachEpair(_ context.Context, bridge, host, jailName string) error {
	f.attaches = append(f.attaches, bridge+"|"+host+"|"+jailName)
	if f.attachHook != nil {
		f.attachHook()
	}
	if f.attachErr != nil && (f.attachFail == 0 || len(f.attaches) == f.attachFail) {
		return f.attachErr
	}
	return nil
}

func (f *fakeEpairManager) MoveEpairToJail(_ context.Context, ifName, jailName string) error {
	f.moves = append(f.moves, ifName+"|"+jailName)
	return f.moveErr
}

func (f *fakeEpairManager) DetachEpair(_ context.Context, bridge, host string) error {
	f.detaches = append(f.detaches, bridge+"|"+host)
	if f.detachHook != nil {
		f.detachHook()
	}
	return f.detachErr
}

type fakeMembershipJail struct {
	runtimes   []jail.Runtime
	listErr    error
	listHook   func()
	execResult runner.Result
	execErr    error
	execCalls  [][]string
}

func (f *fakeMembershipJail) List(context.Context) ([]jail.Runtime, error) {
	if f.listHook != nil {
		f.listHook()
	}
	return f.runtimes, f.listErr
}

func (f *fakeMembershipJail) Exec(
	_ context.Context, ref string, command []string, _ bool,
) (runner.Result, error) {
	f.execCalls = append(f.execCalls, append([]string{ref}, command...))
	return f.execResult, f.execErr
}

func runtimeNetworkRecord() vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1", Bridge: "harryabcdef01",
		OwnerUID: 1000, CreatedAt: fixedOpsTime(),
		Memberships: []vnet.NetworkMembership{{
			ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "a1b2c3d4e5",
			OwnerUID: 1000, IPAddress: "10.50.0.2", Aliases: []string{"web"},
			EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
			State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
		}},
	}
}

func runtimeFixture(t *testing.T) (*membershipRuntime, *fakeEpairManager, *fakeMembershipJail, *Call) {
	t.Helper()
	framework, _, _ := testFramework(t)
	call := &Call{Peer: helper.PeerIdentity{UID: 1000}, Framework: framework}
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	epairs := &fakeEpairManager{}
	jails := &fakeMembershipJail{}
	runtime, err := newMembershipRuntime(epairs, jails)
	if err != nil {
		t.Fatal(err)
	}
	return runtime, epairs, jails, call
}

func TestMembershipRuntimePrepareConfigureDetach(t *testing.T) {
	if _, err := newMembershipRuntime(nil, &fakeMembershipJail{}); err == nil {
		t.Fatal("nil vnet accepted")
	}
	if _, err := newMembershipRuntime(&fakeEpairManager{}, nil); err == nil {
		t.Fatal("nil jails accepted")
	}
	ctx := context.Background()
	if _, err := loadMembershipNetworks(nil); err == nil {
		t.Fatal("nil call accepted")
	}
	runtime, epairs, jails, call := runtimeFixture(t)
	if endpoints, err := runtime.PrepareStart(ctx, call, "ffffffffff"); err != nil || len(endpoints) != 0 {
		t.Fatalf("non-member PrepareStart = %+v, %v", endpoints, err)
	}
	endpoints, err := runtime.PrepareStart(ctx, call, "a1b2c3d4e5")
	if err != nil || len(endpoints) != 1 || endpoints[0].NetworkID != "abcdef0123" ||
		endpoints[0].NetworkName != "app" || endpoints[0].EpairHost != "hvb1b2c3d4a" ||
		endpoints[0].EpairJail != "hvb1b2c3d4b" || endpoints[0].IPAddress != "10.50.0.2" ||
		strings.Join(endpoints[0].Aliases, ",") != "web" ||
		strings.Join(epairs.attaches, ",") != "harryabcdef01|hvb1b2c3d4a|hvb1b2c3d4b" {
		t.Fatalf("PrepareStart = %+v, %v attaches=%v", endpoints, err, epairs.attaches)
	}
	if err := runtime.Configure(ctx, call, "demo", endpoints); err != nil {
		t.Fatalf("Configure = %v", err)
	}
	if len(jails.execCalls) != 1 ||
		strings.Join(jails.execCalls[0], " ") !=
			"demo /sbin/ifconfig hvb1b2c3d4b inet 10.50.0.2/24 up" {
		t.Fatalf("exec calls = %v", jails.execCalls)
	}
	epairs.attachFail, epairs.attachErr = 2, errors.New("attach")
	if _, err := runtime.PrepareStart(ctx, call, "a1b2c3d4e5"); !errors.Is(err, epairs.attachErr) {
		t.Fatalf("attach failure = %v", err)
	}
	epairs.attachErr, epairs.detachErr, epairs.attachFail = nil, errors.New("detach"), 0
	if err := runtime.DetachJail(ctx, call, "a1b2c3d4e5"); !errors.Is(err, epairs.detachErr) {
		t.Fatalf("detach failure = %v", err)
	}
	epairs.detachErr = nil
	if err := runtime.DetachJail(ctx, call, "ffffffffff"); err != nil {
		t.Fatalf("non-member DetachJail = %v", err)
	}
	if running, err := runtime.IsRunning(ctx, "demo"); err != nil || running {
		t.Fatalf("IsRunning empty = %v, %v", running, err)
	}
	jails.runtimes = []jail.Runtime{{Name: "demo", JID: 7}}
	if running, err := runtime.IsRunning(ctx, "demo"); err != nil || !running {
		t.Fatalf("IsRunning demo = %v, %v", running, err)
	}
	jails.listErr = errors.New("list")
	if _, err := runtime.IsRunning(ctx, "demo"); !errors.Is(err, jails.listErr) {
		t.Fatalf("IsRunning list error = %v", err)
	}
	jails.listErr = nil
	missing := endpoints[0]
	missing.NetworkID = "ffffffffff"
	if err := runtime.Configure(ctx, call, "demo", []jail.NetworkEndpoint{missing}); err == nil ||
		!strings.Contains(err.Error(), "not managed") {
		t.Fatalf("unknown network Configure = %v", err)
	}
	jails.execErr = errors.New("exec")
	if err := runtime.Configure(ctx, call, "demo", endpoints); !errors.Is(err, jails.execErr) {
		t.Fatalf("exec error = %v", err)
	}
	jails.execErr = nil
	jails.execResult = runner.Result{ExitCode: 1, Stderr: []byte("bad\n")}
	if err := runtime.Configure(ctx, call, "demo", endpoints); err == nil ||
		!strings.Contains(err.Error(), "bad") {
		t.Fatalf("exit error = %v", err)
	}
	jails.execResult = runner.Result{ExitCode: 2}
	if err := runtime.Configure(ctx, call, "demo", endpoints); err == nil ||
		!strings.Contains(err.Error(), "exit status 2") {
		t.Fatalf("empty stderr error = %v", err)
	}
}

func TestMembershipRuntimeAttachToJail(t *testing.T) {
	ctx := context.Background()
	runtime, epairs, _, _ := runtimeFixture(t)
	network := runtimeNetworkRecord()
	membership := network.Memberships[0]
	if err := runtime.AttachMembershipToJail(ctx, network, membership, "demo"); err != nil {
		t.Fatalf("AttachMembershipToJail = %v", err)
	}
	if strings.Join(epairs.attaches, ",") != "harryabcdef01|hvb1b2c3d4a|hvb1b2c3d4b" ||
		strings.Join(epairs.moves, ",") != "hvb1b2c3d4b|demo" || len(epairs.detaches) != 0 {
		t.Fatalf("attaches=%v moves=%v detaches=%v", epairs.attaches, epairs.moves, epairs.detaches)
	}
	epairs.moves, epairs.detaches = nil, nil
	epairs.moveErr = errors.New("move")
	if err := runtime.AttachMembershipToJail(ctx, network, membership, "demo"); !errors.Is(
		err, epairs.moveErr) || len(epairs.detaches) != 1 {
		t.Fatalf("move error = %v detaches=%v", err, epairs.detaches)
	}
	epairs.attaches, epairs.moves, epairs.detaches = nil, nil, nil
	epairs.moveErr, epairs.attachErr = nil, errors.New("attach")
	if err := runtime.AttachMembershipToJail(ctx, network, membership, "demo"); !errors.Is(
		err, epairs.attachErr) || len(epairs.moves) != 0 || len(epairs.detaches) != 0 {
		t.Fatalf("attach error = %v moves=%v detaches=%v", err, epairs.moves, epairs.detaches)
	}
	epairs.attachErr, epairs.moveErr, epairs.detachErr = nil, errors.New("move"), errors.New("detach")
	if err := runtime.AttachMembershipToJail(ctx, network, membership, "demo"); err == nil ||
		!strings.Contains(err.Error(), "move") || !strings.Contains(err.Error(), "detach") {
		t.Fatalf("rollback error = %v", err)
	}
}

func TestMembershipRuntimeRollbackAndLoadErrors(t *testing.T) {
	ctx := context.Background()
	framework, _, dir := testFramework(t)
	call := &Call{Framework: framework}
	second := runtimeNetworkRecord()
	second.ID, second.Name, second.Bridge = "1234567890", "db", "harry"+"12345678"
	second.Subnet, second.Gateway = "10.60.0.0/24", "10.60.0.1"
	second.Memberships[0].ID = "c1c2c3d4e5"
	second.Memberships[0].NetworkID = "1234567890"
	second.Memberships[0].IPAddress = "10.60.0.2"
	second.Memberships[0].EpairHost, second.Memberships[0].EpairJail = "hvc1c2c3d4a", "hvc1c2c3d4b"
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord(), second},
	}); err != nil {
		t.Fatal(err)
	}
	epairs := &fakeEpairManager{attachFail: 2, attachErr: errors.New("second"),
		detachErr: errors.New("rollback")}
	runtime, _ := newMembershipRuntime(epairs, &fakeMembershipJail{})
	if _, err := runtime.PrepareStart(ctx, call, "a1b2c3d4e5"); err == nil ||
		!strings.Contains(err.Error(), "second") || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("rollback error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.PrepareStart(ctx, call, "a1b2c3d4e5"); err == nil {
		t.Fatal("PrepareStart accepted corrupt networks")
	}
	if err := runtime.Configure(ctx, call, "demo", []jail.NetworkEndpoint{{}}); err == nil {
		t.Fatal("Configure accepted corrupt networks")
	}
	if err := runtime.DetachJail(ctx, call, "a1b2c3d4e5"); err == nil {
		t.Fatal("DetachJail accepted corrupt networks")
	}
}
