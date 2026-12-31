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

func TestVNETPrimaryNetworkPublishingAndInternalRejection(t *testing.T) {
	ctx := context.Background()
	fixture, manager := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = []NetworkSpec{{Name: "app"}, {Name: "db"}}
	fixture.options.Publish = []string{"8080:80"}
	fixture.runner.WithDefaults(fixture.options)
	record, err := fixture.runner.Run(ctx, "freebsd:14.5-RELEASE", fixture.options)
	if err != nil || record.State != jail.StateRunning || len(fixture.redirects.applied) != 1 ||
		fixture.redirects.applied[0].JailIP != "10.50.0.2" || len(manager.connects) != 2 {
		t.Fatalf("VNET Run = %+v, %v redirects=%+v", record, err, fixture.redirects.applied)
	}
	if fixture.redirects.applied[0].JailIP == record.Networks[1].IPAddress {
		t.Fatal("redirect used the secondary network address")
	}
	internal := func() (*runFixture, *fakeNetworkManager) {
		f, m := newVnetFixture(t)
		f.options.Name = "demo"
		f.options.Networks = []NetworkSpec{{Name: "app"}}
		f.options.Publish = []string{"8080:80"}
		f.runner.WithDefaults(f.options)
		m.inspectHook = func(refs []string) ([]vnet.NetworkRecord, error) {
			return []vnet.NetworkRecord{{ID: "abcdef0123", Name: "app", Internal: true}}, nil
		}
		return f, m
	}
	f, m := internal()
	if _, err := f.runner.Run(ctx, "freebsd:14.5-RELEASE", f.options); !errors.Is(err, ErrInvalidOptions) ||
		!errors.Is(err, ErrInternalNetworkPublishing) || len(m.connects) != 0 ||
		len(f.datasets.clones) != 0 || len(f.store.savedJails.Jails) != 0 ||
		len(f.store.savedPorts.Ports) != 0 || f.redirects.applies != 0 || f.jails.starts != 0 {
		t.Fatalf("internal Run = %v connects=%d clones=%v", err, len(m.connects), f.datasets.clones)
	}
	f, _ = internal()
	if _, err := f.runner.Create(ctx, "freebsd:14.5-RELEASE", f.options); !errors.Is(err,
		ErrInternalNetworkPublishing) || len(f.datasets.clones) != 0 {
		t.Fatalf("internal Create = %v", err)
	}
	notFound, notFoundManager := newVnetFixture(t)
	notFound.options.Networks = []NetworkSpec{{Name: "app"}}
	notFound.options.Publish = []string{"8080:80"}
	notFound.runner.WithDefaults(notFound.options)
	notFoundManager.inspectHook = func([]string) ([]vnet.NetworkRecord, error) { return nil, nil }
	if _, err := notFound.runner.Create(ctx, "freebsd:14.5-RELEASE", notFound.options); !errors.Is(
		err, ErrInvalidOptions) || len(notFoundManager.connects) != 0 {
		t.Fatalf("missing inspected network = %v", err)
	}
	boom := errors.New("inspect")
	failInspect, failManager := newVnetFixture(t)
	failInspect.options.Networks = []NetworkSpec{{Name: "app"}}
	failInspect.options.Publish = []string{"8080:80"}
	failInspect.runner.WithDefaults(failInspect.options)
	failManager.inspectErr = boom
	if _, err := failInspect.runner.Create(ctx, "freebsd:14.5-RELEASE", failInspect.options); !errors.Is(
		err, boom) || !strings.Contains(err.Error(), "inspecting primary network") ||
		len(failManager.connects) != 0 {
		t.Fatalf("inspect error = %v", err)
	}
	if err := (&Runner{}).requirePublishablePrimary(ctx, "app"); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("nil manager publication = %v", err)
	}
	secondary, secondaryManager := newVnetFixture(t)
	secondary.options.Name = "demo"
	secondary.options.Networks = []NetworkSpec{{Name: "app"}, {Name: "db"}}
	secondary.options.Publish = []string{"8080:80"}
	secondary.runner.WithDefaults(secondary.options)
	inspected := []string(nil)
	secondaryManager.inspectHook = func(refs []string) ([]vnet.NetworkRecord, error) {
		inspected = append(inspected, refs...)
		return []vnet.NetworkRecord{{ID: "abcdef0123", Name: "app"}}, nil
	}
	if _, err := secondary.runner.Create(ctx, "freebsd:14.5-RELEASE", secondary.options); err != nil ||
		strings.Join(inspected, ",") != "app" {
		t.Fatalf("secondary network Create = %v inspected=%v", err, inspected)
	}
}

func TestVNETStartPublishedValidation(t *testing.T) {
	ctx := context.Background()
	createPublished := func(t *testing.T) (*runFixture, *fakeNetworkManager) {
		t.Helper()
		fixture, manager := newVnetFixture(t)
		fixture.options.Name = "demo"
		fixture.options.Networks = []NetworkSpec{{Name: "app"}}
		fixture.options.Publish = []string{"8080:80"}
		fixture.runner.WithDefaults(fixture.options)
		if _, err := fixture.runner.Create(ctx, "freebsd:14.5-RELEASE", fixture.options); err != nil {
			t.Fatal(err)
		}
		return fixture, manager
	}
	fixture, manager := createPublished(t)
	manager.inspectHook = func([]string) ([]vnet.NetworkRecord, error) {
		return []vnet.NetworkRecord{{ID: "abcdef0123", Name: "app", Internal: true}}, nil
	}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(err,
		ErrInternalNetworkPublishing) || fixture.jails.starts != 0 || fixture.redirects.applies != 0 ||
		len(fixture.jails.unmounted) != 0 {
		t.Fatalf("internal Start = %v starts=%d", err, fixture.jails.starts)
	}
	manager.inspectHook = nil
	started, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{})
	if err != nil || len(started) != 1 || len(fixture.redirects.applied) != 1 ||
		fixture.redirects.applied[0].JailIP != "10.50.0.2" ||
		fixture.jails.params.PrimaryNetworkID != "abcdef0123" || !fixture.jails.params.PublishedPorts {
		t.Fatalf("published Start = %+v, %v redirects=%+v params=%+v",
			started, err, fixture.redirects.applied, fixture.jails.params)
	}
	invalid, invalidManager := createPublished(t)
	invalidManager.inspectErr = errors.New("inspect")
	if _, err := invalid.runner.Start(ctx, []string{"demo"}, StartOptions{}); err == nil ||
		!strings.Contains(err.Error(), "inspecting primary network") || invalid.jails.starts != 0 {
		t.Fatalf("inspect failure Start = %v", err)
	}
	noManager, _ := createPublished(t)
	noManager.runner.networks = nil
	if _, err := noManager.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) || noManager.jails.starts != 0 {
		t.Fatalf("start without network manager = %v", err)
	}
}

func TestDisconnectPrimaryPublishedCleanupAndRollback(t *testing.T) {
	ctx := context.Background()
	fixture, manager, _ := createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	fixture.store.ports.Ports = append(fixture.store.ports.Ports,
		state.PortAllocation{HostIP: "0.0.0.0", HostPort: 9090, JailPort: 90,
			Protocol: "tcp", JailID: "ffffffffff"})
	beforeConnects := len(manager.connects)
	updated, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true)
	if err != nil || len(updated.Ports) != 0 || updated.Address != "10.60.0.2" ||
		len(updated.Networks) != 1 || updated.Networks[0].NetworkName != "db" ||
		fixture.redirects.removes != 1 || len(fixture.store.ports.Ports) != 1 ||
		len(manager.connects) != beforeConnects {
		t.Fatalf("published disconnect = %+v, %v redirects=%+v ports=%+v",
			updated, err, fixture.redirects, fixture.store.ports)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	fixture.runner.redirects = nil
	beforeDisconnects := len(manager.disconnects)
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); !errors.Is(
		err, ErrInvalidOptions) || len(manager.disconnects) != beforeDisconnects {
		t.Fatalf("disconnect without pf adapter = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	beforeConnects = len(manager.connects)
	fixture.redirects.removeErr = errors.New("remove")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "removing pf rules") ||
		len(manager.connects) != beforeConnects+1 || len(fixture.store.ports.Ports) != 1 {
		t.Fatalf("remove redirect failure = %v connects=%v", err, manager.connects)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	beforeConnects = len(manager.connects)
	fixture.store.loadPortsAt = map[int]error{fixture.store.lockCalls + 1: errors.New("ports")}
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "loading port allocations") ||
		len(manager.connects) != beforeConnects+1 {
		t.Fatalf("load ports failure = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	beforeConnects = len(manager.connects)
	fixture.store.savePortsErr = errors.New("save ports")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "saving released port allocations") ||
		fixture.redirects.removes != 1 || fixture.redirects.applies != 1 ||
		len(manager.connects) != beforeConnects+1 || len(fixture.store.ports.Ports) != 1 {
		t.Fatalf("save ports failure = %v redirects=%+v", err, fixture.redirects)
	}
	fixture, _, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	fixture.store.savePortsErr = errors.New("save ports")
	fixture.redirects.applyErr = errors.New("restore")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "restoring pf rules") {
		t.Fatalf("restore redirect failure = %v", err)
	}
	fixture, manager, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	beforeConnects = len(manager.connects)
	fixture.store.saveJailsErr = errors.New("save jails")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "saving disconnected jail") ||
		len(fixture.store.ports.Ports) != 1 || fixture.redirects.applies != 1 ||
		len(manager.connects) != beforeConnects+1 || len(fixture.store.jails.Jails[0].Ports) != 1 {
		t.Fatalf("save jails failure = %v ports=%+v", err, fixture.store.ports)
	}
	fixture, _, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	fixture.store.saveJailsErr = errors.New("save jails")
	fixture.store.savePortsAt = fixture.store.portsSaves + 2
	fixture.store.savePortsErr = errors.New("restore ports")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "restoring port allocations") {
		t.Fatalf("restore ports failure = %v", err)
	}
	fixture, _, _ = createNetworkFixture(t,
		[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
	fixture.store.saveJailsErr = errors.New("save jails")
	fixture.redirects.applyErr = errors.New("restore redirects")
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); err == nil ||
		!strings.Contains(err.Error(), "restoring pf rules") {
		t.Fatalf("save jails restore redirect failure = %v", err)
	}
	if err := (&Runner{}).restoreRedirects(ctx, "a1b2c3d4e5", nil, "10.50.0.2"); err != nil {
		t.Fatalf("restoreRedirects without redirects = %v", err)
	}
	fixture, _ = func() (*runFixture, *fakeNetworkManager) {
		f, m, _ := createNetworkFixture(t,
			[]NetworkSpec{{Name: "app"}, {Name: "db"}}, []string{"8080:80"})
		f.store.jailsOnLoad = map[int]state.JailsFile{
			f.store.lockCalls + 1: {SchemaVersion: state.JailsSchemaVersion},
		}
		return f, m
	}()
	if _, err := fixture.runner.DisconnectNetwork(ctx, "demo", "app", true); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("disconnect disappeared record = %v", err)
	}
}
