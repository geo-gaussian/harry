// cspell:ignore hvabcdef

package ops

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type fakeNetworkVNet struct {
	ensureErr   error
	deleteErr   error
	attachErr   error
	detachErr   error
	ensureCalls []string
	deleteCalls []string
	attachCalls []string
	detachCalls []string
}

func (f *fakeNetworkVNet) EnsureBridge(
	_ context.Context, ifName, gatewayCIDR string, _ bool,
) (network.Report, error) {
	f.ensureCalls = append(f.ensureCalls, ifName+"|"+gatewayCIDR)
	return network.Report{}, f.ensureErr
}

func (f *fakeNetworkVNet) DeleteBridge(_ context.Context, ifName string) error {
	f.deleteCalls = append(f.deleteCalls, ifName)
	return f.deleteErr
}

func (f *fakeNetworkVNet) AttachEpair(_ context.Context, bridge, host, jail string) error {
	f.attachCalls = append(f.attachCalls, bridge+"|"+host+"|"+jail)
	return f.attachErr
}

func (f *fakeNetworkVNet) DetachEpair(_ context.Context, bridge, host string) error {
	f.detachCalls = append(f.detachCalls, bridge+"|"+host)
	return f.detachErr
}

type fakeNetworkRules struct {
	applyErr  error
	removeErr error
	applied   []string
	removed   []string
}

func (f *fakeNetworkRules) ApplyNetworkRules(
	_ context.Context, networkID, externalInterface, subnet string,
) error {
	f.applied = append(f.applied, networkID+"|"+externalInterface+"|"+subnet)
	return f.applyErr
}

func (f *fakeNetworkRules) RemoveNetworkRules(_ context.Context, networkID string) error {
	f.removed = append(f.removed, networkID)
	return f.removeErr
}

func (f *fakeNetworkRules) PruneNetworkRules(context.Context, map[string]bool) error {
	return nil
}

type fakeForwarding struct {
	err     error
	calls   int
	changed bool
}

func (f *fakeForwarding) EnsureForwarding(context.Context) (bool, error) {
	f.calls++
	return f.changed, f.err
}

func networkBackendFixture() (*networkOperations, *fakeNetworkVNet, *fakeNetworkRules, *fakeForwarding) {
	fakeVNet := &fakeNetworkVNet{}
	rules := &fakeNetworkRules{}
	forwarding := &fakeForwarding{}
	backend, err := newNetworkOperations(fakeVNet, rules, forwarding)
	if err != nil {
		panic(err)
	}
	return backend, fakeVNet, rules, forwarding
}

func networkBackendRecord() vnet.NetworkRecord {
	return vnet.NetworkRecord{
		ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1", Bridge: "harryabcdef",
	}
}

func externalPolicy() *helper.Policy {
	return &helper.Policy{Version: helper.PolicyVersion, Managed: helper.ManagedRoots{
		PublishedInterfaces: []string{"em0"},
	}}
}

func TestNewNetworkOperationsValidation(t *testing.T) {
	fake := &fakeNetworkVNet{}
	rules := &fakeNetworkRules{}
	forwarding := &fakeForwarding{}
	for _, call := range []func() error{
		func() error { _, err := newNetworkOperations(nil, rules, forwarding); return err },
		func() error { _, err := newNetworkOperations(fake, nil, forwarding); return err },
		func() error { _, err := newNetworkOperations(fake, rules, nil); return err },
	} {
		if call() == nil {
			t.Fatal("newNetworkOperations accepted nil manager")
		}
	}
	backend, _, _, _ := networkBackendFixture()
	if backend.vnet == nil || backend.rules == nil || backend.forwarding == nil {
		t.Fatal("newNetworkOperations did not store managers")
	}
}

func TestNetworkBackendCreateInternalAndExternal(t *testing.T) {
	ctx := context.Background()
	backend, fakeVNet, rules, forwarding := networkBackendFixture()
	record := networkBackendRecord()
	record.Internal = true
	if err := backend.Create(ctx, record, nil); err != nil {
		t.Fatalf("internal Create error: %v", err)
	}
	if strings.Join(fakeVNet.ensureCalls, "|") != "harryabcdef|10.50.0.1/24" ||
		len(rules.applied) != 0 || forwarding.calls != 0 {
		t.Fatalf("internal calls ensure=%v rules=%v forwarding=%d",
			fakeVNet.ensureCalls, rules.applied, forwarding.calls)
	}
	backend, fakeVNet, rules, forwarding = networkBackendFixture()
	record.Internal = false
	if err := backend.Create(ctx, record, externalPolicy()); err != nil {
		t.Fatalf("external Create error: %v", err)
	}
	if len(rules.applied) != 1 || rules.applied[0] != "abcdef0123|em0|10.50.0.0/24" ||
		forwarding.calls != 1 || len(rules.removed) != 0 || len(fakeVNet.deleteCalls) != 0 {
		t.Fatalf("external calls ensure=%v apply=%v forward=%d remove=%v delete=%v",
			fakeVNet.ensureCalls, rules.applied, forwarding.calls, rules.removed, fakeVNet.deleteCalls)
	}
}

func TestNetworkBackendCreateValidationAndRollback(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	backend, _, _, _ := networkBackendFixture()
	if err := backend.Create(canceled, networkBackendRecord(), externalPolicy()); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("canceled Create = %v", err)
	}
	for _, mutate := range []func(*vnet.NetworkRecord){
		func(r *vnet.NetworkRecord) { r.Subnet = "bad" },
		func(r *vnet.NetworkRecord) { r.Gateway = "bad" },
	} {
		record := networkBackendRecord()
		mutate(&record)
		if err := backend.Create(ctx, record, externalPolicy()); err == nil {
			t.Fatal("Create accepted invalid record")
		} else if !errors.Is(err, network.ErrInvalidBlock) && !errors.Is(err, network.ErrInvalidGateway) {
			t.Fatalf("Create invalid error = %v", err)
		}
	}
	record := networkBackendRecord()
	if err := backend.Create(ctx, record, &helper.Policy{
		Version: helper.PolicyVersion,
	}); errorDetailCode(t, err) != protocol.CodeUnauthorized {
		t.Fatalf("Create external without interface = %v", err)
	}
	boom := errors.New("boom")
	backend, fakeVNet, rules, forwarding := networkBackendFixture()
	fakeVNet.ensureErr = boom
	if err := backend.Create(ctx, record, externalPolicy()); !errors.Is(err, boom) {
		t.Fatalf("Create bridge error = %v", err)
	}
	backend, fakeVNet, rules, forwarding = networkBackendFixture()
	rules.applyErr = boom
	if err := backend.Create(ctx, record, externalPolicy()); !errors.Is(err, boom) {
		t.Fatalf("Create rules error = %v", err)
	}
	if len(rules.removed) != 1 || len(fakeVNet.deleteCalls) != 1 || forwarding.calls != 0 {
		t.Fatalf("rules rollback removed=%v delete=%v forwarding=%d",
			rules.removed, fakeVNet.deleteCalls, forwarding.calls)
	}
	backend, fakeVNet, rules, forwarding = networkBackendFixture()
	forwarding.err = boom
	if err := backend.Create(ctx, record, externalPolicy()); !errors.Is(err, boom) {
		t.Fatalf("Create forwarding error = %v", err)
	}
	if len(rules.removed) != 1 || len(fakeVNet.deleteCalls) != 1 {
		t.Fatalf("forwarding rollback removed=%v delete=%v", rules.removed, fakeVNet.deleteCalls)
	}
}

func TestNetworkBackendRemove(t *testing.T) {
	ctx := context.Background()
	backend, fakeVNet, rules, _ := networkBackendFixture()
	record := networkBackendRecord()
	record.Internal = true
	if err := backend.Remove(ctx, record, nil); err != nil {
		t.Fatalf("internal Remove error: %v", err)
	}
	if len(rules.removed) != 0 || len(fakeVNet.deleteCalls) != 1 {
		t.Fatalf("internal remove rules=%v delete=%v", rules.removed, fakeVNet.deleteCalls)
	}
	backend, fakeVNet, rules, _ = networkBackendFixture()
	record.Internal = false
	if err := backend.Remove(ctx, record, externalPolicy()); err != nil {
		t.Fatalf("external Remove error: %v", err)
	}
	if len(rules.removed) != 1 || rules.removed[0] != "abcdef0123" || len(fakeVNet.deleteCalls) != 1 {
		t.Fatalf("external remove rules=%v delete=%v", rules.removed, fakeVNet.deleteCalls)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := backend.Remove(canceled, record, externalPolicy()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Remove = %v", err)
	}
	boom := errors.New("boom")
	backend, fakeVNet, rules, _ = networkBackendFixture()
	rules.removeErr = boom
	if err := backend.Remove(ctx, record, externalPolicy()); !errors.Is(err, boom) {
		t.Fatalf("Remove rules error = %v", err)
	}
	if len(fakeVNet.deleteCalls) != 0 {
		t.Fatal("Remove deleted bridge after rules failure")
	}
	backend, fakeVNet, rules, _ = networkBackendFixture()
	fakeVNet.deleteErr = boom
	if err := backend.Remove(ctx, record, externalPolicy()); !errors.Is(err, boom) {
		t.Fatalf("Remove delete error = %v", err)
	}
}

func TestNetworkBackendAttachDetach(t *testing.T) {
	ctx := context.Background()
	backend, fakeVNet, _, _ := networkBackendFixture()
	network := networkBackendRecord()
	membership := vnet.NetworkMembership{EpairHost: "hvabcdef01a", EpairJail: "hvabcdef01b"}
	if err := backend.Attach(ctx, network, membership); err != nil {
		t.Fatalf("Attach error: %v", err)
	}
	if len(fakeVNet.attachCalls) != 1 ||
		fakeVNet.attachCalls[0] != "harryabcdef|hvabcdef01a|hvabcdef01b" {
		t.Fatalf("attach calls = %v", fakeVNet.attachCalls)
	}
	if err := backend.Detach(ctx, network, membership); err != nil {
		t.Fatalf("Detach error: %v", err)
	}
	if len(fakeVNet.detachCalls) != 1 || fakeVNet.detachCalls[0] != "harryabcdef|hvabcdef01a" {
		t.Fatalf("detach calls = %v", fakeVNet.detachCalls)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := backend.Attach(canceled, network, membership); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Attach = %v", err)
	}
	if err := backend.Detach(canceled, network, membership); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Detach = %v", err)
	}
	boom := errors.New("boom")
	backend, fakeVNet, _, _ = networkBackendFixture()
	fakeVNet.attachErr, fakeVNet.detachErr = boom, boom
	if err := backend.Attach(ctx, network, membership); !errors.Is(err, boom) {
		t.Fatalf("Attach error = %v", err)
	}
	if err := backend.Detach(ctx, network, membership); !errors.Is(err, boom) {
		t.Fatalf("Detach error = %v", err)
	}
}
