package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type fakeNetworkManager struct {
	connects         []NetworkConnectRequest
	disconnects      []string
	disconnectForces []bool
	connectHook      func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error)
	inspectHook      func([]string) ([]vnet.NetworkRecord, error)
	inspectErr       error
	disconnectErr    error
	ensures          []string
	ensureErr        error
}

func (f *fakeNetworkManager) ConnectJail(
	_ context.Context, request NetworkConnectRequest,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	f.connects = append(f.connects, request)
	if f.connectHook != nil {
		return f.connectHook(request)
	}
	record := vnet.NetworkRecord{
		ID: "abcdef0123", Name: request.Network, Driver: vnet.DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1", Bridge: "harryabcdef01",
		OwnerUID: 1000, CreatedAt: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
	}
	membership := vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: record.ID, JailID: request.JailID,
		OwnerUID: 1000, IPAddress: request.IPAddress, Aliases: request.Aliases,
		EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: record.CreatedAt,
	}
	if membership.IPAddress == "" {
		membership.IPAddress = "10.50.0.2"
	}
	if request.Network == "db" {
		record.ID, record.Name, record.Subnet, record.Gateway, record.Bridge =
			"1234567890", "db", "10.60.0.0/24", "10.60.0.1", "harry12345678"
		membership.ID, membership.NetworkID = "c1c2c3d4e5", record.ID
		membership.EpairHost, membership.EpairJail = "hvc1c2c3d4a", "hvc1c2c3d4b"
		if request.IPAddress == "" {
			membership.IPAddress = "10.60.0.2"
		}
	}
	if request.Network == "harry" {
		record.ID, record.Name, record.Subnet, record.Gateway, record.Bridge =
			"2222222222", "harry", "10.0.0.0/24", "10.0.0.1", "harry22222222"
		membership.ID, membership.NetworkID = "d1d2d3d4e5", record.ID
		membership.EpairHost, membership.EpairJail = "hvd1d2d3d4a", "hvd1d2d3d4b"
		if request.IPAddress == "" {
			membership.IPAddress = "10.0.0.2"
		}
	}
	return record, membership, nil
}

func (f *fakeNetworkManager) EnsureDefaultNetwork(
	_ context.Context, name, subnet string,
) (vnet.NetworkRecord, error) {
	f.ensures = append(f.ensures, name+"/"+subnet)
	if f.ensureErr != nil {
		return vnet.NetworkRecord{}, f.ensureErr
	}
	return vnet.NetworkRecord{ID: "abcdef0123", Name: name, Subnet: subnet}, nil
}

func (f *fakeNetworkManager) DisconnectJail(
	_ context.Context, network, id string, force bool,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	f.disconnects = append(f.disconnects, network+"/"+id)
	f.disconnectForces = append(f.disconnectForces, force)
	return vnet.NetworkRecord{}, vnet.NetworkMembership{}, f.disconnectErr
}

func (f *fakeNetworkManager) Inspect(
	_ context.Context, refs []string,
) ([]vnet.NetworkRecord, error) {
	if f.inspectHook != nil {
		return f.inspectHook(refs)
	}
	if f.inspectErr != nil {
		return nil, f.inspectErr
	}
	records := make([]vnet.NetworkRecord, 0, len(refs))
	for _, ref := range refs {
		record := vnet.NetworkRecord{
			ID: "abcdef0123", Name: "app", Driver: vnet.DriverBridge,
			Subnet: "10.50.0.0/24", Gateway: "10.50.0.1", Bridge: "harryabcdef01",
		}
		if ref == "db" || ref == "1234567890" {
			record.ID, record.Name = "1234567890", "db"
			record.Subnet, record.Gateway, record.Bridge = "10.60.0.0/24", "10.60.0.1", "harry12345678"
		} else if ref != "app" && ref != "abcdef0123" {
			record.ID, record.Name = ref, ref
		}
		records = append(records, record)
	}
	return records, nil
}

func newVnetFixture(t *testing.T) (*runFixture, *fakeNetworkManager) {
	t.Helper()
	fixture := newRunFixture(t)
	manager := &fakeNetworkManager{}
	fixture.runner.WithNetworks(manager)
	return fixture, manager
}

func TestNetworkSpecResolution(t *testing.T) {
	if specs, err := resolveNetworkSpecs(RunOptions{}); err != nil || len(specs) != 0 {
		t.Fatalf("empty specs = %v, %v", specs, err)
	}
	specs, err := resolveNetworkSpecs(RunOptions{
		IP: "10.50.0.10", NetworkAliases: []string{"web"},
		Networks: []NetworkSpec{{Name: "app"}},
	})
	if err != nil || len(specs) != 1 || specs[0].IP != "10.50.0.10" ||
		strings.Join(specs[0].Aliases, ",") != "web" {
		t.Fatalf("resolved specs = %+v, %v", specs, err)
	}
	specs, err = resolveNetworkSpecs(RunOptions{
		Networks: []NetworkSpec{{Name: "app", IP: "10.50.0.11", Aliases: []string{"own"}}},
	})
	if err != nil || specs[0].IP != "10.50.0.11" || specs[0].Aliases[0] != "own" {
		t.Fatalf("explicit specs = %+v, %v", specs, err)
	}
	cases := []RunOptions{
		{IP: "10.50.0.10", Networks: []NetworkSpec{{Name: "app"}, {Name: "db"}}},
		{Networks: []NetworkSpec{{Name: ""}}},
		{Networks: []NetworkSpec{{Name: " app"}}},
		{Networks: []NetworkSpec{{Name: "app"}, {Name: "app"}}},
		{IP: "10.50.0.10", Networks: []NetworkSpec{{Name: "app", IP: "10.50.0.20"}}},
		{Networks: []NetworkSpec{{Name: "app", IP: "bad"}}},
		{Networks: []NetworkSpec{{Name: "app", IP: "10.50.0.010"}}},
	}
	for _, options := range cases {
		if _, err := resolveNetworkSpecs(options); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("resolveNetworkSpecs(%+v) error = %v", options, err)
		}
	}
}

func TestVNETCreateRunStartRestart(t *testing.T) {
	ctx := context.Background()
	fixture, manager := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = []NetworkSpec{{Name: "app"}}
	fixture.options.NetworkAliases = []string{"web"}
	fixture.runner.WithDefaults(fixture.options)
	record, err := fixture.runner.Create(ctx, "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("VNET Create error: %v", err)
	}
	if record.NetworkMode != jail.NetworkModeVNET || len(record.Networks) != 1 ||
		record.Address != "10.50.0.2" || record.Networks[0].EpairJail != "hvb1b2c3d4b" ||
		strings.Join(record.Networks[0].Aliases, ",") != "web" ||
		len(record.Networks) != 1 || len(fixture.addresses.adds) != 0 ||
		len(fixture.store.savedPorts.Addresses) != 0 || len(manager.connects) != 1 ||
		manager.connects[0].JailID != record.ID || manager.connects[0].JailName != "demo" {
		t.Fatalf("record=%+v addresses=%v ports=%+v connects=%+v",
			record, fixture.addresses.adds, fixture.store.savedPorts, manager.connects)
	}
	config, err := os.ReadFile(filepath.Join(fixture.options.DataDir, "jails", record.ID+".conf"))
	if err != nil || !strings.Contains(string(config), "vnet.interface") {
		t.Fatalf("VNET config = %q, %v", config, err)
	}
	started, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{})
	if err != nil || len(started) != 1 || started[0].State != jail.StateRunning {
		t.Fatalf("VNET Start = %+v, %v", started, err)
	}
	if fixture.jails.params.NetworkMode != jail.NetworkModeVNET ||
		len(fixture.jails.params.Networks) != 1 || len(fixture.addresses.adds) != 0 ||
		len(fixture.addresses.removes) != 0 {
		t.Fatalf("start params=%+v adds=%v removes=%v",
			fixture.jails.params, fixture.addresses.adds, fixture.addresses.removes)
	}
	restarted, err := fixture.runner.Restart(ctx, []string{"demo"}, RestartOptions{})
	if err != nil || len(restarted) != 1 || len(fixture.addresses.removes) != 0 {
		t.Fatalf("VNET Restart = %+v, %v removes=%v", restarted, err, fixture.addresses.removes)
	}
	emptyAddress := fixture.store.jails.Jails[0]
	emptyAddress.Address = ""
	emptyAddress.State = jail.StateStopped
	fixture.store.jails.Jails[0] = emptyAddress
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); err != nil {
		t.Fatalf("Start without persisted primary address = %v", err)
	}
}

func TestVNETRunAndNetworkErrors(t *testing.T) {
	ctx := context.Background()
	fixture, manager := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = []NetworkSpec{{Name: "app"}, {Name: "db"}}
	record, err := fixture.runner.Run(ctx, "freebsd:14.5-RELEASE", fixture.options)
	if err != nil || len(record.Networks) != 2 || record.Networks[1].NetworkName != "db" {
		t.Fatalf("VNET Run = %+v, %v", record, err)
	}
	if len(fixture.addresses.adds) != 0 || len(manager.connects) != 2 {
		t.Fatalf("adds=%v connects=%+v", fixture.addresses.adds, manager.connects)
	}
	noManager := newRunFixture(t)
	noManager.options.Networks = []NetworkSpec{{Name: "app"}}
	if _, err := noManager.runner.Run(ctx, "freebsd:14.5-RELEASE", noManager.options); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("Run without manager = %v", err)
	}
	if _, err := (&Runner{}).connectNetworks(ctx, "a1b2c3d4e5", "demo", []NetworkSpec{{Name: "app"}}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("connectNetworks without manager = %v", err)
	}
	invalidOptions := newRunFixture(t)
	invalidOptions.options.IP = "10.50.0.10"
	invalidOptions.options.Networks = []NetworkSpec{{Name: "app"}, {Name: "db"}}
	if _, err := invalidOptions.runner.Run(ctx, "freebsd:14.5-RELEASE", invalidOptions.options); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("Run with invalid network options = %v", err)
	}

	failing, failingManager := newVnetFixture(t)
	failing.options.Name = "demo"
	failing.options.Networks = []NetworkSpec{{Name: "app"}, {Name: "db"}}
	boom := errors.New("boom")
	call := 0
	failingManager.connectHook = func(request NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		call++
		if call == 2 {
			return vnet.NetworkRecord{}, vnet.NetworkMembership{}, boom
		}
		record := vnet.NetworkRecord{ID: "abcdef0123", Name: request.Network}
		membership := vnet.NetworkMembership{
			NetworkID: record.ID, IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a",
			EpairJail: "hvb1b2c3d4b",
		}
		return record, membership, nil
	}
	failingManager.disconnectErr = errors.New("disconnect")
	failing.jails.removeErr = errors.New("remove")
	if _, err := failing.runner.Create(ctx, "freebsd:14.5-RELEASE", failing.options); err == nil ||
		!strings.Contains(err.Error(), "connecting jail networks") ||
		!strings.Contains(err.Error(), "disconnect") || len(failingManager.disconnects) != 1 {
		t.Fatalf("second connect failure = %v disconnects=%v", err, failingManager.disconnects)
	}
	firstFail, firstManager := newVnetFixture(t)
	firstFail.options.Networks = []NetworkSpec{{Name: "app"}}
	firstManager.connectHook = func(NetworkConnectRequest) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, boom
	}
	if _, err := firstFail.runner.Create(ctx, "freebsd:14.5-RELEASE", firstFail.options); !errors.Is(err, boom) {
		t.Fatalf("first connect failure = %v", err)
	}
	saveFail, saveManager := newVnetFixture(t)
	saveFail.options.Name = "demo"
	saveFail.options.Networks = []NetworkSpec{{Name: "app"}}
	saveFail.store.savePortsErr = boom
	saveManager.disconnectErr = errors.New("disconnect")
	if _, err := saveFail.runner.Create(ctx, "freebsd:14.5-RELEASE", saveFail.options); err == nil ||
		!strings.Contains(err.Error(), "releasing network memberships") {
		t.Fatalf("create network rollback = %v", err)
	}
	runFail, runManager := newVnetFixture(t)
	runFail.options.Name = "demo"
	runFail.options.Networks = []NetworkSpec{{Name: "app"}}
	runFail.jails.startErr = boom
	runManager.disconnectErr = errors.New("disconnect")
	if _, err := runFail.runner.Run(ctx, "freebsd:14.5-RELEASE", runFail.options); err == nil ||
		!strings.Contains(err.Error(), "releasing network memberships") {
		t.Fatalf("run rollback = %v", err)
	}
	ignoreRun, ignoreManager := newVnetFixture(t)
	ignoreRun.options.Networks = []NetworkSpec{{Name: "app"}}
	ignoreRun.jails.startErr = boom
	ignoreRun.jails.removeErr = jail.ErrNotFound
	ignoreManager.disconnectErr = nil
	if _, err := ignoreRun.runner.Run(ctx, "freebsd:14.5-RELEASE", ignoreRun.options); !errors.Is(err, boom) {
		t.Fatalf("ignored not-found rollback = %v", err)
	}
	nilJails := &Runner{networks: &fakeNetworkManager{}}
	if err := nilJails.rollbackCreatedNetworks(ctx, "a1b2c3d4e5", "demo",
		[]createdMembership{{membership: vnet.NetworkMembership{ID: "b1b2c3d4e5"}}}); err != nil {
		t.Fatalf("cleanup without jails = %v", err)
	}
}

func TestVNETStartRejectsInvalidAndLegacyRecords(t *testing.T) {
	ctx := context.Background()
	fixture, _ := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.runner.WithDefaults(fixture.options)
	record, err := fixture.runner.Create(ctx, "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatal(err)
	}
	record.NetworkMode = jail.NetworkModeVNET
	record.Networks = nil
	fixture.store.jails.Jails = []jail.Jail{record}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("missing endpoints start = %v", err)
	}
	mismatch := record
	record.Networks = []jail.NetworkEndpoint{{
		NetworkID: "abcdef0123", NetworkName: "app", EpairHost: "hvb1b2c3d4a",
		EpairJail: "hvb1b2c3d4b", IPAddress: "10.50.0.2",
	}}
	record.Address = "10.50.0.3"
	fixture.store.jails.Jails = []jail.Jail{record}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("address mismatch start = %v", err)
	}
	badAddress := record
	badAddress.Address = "10.50.0.2"
	badAddress.Networks = []jail.NetworkEndpoint{{
		NetworkID: "abcdef0123", NetworkName: "app", EpairHost: "hvb1b2c3d4a",
		EpairJail: "hvb1b2c3d4b", IPAddress: "bad",
	}}
	fixture.store.jails.Jails = []jail.Jail{badAddress}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("invalid endpoint address start = %v", err)
	}
	legacy := mismatch
	legacy.NetworkMode = jail.NetworkLoopbackAlias
	legacy.Networks = nil
	legacy.Address = "10.0.0.2"
	fixture.store.jails.Jails = []jail.Jail{legacy}
	if _, err := fixture.runner.Start(ctx, []string{"demo"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("legacy loopback with manager start = %v", err)
	}
	invalid := legacy
	invalid.Name = "bad name"
	fixture.store.jails.Jails = []jail.Jail{invalid}
	if _, err := fixture.runner.Start(ctx, []string{"bad name"}, StartOptions{}); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("invalid persisted record = %v", err)
	}
}

func TestVNETStopReleaseSkipsLoopbackAddress(t *testing.T) {
	fixture := newRunFixture(t)
	target := jail.Jail{
		ID: "a1b2c3d4e5", Name: "demo", NetworkMode: jail.NetworkModeVNET,
		Address: "10.50.0.2",
	}
	store := state.New(t.TempDir())
	if err := store.SavePorts(context.Background(), state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses: []state.AddressAllocation{{
			Address: "10.50.0.2", JailID: "a1b2c3d4e5",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	release := NewNetworkRelease(fixture.addresses, fixture.redirects, store,
		"lo1", "10.0.0.0/24")
	if err := release.Release(context.Background(), target); err != nil {
		t.Fatalf("VNET Release = %v", err)
	}
	if len(fixture.addresses.removes) != 0 {
		t.Fatalf("VNET release removed loopback address: %v", fixture.addresses.removes)
	}
	ports, err := store.LoadPorts(context.Background())
	if err != nil || len(ports.Addresses) != 0 {
		t.Fatalf("ports after VNET release = %+v, %v", ports, err)
	}
}

func TestDefaultNetworkEnsure(t *testing.T) {
	ctx := context.Background()
	fixture, manager := newVnetFixture(t)
	fixture.options.Name = "demo"
	fixture.options.Networks = []NetworkSpec{{Name: "harry"}}
	if _, err := fixture.runner.Create(ctx, "freebsd:14.5-RELEASE", fixture.options); err != nil {
		t.Fatalf("default Create error: %v", err)
	}
	if len(manager.ensures) != 1 || manager.ensures[0] != "harry/10.0.0.0/24" {
		t.Fatalf("ensures = %v", manager.ensures)
	}
	failing, failingManager := newVnetFixture(t)
	failing.options.Networks = []NetworkSpec{{Name: "harry"}}
	failingManager.ensureErr = errors.New("ensure")
	if _, err := failing.runner.Create(ctx, "freebsd:14.5-RELEASE", failing.options); !errors.Is(
		err, failingManager.ensureErr) || !strings.Contains(err.Error(), "ensuring default network") {
		t.Fatalf("default Create error = %v", err)
	}
	if err := (&Runner{}).ensureDefaultNetwork(ctx, []NetworkSpec{{Name: "harry"}},
		"10.0.0.0/24"); err != nil {
		t.Fatalf("ensure without manager = %v", err)
	}
	connectFixture, connectManager, _ := createNetworkFixture(t, []NetworkSpec{{Name: "app"}}, nil)
	if _, err := connectFixture.runner.ConnectNetwork(ctx, "demo", "harry",
		NetworkConnectOptions{}); err != nil || len(connectManager.ensures) != 1 {
		t.Fatalf("default ConnectNetwork err=%v ensures=%v", err, connectManager.ensures)
	}
	connectFixture, connectManager, _ = createNetworkFixture(t, []NetworkSpec{{Name: "app"}}, nil)
	connectManager.ensureErr = errors.New("ensure")
	if _, err := connectFixture.runner.ConnectNetwork(ctx, "demo", "harry",
		NetworkConnectOptions{}); !errors.Is(err, connectManager.ensureErr) {
		t.Fatalf("default ConnectNetwork error = %v", err)
	}
}

func TestVNETExitReconcileKeepsMembership(t *testing.T) {
	record := runningRecord()
	record.NetworkMode = jail.NetworkModeVNET
	record.Networks = []jail.NetworkEndpoint{{
		NetworkID: "abcdef0123", NetworkName: "app", EpairHost: "hvb1b2c3d4a",
		EpairJail: "hvb1b2c3d4b", IPAddress: "10.50.0.2",
	}}
	reconciler, _, jails, datasets := newReconcileFixture(record)
	datasets.datasets = []string{record.Dataset}
	datasets.mountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.mountpoint, ".harry-exit"), []byte("3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jails.list = []jail.Runtime{{JID: 4, Name: "demo"}}
	records, err := reconciler.Reconcile(context.Background())
	if err != nil || len(records) != 1 || records[0].State != jail.StateExited || jails.removeCalls != 0 {
		t.Fatalf("VNET reconcile = %+v, %v removes=%d", records, err, jails.removeCalls)
	}
}
