package ops

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type fakeNetworkBackend struct {
	createCalls []vnet.NetworkRecord
	removeCalls []vnet.NetworkRecord
	createErr   error
	removeErr   error
	onCreate    func()
	onRemove    func()
}

func (f *fakeNetworkBackend) Create(
	_ context.Context, record vnet.NetworkRecord, _ *helper.Policy,
) error {
	f.createCalls = append(f.createCalls, record)
	if f.onCreate != nil {
		f.onCreate()
	}
	return f.createErr
}

func (f *fakeNetworkBackend) Remove(
	_ context.Context, record vnet.NetworkRecord, _ *helper.Policy,
) error {
	f.removeCalls = append(f.removeCalls, record)
	if f.onRemove != nil {
		f.onRemove()
	}
	return f.removeErr
}

func (f *fakeNetworkBackend) Attach(context.Context, vnet.NetworkRecord, vnet.NetworkMembership) error {
	return nil
}

func (f *fakeNetworkBackend) Detach(context.Context, vnet.NetworkRecord, vnet.NetworkMembership) error {
	return nil
}

func networkOpsFixture(
	t *testing.T, backend networkBackend,
) (*Registry, *Framework, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.NetworkCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	framework.policy.Managed.PublishedInterfaces = []string{"em0"}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&NetworkHandler{backend: backend}).Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry, framework, dir
}

func setNetworkIDs(framework *Framework, ids ...string) {
	index := 0
	framework.newID = func() (string, error) {
		if index >= len(ids) {
			return "", errors.New("id")
		}
		id := ids[index]
		index++
		return id, nil
	}
}

func networkDispatch(
	t *testing.T, registry *Registry, ctx context.Context, uid uint32, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: uid, GID: 1001},
		registryRequest(operation, string(raw)))
}

func TestNetworkHandlerConstructionAndRegistration(t *testing.T) {
	if _, err := NewNetworkHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewNetworkHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewNetworkHandler = %v, %v", handler, err)
	}
	if backend, ok := handler.backend.(*networkOperations); !ok ||
		backend.vnet == nil || backend.rules == nil || backend.forwarding == nil {
		t.Fatalf("backend = %#v", handler.backend)
	}
	var nilHandler *NetworkHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&NetworkHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	registry, framework, _ := networkOpsFixture(t, &fakeNetworkBackend{})
	if err := (&NetworkHandler{backend: &fakeNetworkBackend{}}).Register(registry); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	call := &Call{Framework: framework, Request: registryRequest("network.create", `{"name":"x"}`)}
	if _, err := (*NetworkHandler)(nil).create(context.Background(), call); err == nil {
		t.Fatal("nil handler create accepted")
	}
	if _, err := (&NetworkHandler{}).create(context.Background(), call); err == nil {
		t.Fatal("empty handler create accepted")
	}
}

func TestNetworkHandlerCreateInspectListRemove(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, framework, dir := networkOpsFixture(t, backend)
	setNetworkIDs(framework, "abcdef0123", "1111111111", "1234567890", "2222222222", "3333333333")
	result, err := networkDispatch(t, registry, ctx, 1000, "network.create", helper.NetworkCreateParams{
		Name: "app", Internal: true,
	})
	if err != nil {
		t.Fatalf("create app error: %v", err)
	}
	app := result.(helper.NetworkResult).Network
	if app.ID != "abcdef0123" || app.Name != "app" || app.Bridge != "harryabcdef01" ||
		app.Subnet != "10.0.0.0/24" || app.Gateway != "10.0.0.1" || app.OwnerUID != 1000 ||
		!app.Internal {
		t.Fatalf("app = %+v", app)
	}
	result, err = networkDispatch(t, registry, ctx, 1000, "network.create", helper.NetworkCreateParams{
		Name: "ext", Subnet: "10.60.0.0/24", Gateway: "10.60.0.1", Labels: map[string]string{"env": "test"},
	})
	if err != nil {
		t.Fatalf("create ext error: %v", err)
	}
	ext := result.(helper.NetworkResult).Network
	if ext.ID != "1234567890" || ext.Gateway != "10.60.0.1" || ext.Internal {
		t.Fatalf("ext = %+v", ext)
	}
	if len(backend.createCalls) != 2 {
		t.Fatalf("create calls = %+v", backend.createCalls)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, helper.JournalsDirName)); err != nil || len(entries) != 0 {
		t.Fatalf("journals after create = %v, %v", entries, err)
	}
	if err := framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		return AddOwnership(file, validRecord())
	}); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		uid  uint32
		refs []string
		want int
	}{
		{1000, []string{"app", "1234567890"}, 2},
		{0, []string{"app"}, 1},
		{2000, []string{"app"}, 0},
	} {
		var result any
		if testCase.uid == 2000 {
			result, err = networkDispatch(t, registry, ctx, testCase.uid, "network.list",
				helper.NetworkListParams{})
		} else {
			result, err = networkDispatch(t, registry, ctx, testCase.uid, "network.inspect",
				helper.NetworkInspectParams{Refs: testCase.refs})
		}
		if testCase.uid == 2000 {
			if err != nil || len(result.(helper.NetworkListResult).Networks) != testCase.want {
				t.Fatalf("foreign list = %+v, %v", result, err)
			}
			if _, err := networkDispatch(t, registry, ctx, testCase.uid, "network.inspect",
				helper.NetworkInspectParams{Refs: testCase.refs}); errorDetailCode(t, err) != protocol.CodeNotFound {
				t.Fatalf("foreign inspect error = %v", err)
			}
			continue
		}
		if err != nil || len(result.(helper.NetworkInspectResult).Networks) != testCase.want {
			t.Fatalf("inspect uid %d = %+v, %v", testCase.uid, result, err)
		}
	}
	list, err := networkDispatch(t, registry, ctx, 1000, "network.list", helper.NetworkListParams{})
	if err != nil {
		t.Fatal(err)
	}
	networks := list.(helper.NetworkListResult).Networks
	if len(networks) != 2 || networks[0].Name != "app" || networks[1].Name != "ext" {
		t.Fatalf("list = %+v", networks)
	}
	removed, err := networkDispatch(t, registry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "ext"})
	if err != nil || removed.(helper.NetworkResult).Network.ID != ext.ID || len(backend.removeCalls) != 1 {
		t.Fatalf("remove ext = %+v, %v calls=%+v", removed, err, backend.removeCalls)
	}
	loaded, err := framework.State().LoadNetworks()
	if err != nil || len(loaded.Networks) != 1 || loaded.Networks[0].ID != app.ID {
		t.Fatalf("networks after remove = %+v, %v", loaded, err)
	}
	for _, testCase := range []struct {
		name string
		op   string
		raw  string
		code protocol.ErrorCode
	}{
		{"create decode", "network.create", `{"extra":true}`, protocol.CodeUnknownField},
		{"inspect decode", "network.inspect", `{"extra":true}`, protocol.CodeUnknownField},
		{"inspect empty", "network.inspect", `{"refs":[]}`, protocol.CodeInvalidArgument},
		{"inspect bad ref", "network.inspect", `{"refs":[" app"]}`, protocol.CodeInvalidArgument},
		{"inspect missing", "network.inspect", `{"refs":["missing"]}`, protocol.CodeNotFound},
		{"list decode", "network.list", `{"extra":true}`, protocol.CodeUnknownField},
		{"remove decode", "network.remove", `{"extra":true}`, protocol.CodeUnknownField},
		{"remove bad ref", "network.remove", `{"ref":" app"}`, protocol.CodeInvalidArgument},
		{"remove missing", "network.remove", `{"ref":"missing"}`, protocol.CodeNotFound},
		{"remove foreign", "network.remove", `{"ref":"app"}`, protocol.CodeNotOwner},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			uid := uint32(1000)
			if testCase.name == "remove foreign" {
				uid = 2000
			}
			_, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: uid},
				registryRequest(testCase.op, testCase.raw))
			if errorDetailCode(t, err) != testCase.code {
				t.Fatalf("error = %v, want %s", err, testCase.code)
			}
		})
	}
}

func TestNetworkHandlerCreateErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, framework, dir := networkOpsFixture(t, backend)
	for _, params := range []helper.NetworkCreateParams{
		{Name: "x", Subnet: "bad"},
		{Name: "bad", Subnet: "10.50.0.0/24", Driver: "host"},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, "network.create", params); err == nil {
			t.Fatal("create accepted invalid params")
		}
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "x", Subnet: "192.168.0.0/24"}); errorDetailCode(
		t, err) != protocol.CodeUnauthorized {
		t.Fatalf("unmanaged subnet error = %v", err)
	}
	setNetworkIDs(framework, "abcdef0123", "1111111111")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "app", Subnet: "10.50.0.0/24"}); err != nil {
		t.Fatal(err)
	}
	setNetworkIDs(framework, "1234567890", "2222222222")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "app", Subnet: "10.60.0.0/24"}); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("duplicate name error = %v", err)
	}
	setNetworkIDs(framework, "2345678901", "3333333333")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "overlap", Subnet: "10.50.0.0/25"}); errorDetailCode(
		t, err) != protocol.CodeConflict {
		t.Fatalf("overlap error = %v", err)
	}
	before := len(backend.createCalls)
	failRegistry, failFramework, _ := networkOpsFixture(t, backend)
	failFramework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := networkDispatch(t, failRegistry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "fail", Subnet: "10.50.0.0/24"}); err == nil {
		t.Fatal("create ignored id failure")
	}
	backend.createErr = errors.New("host")
	setNetworkIDs(framework, "3456789012", "4444444444")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "host", Subnet: "10.70.0.0/24"}); err == nil {
		t.Fatal("create ignored backend error")
	}
	backend.createErr = nil
	if len(backend.createCalls) != before+1 {
		t.Fatalf("backend create calls = %d, want %d", len(backend.createCalls), before+1)
	}
	if err := os.RemoveAll(filepath.Join(dir, helper.JournalsDirName)); err != nil {
		t.Fatal(err)
	}
	setNetworkIDs(framework, "4567890123", "5555555555")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "journal", Subnet: "10.71.0.0/24"}); err == nil {
		t.Fatal("create ignored journal save error")
	}
	if err := os.MkdirAll(filepath.Join(dir, helper.JournalsDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	conflictRegistry, conflictFramework, _ := networkOpsFixture(t, backend)
	setNetworkIDs(conflictFramework, "aaaaaaaaaa", "3333333333")
	if err := conflictFramework.State().SaveOwnership(helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records: []helper.OwnershipRecord{{
			ID: "aaaaaaaaaa", Kind: "network", Name: "conflict", OwnerUID: 1000,
			State: "active", CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, conflictRegistry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "conflict", Subnet: "10.72.0.0/24"}); err == nil {
		t.Fatal("create ignored ownership conflict")
	}
	networks, err := conflictFramework.State().LoadNetworks()
	if err != nil || len(networks.Networks) != 0 {
		t.Fatalf("rollback networks = %+v, %v", networks, err)
	}
	backup := &fakeNetworkBackend{}
	backupRegistry, backupFramework, backupDir := networkOpsFixture(t, backup)
	setNetworkIDs(backupFramework, "bbbbbbbbbb", "4444444444")
	backup.onCreate = func() {
		_ = os.WriteFile(filepath.Join(backupDir, helper.NetworksFileName), []byte("{"), 0o600)
	}
	if _, err := networkDispatch(t, backupRegistry, context.Background(), 1000, "network.create",
		helper.NetworkCreateParams{Name: "backup", Subnet: "10.73.0.0/24"}); err == nil {
		t.Fatal("create ignored network state save error")
	}
	if len(backup.removeCalls) != 1 {
		t.Fatalf("rollback remove calls = %+v", backup.removeCalls)
	}
}

func TestNetworkCreateReplaceDefault(t *testing.T) {
	ctx := context.Background()
	record := func(id, name, subnet string, owner uint32) vnet.NetworkRecord {
		prefix, _ := netip.ParsePrefix(subnet)
		return vnet.NetworkRecord{
			ID: id, Name: name, Driver: vnet.DriverBridge, Subnet: subnet,
			Gateway: prefix.Masked().Addr().Next().String(), Bridge: "harry" + id[:8],
			OwnerUID: owner, CreatedAt: fixedOpsTime(),
		}
	}
	ownership := func(records ...vnet.NetworkRecord) helper.OwnershipFile {
		file := helper.OwnershipFile{SchemaVersion: helper.HelperStateVersion}
		for _, record := range records {
			file.Records = append(file.Records, helper.OwnershipRecord{
				ID: record.ID, Kind: "network", Name: record.Name, OwnerUID: record.OwnerUID,
				State: "active", CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
			})
		}
		return file
	}
	setup := func(t *testing.T, records ...vnet.NetworkRecord) (
		*Registry, *Framework, *fakeNetworkBackend,
	) {
		t.Helper()
		backend := &fakeNetworkBackend{}
		registry, framework, _ := networkOpsFixture(t, backend)
		if err := framework.State().SaveNetworks(helper.NetworksFile{
			SchemaVersion: helper.HelperStateVersion, Networks: records,
		}); err != nil {
			t.Fatal(err)
		}
		if err := framework.State().SaveOwnership(ownership(records...)); err != nil {
			t.Fatal(err)
		}
		setNetworkIDs(framework, "1111111111", "2222222222")
		return registry, framework, backend
	}
	t.Run("invalid name", func(t *testing.T) {
		registry, _, backend := setup(t)
		_, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "app", Subnet: "10.50.0.0/24", ReplaceDefault: true})
		if errorDetailCode(t, err) != protocol.CodeInvalidArgument || len(backend.createCalls) != 0 {
			t.Fatalf("invalid replace = %v creates=%+v", err, backend.createCalls)
		}
	})
	t.Run("foreign owner", func(t *testing.T) {
		registry, _, _ := setup(t, record("abcdef0123", "harry", "10.50.0.0/24", 2000))
		_, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.60.0.0/24", ReplaceDefault: true})
		if errorDetailCode(t, err) != protocol.CodeNotOwner {
			t.Fatalf("foreign replace = %v", err)
		}
	})
	t.Run("same subnet external", func(t *testing.T) {
		existing := record("abcdef0123", "harry", "10.50.0.0/24", 1000)
		registry, _, backend := setup(t, existing)
		result, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.50.0.0/24", ReplaceDefault: true})
		if err != nil || result.(helper.NetworkResult).Network.ID != existing.ID ||
			len(backend.createCalls) != 0 || len(backend.removeCalls) != 0 {
			t.Fatalf("same subnet replace = %+v, %v creates=%+v", result, err, backend.createCalls)
		}
	})
	t.Run("same subnet internal", func(t *testing.T) {
		existing := record("abcdef0123", "harry", "10.50.0.0/24", 1000)
		existing.Internal = true
		registry, _, _ := setup(t, existing)
		_, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.50.0.0/24", ReplaceDefault: true})
		if errorDetailCode(t, err) != protocol.CodeInvalidArgument {
			t.Fatalf("internal replace = %v", err)
		}
	})
	t.Run("busy mismatch", func(t *testing.T) {
		existing := record("abcdef0123", "harry", "10.50.0.0/24", 1000)
		existing.Memberships = runtimeNetworkRecord().Memberships
		registry, _, _ := setup(t, existing)
		_, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.60.0.0/24", ReplaceDefault: true})
		if errorDetailCode(t, err) != protocol.CodeConflict {
			t.Fatalf("busy replace = %v", err)
		}
	})
	t.Run("replace unused", func(t *testing.T) {
		other := record("aaaaaaaaaa", "other", "10.70.0.0/24", 1000)
		old := record("abcdef0123", "harry", "10.50.0.0/24", 1000)
		registry, framework, backend := setup(t, other, old)
		result, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.60.0.0/24", ReplaceDefault: true})
		if err != nil || result.(helper.NetworkResult).Network.ID != "1111111111" ||
			len(backend.removeCalls) != 1 || backend.removeCalls[0].ID != old.ID ||
			len(backend.createCalls) != 1 || backend.createCalls[0].Subnet != "10.60.0.0/24" {
			t.Fatalf("replace unused = %+v, %v remove=%+v create=%+v",
				result, err, backend.removeCalls, backend.createCalls)
		}
		networks, err := framework.State().LoadNetworks()
		if err != nil || len(networks.Networks) != 2 ||
			networks.Networks[0].ID != other.ID || networks.Networks[1].ID != "1111111111" {
			t.Fatalf("networks after replace = %+v, %v", networks, err)
		}
	})
	t.Run("remove failure", func(t *testing.T) {
		old := record("abcdef0123", "harry", "10.50.0.0/24", 1000)
		registry, _, backend := setup(t, old)
		backend.removeErr = errors.New("remove")
		_, err := networkDispatch(t, registry, ctx, 1000, "network.create",
			helper.NetworkCreateParams{Name: "harry", Subnet: "10.60.0.0/24", ReplaceDefault: true})
		if errorDetailCode(t, err) != protocol.CodeInternal || len(backend.createCalls) != 0 {
			t.Fatalf("replace remove failure = %v creates=%+v", err, backend.createCalls)
		}
	})
}

func fixedOpsTime() time.Time {
	return time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
}

func TestNetworkHandlerRemoveErrorsAndStateRollback(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, framework, dir := networkOpsFixture(t, backend)
	setNetworkIDs(framework, "abcdef0123", "1111111111", "1234567890", "2222222222",
		"3333333333", "4444444444")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "app", Subnet: "10.50.0.0/24", Internal: true}); err != nil {
		t.Fatal(err)
	}
	backend.removeErr = errors.New("host")
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored backend error")
	}
	backend.removeErr = nil
	backend.onRemove = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored ownership save error")
	}
	loaded, err := framework.State().LoadNetworks()
	if err != nil || len(loaded.Networks) != 1 {
		t.Fatalf("reverted networks = %+v, %v", loaded, err)
	}
	backend.onRemove = nil
	if err := framework.State().SaveOwnership(helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records: []helper.OwnershipRecord{{
			ID: "abcdef0123", Kind: "network", Name: "app", OwnerUID: 1000,
			State: "active", CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	backend.onRemove = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600)
	}
	if _, err := networkDispatch(t, registry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored networks save error")
	}
	backend.onRemove = nil
	defaultBackend := &fakeNetworkBackend{}
	defaultRegistry, defaultFramework, _ := networkOpsFixture(t, defaultBackend)
	setNetworkIDs(defaultFramework, "cccccccccc", "5555555555")
	if _, err := networkDispatch(t, defaultRegistry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "harry", Subnet: "10.74.0.0/24", Internal: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, defaultRegistry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "harry"}); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("default network remove = %v", err)
	}
	memberRegistry, memberFramework, _ := networkOpsFixture(t, backend)
	setNetworkIDs(memberFramework, "dddddddddd", "6666666666")
	if _, err := networkDispatch(t, memberRegistry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "joined", Subnet: "10.75.0.0/24", Internal: true}); err != nil {
		t.Fatal(err)
	}
	member := vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: "dddddddddd", JailID: "aaaaaaaaaa", OwnerUID: 1000,
		IPAddress: "10.75.0.10", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}
	if err := memberFramework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
		file.Networks[0].Memberships = append(file.Networks[0].Memberships, member)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, memberRegistry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "joined"}); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("member network remove = %v", err)
	}
}

func TestNetworkOperationErrorMapping(t *testing.T) {
	if networkOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if networkOperationError(detail) != detail {
		t.Fatal("detail not passed through")
	}
	plain := errors.New("plain")
	for _, testCase := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{context.Canceled, ""},
		{vnet.ErrInvalidNetwork, protocol.CodeInvalidArgument},
		{vnet.ErrOverlap, protocol.CodeConflict},
		{vnet.ErrUnmanagedSubnet, protocol.CodeUnauthorized},
		{network.ErrPFDisabled, protocol.CodeUnavailable},
		{plain, protocol.CodeInternal},
	} {
		err := networkOperationError(testCase.err)
		if testCase.code == "" {
			if !errors.Is(err, testCase.err) {
				t.Fatalf("context map = %v", err)
			}
			continue
		}
		if errorDetailCode(t, err) != testCase.code {
			t.Fatalf("map %v = %v", testCase.err, err)
		}
	}
	if _, err := withNetworkLock(context.Background(), nil, nil, nil); err == nil {
		t.Fatal("nil call lock accepted")
	}
}

func TestNetworkHandlerStateErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeNetworkBackend{}
	registry, framework, dir := networkOpsFixture(t, backend)
	setNetworkIDs(framework, "abcdef0123", "1111111111")
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		op   string
		data any
	}{
		{"network.create", helper.NetworkCreateParams{Name: "app", Subnet: "10.50.0.0/24"}},
		{"network.inspect", helper.NetworkInspectParams{Refs: []string{"app"}}},
		{"network.list", helper.NetworkListParams{}},
	} {
		if _, err := networkDispatch(t, registry, ctx, 1000, testCase.op, testCase.data); err == nil {
			t.Fatalf("%s ignored corrupt networks", testCase.op)
		}
	}
	_, framework2, dir2 := networkOpsFixture(t, &fakeNetworkBackend{})
	if err := os.WriteFile(filepath.Join(dir2, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	registry2, _ := NewRegistry(framework2)
	_ = (&NetworkHandler{backend: backend}).Register(registry2)
	if _, err := networkDispatch(t, registry2, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored corrupt ownership")
	}
	if err := framework2.State().SaveOwnership(helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records: []helper.OwnershipRecord{{
			ID: "abcdef0123", Kind: "network", Name: "app", OwnerUID: 1000,
			State: "active", CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, registry2, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored corrupt networks")
	}
	if err := framework2.State().SaveNetworks(helper.NetworksFile{}); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, registry2, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); errorDetailCode(t, err) != protocol.CodeInternal {
		t.Fatalf("inconsistent remove = %v", err)
	}
	journalRegistry, journalFramework, journalDir := networkOpsFixture(t, &fakeNetworkBackend{})
	setNetworkIDs(journalFramework, "abcdef0123", "1111111111")
	if _, err := networkDispatch(t, journalRegistry, ctx, 1000, "network.create",
		helper.NetworkCreateParams{Name: "app", Subnet: "10.50.0.0/24", Internal: true}); err != nil {
		t.Fatal(err)
	}
	setNetworkIDs(journalFramework, "2222222222")
	if err := os.RemoveAll(filepath.Join(journalDir, helper.JournalsDirName)); err != nil {
		t.Fatal(err)
	}
	if _, err := networkDispatch(t, journalRegistry, ctx, 1000, "network.remove",
		helper.NetworkRemoveParams{Ref: "app"}); err == nil {
		t.Fatal("remove ignored journal save error")
	}
}
