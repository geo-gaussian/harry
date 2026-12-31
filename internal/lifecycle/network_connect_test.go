package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func createNetworkFixture(
	t *testing.T, networks []NetworkSpec, publish []string,
) (*runFixture, *fakeNetworkManager, jail.Jail) {
	t.Helper()
	fixture, manager := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = networks
	fixture.options.Publish = publish
	fixture.runner.WithDefaults(fixture.options)
	record, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatal(err)
	}
	return fixture, manager, record
}

func TestConnectNetworkSuccessAndValidation(t *testing.T) {
	ctx := context.Background()
	fixture, manager, _ := createNetworkFixture(t, []NetworkSpec{{Name: "app"}}, nil)
	fixture.store.jails.Jails[0].Address = ""
	fixture.store.jails.Jails = append([]jail.Jail{{ID: "ffffffffff", Name: "other"}},
		fixture.store.jails.Jails...)
	before := len(manager.connects)
	updated, err := fixture.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{
		IPAddress: "10.60.0.33", Aliases: []string{"alias"},
	})
	if err != nil || len(updated.Networks) != 2 || updated.Address != "10.60.0.33" ||
		updated.Networks[1].NetworkName != "db" || len(manager.connects) != before+1 ||
		manager.connects[before].JailID != updated.ID || manager.connects[before].JailName != "demo" ||
		manager.connects[before].IPAddress != "10.60.0.33" ||
		strings.Join(manager.connects[before].Aliases, ",") != "alias" {
		t.Fatalf("ConnectNetwork = %+v, %v connects=%+v", updated, err, manager.connects)
	}
	noManager := newRunFixture(t)
	if _, err := noManager.runner.ConnectNetwork(ctx, "demo", "app", NetworkConnectOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("no manager connect = %v", err)
	}
	for _, network := range []string{"", " app"} {
		if _, err := fixture.runner.ConnectNetwork(ctx, "demo", network, NetworkConnectOptions{}); !errors.Is(
			err, ErrInvalidOptions) {
			t.Fatalf("invalid network %q = %v", network, err)
		}
	}
	for _, address := range []string{"bad", "10.50.0.010", "::1"} {
		if _, err := fixture.runner.ConnectNetwork(ctx, "demo", "db",
			NetworkConnectOptions{IPAddress: address}); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("invalid address %q = %v", address, err)
		}
	}
	fixture.runner.WithReconciler(&stubReconciler{err: errors.New("reconcile")})
	if _, err := fixture.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "reconcile") {
		t.Fatalf("connect reconcile error = %v", err)
	}
	fixture.runner.WithReconciler(nil)
	if _, err := fixture.runner.ConnectNetwork(ctx, "missing", "db", NetworkConnectOptions{}); !errors.Is(
		err, ErrJailNotFound) {
		t.Fatalf("connect missing jail = %v", err)
	}
	fixture.store.jails.Jails[1].NetworkMode = jail.NetworkLoopbackAlias
	fixture.store.jails.Jails[1].Networks = nil
	if _, err := fixture.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); !errors.Is(
		err, ErrInvalidOptions) || !errors.Is(err, jail.ErrLegacyLoopback) {
		t.Fatalf("connect legacy loopback = %v", err)
	}
}

func TestConnectNetworkHelperAndStateFailures(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	newFixture := func(t *testing.T) (*runFixture, *fakeNetworkManager) {
		f, m, _ := createNetworkFixture(t, []NetworkSpec{{Name: "app"}}, nil)
		return f, m
	}
	f, m := newFixture(t)
	m.connectHook = func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, boom
	}
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); !errors.Is(err, boom) {
		t.Fatalf("helper connect error = %v", err)
	}
	if err := (&Runner{}).rollbackNetworkConnect(ctx, "abcdef0123", "a1b2c3d4e5", boom); !errors.Is(
		err, boom) {
		t.Fatalf("nil manager rollback = %v", err)
	}
	f, m = newFixture(t)
	f.store.lockErrAt = f.store.lockCalls + 1
	f.store.lockErr = boom
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "locking state") || len(m.disconnects) != 1 {
		t.Fatalf("connect lock error = %v disconnects=%v", err, m.disconnects)
	}
	f, m = newFixture(t)
	f.store.lockErrAt = f.store.lockCalls + 1
	f.store.lockErr = boom
	m.disconnectErr = errors.New("rollback")
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "rolling back network membership") {
		t.Fatalf("connect rollback failure = %v", err)
	}
	f, _ = newFixture(t)
	f.store.loadJailsAt = map[int]error{f.store.lockCalls + 1: boom}
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("connect load error = %v", err)
	}
	f, m = newFixture(t)
	m.connectHook = func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		return vnet.NetworkRecord{ID: "abcdef0123", Name: "app"},
			vnet.NetworkMembership{
				NetworkID: "abcdef0123", JailID: "a1b2c3d4e5", IPAddress: "10.50.0.9",
				EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
			}, nil
	}
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "app", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "already records network") {
		t.Fatalf("connect duplicate endpoint = %v", err)
	}
	f, _ = newFixture(t)
	f.store.saveJailsErr = boom
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); err == nil ||
		!strings.Contains(err.Error(), "saving connected jail") {
		t.Fatalf("connect save error = %v", err)
	}
	f, _ = newFixture(t)
	f.store.jailsOnLoad = map[int]state.JailsFile{
		f.store.lockCalls + 1: {SchemaVersion: state.JailsSchemaVersion},
	}
	if _, err := f.runner.ConnectNetwork(ctx, "demo", "db", NetworkConnectOptions{}); !errors.Is(
		err, ErrJailNotFound) {
		t.Fatalf("connect disappeared record = %v", err)
	}
}

func TestDisconnectNetworkSuccessAndValidation(t *testing.T) {
	ctx := context.Background()
	fixture, manager, record := createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	fixture.store.jails.Jails = append([]jail.Jail{{ID: "ffffffffff", Name: "other"}},
		fixture.store.jails.Jails...)
	updated, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false)
	if err != nil || len(updated.Networks) != 1 || updated.Networks[0].NetworkName != "app" ||
		updated.Address != "10.50.0.2" || len(manager.disconnects) != 1 ||
		manager.disconnects[0] != "1234567890/"+record.ID || manager.disconnectForces[0] {
		t.Fatalf("DisconnectNetwork = %+v, %v disconnects=%v", updated, err, manager.disconnects)
	}
	before := len(manager.disconnects)
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); !errors.Is(
		err, ErrInvalidOptions) || len(manager.disconnects) != before {
		t.Fatalf("disconnect last network = %v calls=%v", err, manager.disconnects)
	}
	fixture, manager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	switched, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true)
	if err != nil || len(switched.Networks) != 1 || switched.Networks[0].NetworkName != "db" ||
		switched.Address != "10.60.0.2" || !manager.disconnectForces[0] {
		t.Fatalf("primary switch = %+v, %v", switched, err)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	before = len(manager.disconnects)
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", false); !errors.Is(
		err, ErrInvalidOptions) || !strings.Contains(err.Error(), "--force") ||
		len(manager.disconnects) != before {
		t.Fatalf("primary published disconnect = %v calls=%v", err, manager.disconnects)
	}
	noManager := newRunFixture(t)
	if _, err := noManager.runner.DisconnectNetwork(ctx, "demo", "app", false); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("no manager disconnect = %v", err)
	}
	for _, network := range []string{"", " app"} {
		if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", network, false); !errors.Is(
			err, ErrInvalidOptions) {
			t.Fatalf("invalid network %q = %v", network, err)
		}
	}
	fixture.runner.WithReconciler(&stubReconciler{err: errors.New("reconcile")})
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); err == nil ||
		!strings.Contains(err.Error(), "reconcile") {
		t.Fatalf("disconnect reconcile = %v", err)
	}
	fixture.runner.WithReconciler(nil)
	if _, err := fixture.runner.DisconnectNetwork(ctx, "missing", "db", false); !errors.Is(
		err, ErrJailNotFound) {
		t.Fatalf("disconnect missing jail = %v", err)
	}
	fixture.store.jails.Jails[0].NetworkMode = jail.NetworkLoopbackAlias
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); !errors.Is(
		err, ErrInvalidOptions) || !errors.Is(err, jail.ErrLegacyLoopback) {
		t.Fatalf("disconnect legacy loopback = %v", err)
	}
}

func TestDisconnectNetworkRewriteAndNotFound(t *testing.T) {
	ctx := context.Background()
	fixture, manager, _ := createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	before := len(manager.disconnects)
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "missing", false); !errors.Is(
		err, ErrInvalidOptions) || len(manager.disconnects) != before {
		t.Fatalf("disconnect absent membership = %v calls=%v", err, manager.disconnects)
	}
	manager.disconnectErr = errors.New("force disconnect")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "missing", true); !errors.Is(
		err, manager.disconnectErr) || len(manager.disconnects) != before+1 {
		t.Fatalf("forced absent disconnect error = %v", err)
	}
	manager.disconnectErr = nil
	unchanged, err := fixture.runner.DisconnectNetwork(ctx, "demo", "missing", true)
	if err != nil || len(unchanged.Networks) != 2 || len(manager.disconnects) != before+2 ||
		!manager.disconnectForces[before+1] || manager.disconnects[before+1] != "missing/"+unchanged.ID {
		t.Fatalf("forced absent disconnect = %+v, %v calls=%v", unchanged, err, manager.disconnects)
	}
	manager.disconnectErr = errors.New("helper disconnect")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); !errors.Is(
		err, manager.disconnectErr) {
		t.Fatalf("helper disconnect error = %v", err)
	}
	manager.disconnectErr = nil
	fixture.store.lockErrAt = fixture.store.lockCalls + 1
	fixture.store.lockErr = errors.New("lock")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); err == nil ||
		!strings.Contains(err.Error(), "locking state") {
		t.Fatalf("disconnect lock error = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	fixture.store.lockErrAt = fixture.store.lockCalls + 1
	fixture.store.lockErr = errors.New("lock")
	manager.connectHook = func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, errors.New("restore")
	}
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); err == nil ||
		!strings.Contains(err.Error(), "restoring network membership") {
		t.Fatalf("disconnect restore failure = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	fixture.store.loadJailsAt = map[int]error{fixture.store.lockCalls + 1: errors.New("load")}
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); err == nil ||
		!strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("disconnect load error = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	manager.connectHook = func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, errors.New("restore")
	}
	fixture.store.saveJailsErr = errors.New("save")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); err == nil ||
		!strings.Contains(err.Error(), "saving disconnected jail") ||
		!strings.Contains(err.Error(), "restoring network membership") {
		t.Fatalf("disconnect save error = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}, {Name: "db"}}, nil)
	fixture.store.jailsOnLoad = map[int]state.JailsFile{
		fixture.store.lockCalls + 1: {SchemaVersion: state.JailsSchemaVersion},
	}
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "db", false); !errors.Is(
		err, ErrJailNotFound) {
		t.Fatalf("disconnect disappeared record = %v", err)
	}
}
