//go:build freebsd

package e2e

// cspell:ignore ipam netapp netbad netinternal netkeep netop netoverlap netowned netprune netunmanaged

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func helperState(t *testing.T) *helper.HelperState {
	t.Helper()
	state, err := helper.OpenHelperState(
		helperStateDir, filepath.Join(helperStateDir, "audit.jsonl"), helper.DefaultMaxAuditBytes)
	if err != nil {
		t.Fatalf("opening helper state: %v", err)
	}
	return state
}

func networkStateRecord(t *testing.T, ref string) (vnet.NetworkRecord, bool) {
	t.Helper()
	networks, err := helperState(t).LoadNetworks()
	if err != nil {
		t.Fatalf("loading helper networks: %v", err)
	}
	for _, record := range networks.Networks {
		if record.ID == ref || record.Name == ref {
			return record, true
		}
	}
	return vnet.NetworkRecord{}, false
}

func requireNetworkStateRecord(t *testing.T, ref string) vnet.NetworkRecord {
	t.Helper()
	record, ok := networkStateRecord(t, ref)
	if !ok {
		t.Fatalf("helper network %q is missing", ref)
	}
	return record
}

func requireHostInterface(t *testing.T, ctx context.Context, h *harness, name string, present bool) string {
	t.Helper()
	result, err := h.host.Run(ctx, "/sbin/ifconfig", name)
	if err != nil {
		t.Fatalf("ifconfig %s: %v", name, err)
	}
	if present {
		if result.ExitCode != 0 {
			t.Fatalf("interface %s is missing: %s", name, result.Stderr)
		}
		return string(result.Stdout)
	}
	if result.ExitCode == 0 {
		t.Fatalf("interface %s remains:\n%s", name, result.Stdout)
	}
	return string(result.Stderr)
}

func anchorOutput(ctx context.Context, t *testing.T, h *harness, anchor, flag string) string {
	t.Helper()
	result, err := h.host.Run(ctx, "/sbin/pfctl", "-a", anchor, flag)
	if err != nil {
		t.Fatalf("pfctl -a %s %s: %v", anchor, flag, err)
	}
	return string(result.Stdout)
}

func requireNetworkAnchor(t *testing.T, ctx context.Context, h *harness, record vnet.NetworkRecord) {
	t.Helper()
	anchor := "harry/net-" + record.ID
	nat := anchorOutput(ctx, t, h, anchor, "-sn")
	filter := anchorOutput(ctx, t, h, anchor, "-sr")
	if record.Internal {
		if strings.TrimSpace(nat) != "" || strings.TrimSpace(filter) != "" {
			t.Fatalf("internal network %s has anchor rules: nat=%q filter=%q",
				record.Name, nat, filter)
		}
		return
	}
	for _, want := range []string{"nat on em0", record.Subnet, "(em0)"} {
		if !strings.Contains(nat, want) {
			t.Fatalf("network %s NAT rules missing %q:\n%s", record.Name, want, nat)
		}
	}
	for _, want := range []string{"pass out on em0", record.Subnet, "keep state"} {
		if !strings.Contains(filter, want) {
			t.Fatalf("network %s filter rules missing %q:\n%s", record.Name, want, filter)
		}
	}
}

func inspectNetworkJSON(t *testing.T, run func(...string) quickstartResult, ref string) vnet.NetworkRecord {
	t.Helper()
	result := run("network", "inspect", "--format", "json", ref)
	requireQuickstartExit(t, result, "network inspect "+ref)
	records := decodeFormatJSON[[]vnet.NetworkRecord](t, result.stdout)
	if len(records) != 1 {
		t.Fatalf("network inspect %s returned %d records: %s", ref, len(records), result.stdout)
	}
	return records[0]
}

func networkMembershipFor(t *testing.T, record vnet.NetworkRecord, jailID string) vnet.NetworkMembership {
	t.Helper()
	for _, membership := range record.Memberships {
		if membership.JailID == jailID {
			return membership
		}
	}
	t.Fatalf("network %s has no membership for jail %s: %+v", record.Name, jailID,
		record.Memberships)
	return vnet.NetworkMembership{}
}

func requireNetworkLease(t *testing.T, networkID, address string) helper.AddressLease {
	t.Helper()
	leases, err := helperState(t).LoadLeases()
	if err != nil {
		t.Fatalf("loading helper leases: %v", err)
	}
	for _, lease := range leases.Addresses {
		if lease.NetworkID == networkID && lease.Address == address {
			return lease
		}
	}
	t.Fatalf("helper lease %s/%s is missing: %+v", networkID, address, leases.Addresses)
	return helper.AddressLease{}
}

func networkLeaseCount(t *testing.T, networkID, address string) int {
	t.Helper()
	leases, err := helperState(t).LoadLeases()
	if err != nil {
		t.Fatalf("loading helper leases: %v", err)
	}
	count := 0
	for _, lease := range leases.Addresses {
		if lease.NetworkID == networkID && (address == "" || lease.Address == address) {
			count++
		}
	}
	return count
}

func requireNetworkOwnership(t *testing.T, kind, id, parentID string, owner uint32) helper.OwnershipRecord {
	t.Helper()
	ownership, err := helperState(t).LoadOwnership()
	if err != nil {
		t.Fatalf("loading helper ownership: %v", err)
	}
	for _, record := range ownership.Records {
		if record.Kind == kind && record.ID == id {
			if record.OwnerUID != owner || record.ParentID != parentID {
				t.Fatalf("ownership %s/%s = %+v, want owner %d parent %q",
					kind, id, record, owner, parentID)
			}
			return record
		}
	}
	t.Fatalf("ownership %s/%s is missing: %+v", kind, id, ownership.Records)
	return helper.OwnershipRecord{}
}

func networkCreateJail(t *testing.T, ctx context.Context, run func(...string) quickstartResult,
	env *failureEnvironment, network, name, wantIP string) (jail.Jail, vnet.NetworkMembership) {
	t.Helper()
	result := run("create", "--name", name, "--network", network, "freebsd:14.5-RELEASE",
		"/bin/sleep", "300")
	requireQuickstartExit(t, result, "create "+name)
	fields := strings.Fields(result.stdout)
	if len(fields) != 2 || !quickstartJailID.MatchString(fields[0]) || fields[1] != name {
		t.Fatalf("create %s output = %q", name, result.stdout)
	}
	record := lifecycleRecord(t, ctx, env, fields[0])
	if record.NetworkMode != jail.NetworkModeVNET || len(record.Networks) != 1 ||
		record.Networks[0].NetworkName != network || record.Address != record.Networks[0].IPAddress {
		t.Fatalf("created jail %s endpoints = %+v", name, record)
	}
	networkRecord := inspectNetworkJSON(t, run, network)
	membership := networkMembershipFor(t, networkRecord, record.ID)
	if membership.IPAddress != wantIP || record.Address != wantIP || membership.State != vnet.MembershipActive {
		t.Fatalf("%s membership = %+v, jail address = %q, want %q",
			name, membership, record.Address, wantIP)
	}
	host, peer, err := vnet.EpairNames(membership.ID)
	if err != nil || membership.EpairHost != host || membership.EpairJail != peer {
		t.Fatalf("%s epair names = %q/%q, want %q/%q (err=%v)", name,
			membership.EpairHost, membership.EpairJail, host, peer, err)
	}
	if membership.OwnerUID != 0 || len(membership.Aliases) != 0 {
		t.Fatalf("%s membership owner/aliases = %+v", name, membership)
	}
	lease := requireNetworkLease(t, networkRecord.ID, wantIP)
	if lease.ResourceKind != "membership" || lease.ResourceID != membership.ID ||
		lease.OwnerUID != 0 || lease.PrefixLen != 24 {
		t.Fatalf("%s lease = %+v", name, lease)
	}
	requireNetworkOwnership(t, "membership", membership.ID, networkRecord.ID, 0)
	requireHostInterface(t, ctx, env.h, membership.EpairHost, false)
	return record, membership
}

func networkStartJail(t *testing.T, ctx context.Context, h *harness,
	run func(...string) quickstartResult, name, address string) {
	t.Helper()
	result := run("start", name)
	requireQuickstartExit(t, result, "start "+name)
	requireQuickstartOutput(t, result.stdout, name+" running")
	waitForJail(ctx, t, jail.New(h.host), name)
	output := run("exec", name, "/sbin/ifconfig")
	requireQuickstartExit(t, output, "exec ifconfig "+name)
	requireQuickstartOutput(t, output.stdout, address)
}

func networkConnectStopped(t *testing.T, ctx context.Context, h *harness,
	env *failureEnvironment, run func(...string) quickstartResult,
	network, jailName, ip string, aliases ...string) vnet.NetworkMembership {
	t.Helper()
	args := []string{"network", "connect", network, jailName}
	if ip != "" {
		args = append(args, "--ip", ip)
	}
	for _, alias := range aliases {
		args = append(args, "--alias", alias)
	}
	result := run(args...)
	requireQuickstartExit(t, result, "network connect "+network+" "+jailName)
	networkRecord := inspectNetworkJSON(t, run, network)
	record := lifecycleRecord(t, ctx, env, jailName)
	membership := networkMembershipFor(t, networkRecord, record.ID)
	if ip != "" && membership.IPAddress != ip {
		t.Fatalf("connect %s/%s = %s, want %s", network, jailName, membership.IPAddress, ip)
	}
	if got := strings.Join(membership.Aliases, ","); got != strings.Join(aliases, ",") {
		t.Fatalf("connect %s/%s aliases = %q, want %q", network, jailName, got,
			strings.Join(aliases, ","))
	}
	requireHostInterface(t, ctx, h, networkRecord.Bridge, true)
	requireHostInterface(t, ctx, h, membership.EpairHost, false)
	updated := lifecycleRecord(t, ctx, env, jailName)
	if !strings.Contains(endpointNames(updated), network) {
		t.Fatalf("jail %s state lacks connected network %s: %+v",
			jailName, network, updated.Networks)
	}
	return membership
}

func endpointNames(record jail.Jail) string {
	names := make([]string, len(record.Networks))
	for index, endpoint := range record.Networks {
		names[index] = endpoint.NetworkName
	}
	return strings.Join(names, ",")
}

func requireNetworkRemoved(t *testing.T, ctx context.Context, h *harness,
	record vnet.NetworkRecord) {
	t.Helper()
	if _, ok := networkStateRecord(t, record.ID); ok {
		t.Fatalf("helper network %s remains", record.Name)
	}
	requireHostInterface(t, ctx, h, record.Bridge, false)
	anchor := "harry/net-" + record.ID
	if output := anchorOutput(ctx, t, h, anchor, "-sn"); strings.TrimSpace(output) != "" {
		t.Fatalf("removed network %s retains NAT rules:\n%s", record.Name, output)
	}
	if output := anchorOutput(ctx, t, h, anchor, "-sr"); strings.TrimSpace(output) != "" {
		t.Fatalf("removed network %s retains filter rules:\n%s", record.Name, output)
	}
	if count := networkLeaseCount(t, record.ID, ""); count != 0 {
		t.Fatalf("removed network %s retains %d leases", record.Name, count)
	}
	ownership, err := helperState(t).LoadOwnership()
	if err != nil {
		t.Fatalf("loading helper ownership: %v", err)
	}
	for _, owned := range ownership.Records {
		if owned.Kind == "network" && owned.ID == record.ID {
			t.Fatalf("network ownership remains: %+v", owned)
		}
		if owned.Kind == "membership" && owned.ParentID == record.ID {
			t.Fatalf("membership ownership remains: %+v", owned)
		}
	}
}

func requireNoNetworkJournalOrTempResidue(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(helperStateDir)
	if err != nil {
		t.Fatalf("reading helper state directory: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("helper state temporary file %s remains", entry.Name())
		}
	}
	journals, err := os.ReadDir(filepath.Join(helperStateDir, helper.JournalsDirName))
	if err != nil {
		t.Fatalf("reading helper journals: %v", err)
	}
	for _, entry := range journals {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(helperStateDir, helper.JournalsDirName, entry.Name()))
		if err != nil {
			t.Fatalf("reading helper journal %s: %v", entry.Name(), err)
		}
		if strings.Contains(string(data), `"operation":"network.`) {
			t.Fatalf("network journal %s remains:\n%s", entry.Name(), data)
		}
	}
}

// TestNetworkLifecycleIPAMOwnershipAndResidue drives managed network creation,
// listing, inspection, deterministic IPAM, membership connect/disconnect,
// ownership denial, protected removal/prune and zero interface, anchor, lease
// and state residue through the real helper and CLI.
func TestNetworkLifecycleIPAMOwnershipAndResidue(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 40, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}
	trackedNetworks := map[string]vnet.NetworkRecord{}

	created := run("network", "create", "--subnet", "10.60.0.0/24",
		"--gateway", "10.60.0.1", "--ip-range", "10.60.0.128/25",
		"--label", "role=backend", "netapp")
	requireQuickstartExit(t, created, "network create netapp")
	if created.stdout != "netapp\n" {
		t.Fatalf("network create output = %q", created.stdout)
	}
	app := inspectNetworkJSON(t, run, "netapp")
	if !quickstartJailID.MatchString(app.ID) || app.Name != "netapp" ||
		app.Driver != vnet.DriverBridge || app.Subnet != "10.60.0.0/24" ||
		app.Gateway != "10.60.0.1" || app.IPRange != "10.60.0.128/25" ||
		app.Internal || app.OwnerUID != 0 || app.Bridge != "harry"+app.ID[:8] ||
		app.Labels["role"] != "backend" || len(app.Memberships) != 0 {
		t.Fatalf("netapp = %+v", app)
	}
	trackedNetworks[app.ID] = app
	requireNetworkOwnership(t, "network", app.ID, "", 0)
	requireNetworkAnchor(t, ctx, h, app)
	bridgeOutput := requireHostInterface(t, ctx, h, app.Bridge, true)
	requireQuickstartOutput(t, bridgeOutput, "10.60.0.1")

	created = run("network", "create", "--internal", "--subnet", "10.61.0.0/24",
		"--label", "role=backend", "--label", "tier=edge", "netinternal")
	requireQuickstartExit(t, created, "network create netinternal")
	internal := inspectNetworkJSON(t, run, "netinternal")
	if internal.Internal != true || internal.Gateway != "10.61.0.1" ||
		internal.IPRange != "" || internal.Labels["role"] != "backend" ||
		internal.Labels["tier"] != "edge" || len(internal.Memberships) != 0 {
		t.Fatalf("netinternal = %+v", internal)
	}
	trackedNetworks[internal.ID] = internal
	requireNetworkOwnership(t, "network", internal.ID, "", 0)
	requireNetworkAnchor(t, ctx, h, internal)
	requireHostInterface(t, ctx, h, internal.Bridge, true)

	listed := run("network", "ls", "--filter", "label=role=backend", "--format", "json")
	requireQuickstartExit(t, listed, "network ls label filter")
	records := decodeFormatJSON[[]vnet.NetworkRecord](t, listed.stdout)
	if len(records) != 2 || records[0].Name != "netapp" || records[1].Name != "netinternal" {
		t.Fatalf("filtered network ls = %+v", records)
	}
	quiet := run("network", "ls", "--filter", "name=netapp", "--quiet", "--no-trunc")
	requireQuickstartExit(t, quiet, "network ls quiet")
	if quiet.stdout != app.ID+"\n" {
		t.Fatalf("network ls quiet = %q, want %q", quiet.stdout, app.ID+"\n")
	}
	formatted := run("network", "inspect", "--format", "{{.name}} {{.subnet}}", "netapp")
	requireQuickstartExit(t, formatted, "network inspect template")
	if formatted.stdout != "netapp 10.60.0.0/24\n" {
		t.Fatalf("network inspect template = %q", formatted.stdout)
	}

	for _, testCase := range []struct {
		args  []string
		want  string
		label string
	}{
		{[]string{"network", "create", "--ipv6", "netbad"}, "not supported", "ipv6"},
		{[]string{"network", "create", "--ingress", "netbad"}, "not supported", "ingress"},
		{[]string{"network", "create", "--opt", "overlay=x", "netbad"}, "not supported", "opt"},
		{[]string{"network", "create", "--ipam-opt", "x=y", "netbad"}, "not supported", "ipam-opt"},
		{[]string{"network", "create", "--scope", "global", "netbad"}, "not supported", "scope"},
		{[]string{"network", "create", "--driver", "host", "netbad"}, "unsupported network option", "driver"},
		{[]string{"network", "create", "--subnet", "10.60.0.128/25", "netoverlap"}, "overlaps", "overlap"},
		{[]string{"network", "create", "--subnet", "10.65.0.0/24", "netapp"}, "duplicate network", "duplicate"},
		{[]string{"network", "create", "--subnet", "192.0.2.0/24", "netunmanaged"}, "managed network range", "unmanaged"},
	} {
		result := run(testCase.args...)
		if result.exit == 0 || !strings.Contains(result.stderr, testCase.want) {
			t.Fatalf("create %s = exit %d stderr %q, want %q",
				testCase.label, result.exit, result.stderr, testCase.want)
		}
	}
	for _, name := range []string{"netbad", "netoverlap", "netunmanaged"} {
		if _, ok := networkStateRecord(t, name); ok {
			t.Fatalf("failed create left network %s in helper state", name)
		}
	}

	owned := run("network", "create", "--internal", "--subnet", "10.62.0.0/24",
		"--label", "tier=owned", "netowned")
	requireQuickstartExit(t, owned, "network create netowned")
	ownedRecord := inspectNetworkJSON(t, run, "netowned")
	trackedNetworks[ownedRecord.ID] = ownedRecord

	pruneTemp := run("network", "create", "--internal", "--subnet", "10.63.0.0/24",
		"--label", "tier=temp", "netprune")
	requireQuickstartExit(t, pruneTemp, "network create netprune")
	pruneRecord := inspectNetworkJSON(t, run, "netprune")
	trackedNetworks[pruneRecord.ID] = pruneRecord

	keep := run("network", "create", "--internal", "--subnet", "10.64.0.0/24",
		"--label", "tier=keep", "netkeep")
	requireQuickstartExit(t, keep, "network create netkeep")
	keepRecord := inspectNetworkJSON(t, run, "netkeep")
	trackedNetworks[keepRecord.ID] = keepRecord

	operatorCLI := copyHelperCLI(t, cli)
	t.Cleanup(func() { _ = os.Remove(operatorCLI) })
	operatorDir, err := os.MkdirTemp("/tmp", "harry-e2e-netop-")
	if err != nil {
		t.Fatalf("creating operator workspace: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(operatorDir) })
	_, wheelGID, _ := hostOwnerMode(t, helperSocketPath)
	const operatorUID = uint32(65534)
	if err := os.Chmod(operatorDir, 0o700); err != nil {
		t.Fatalf("chmod operator workspace: %v", err)
	}
	if err := os.Chown(operatorDir, int(operatorUID), int(wheelGID)); err != nil {
		t.Fatalf("chown operator workspace: %v", err)
	}
	operatorConfig := filepath.Join(operatorDir, "config.yaml")
	configText := e2eConfigContents(h.pool, h.dataset+"/network-operator",
		filepath.Join(operatorDir, "state"), "lo1", "10.0.0.0/24", defaultE2EMirror)
	if err := os.WriteFile(operatorConfig, []byte(configText), 0o600); err != nil {
		t.Fatalf("writing operator config: %v", err)
	}
	if err := os.Chown(operatorConfig, int(operatorUID), int(wheelGID)); err != nil {
		t.Fatalf("chown operator config: %v", err)
	}
	operator := func(args ...string) quickstartResult {
		full := append([]string{"--config", operatorConfig}, args...)
		return runHelperTestCLI(ctx, t, operatorCLI,
			&syscall.Credential{Uid: operatorUID, Gid: wheelGID, Groups: []uint32{wheelGID}},
			[]string{
				"HOME=" + operatorDir, "USER=nobody", "LOGNAME=nobody", "PATH=/nonexistent",
			}, full...)
	}
	operatorList := operator("network", "ls", "--format", "json")
	requireQuickstartExit(t, operatorList, "operator network ls")
	if records := decodeFormatJSON[[]vnet.NetworkRecord](t, operatorList.stdout); len(records) != 0 {
		t.Fatalf("operator saw another owner's networks: %+v", records)
	}
	operatorInspect := operator("network", "inspect", "netowned")
	if operatorInspect.exit == 0 || !strings.Contains(operatorInspect.stderr, "not found") {
		t.Fatalf("operator inspect netowned = exit %d stderr %q",
			operatorInspect.exit, operatorInspect.stderr)
	}
	operatorRemove := operator("network", "rm", "netowned")
	if operatorRemove.exit == 0 || !strings.Contains(operatorRemove.stderr, "permission denied") {
		t.Fatalf("operator rm netowned = exit %d stderr %q",
			operatorRemove.exit, operatorRemove.stderr)
	}
	operatorPrune := operator("network", "prune", "--force", "--filter", "label=tier=owned")
	requireQuickstartExit(t, operatorPrune, "operator network prune")
	if strings.TrimSpace(operatorPrune.stdout) != "" {
		t.Fatalf("operator prune removed another owner's network: %q", operatorPrune.stdout)
	}
	requireNetworkStateRecord(t, ownedRecord.ID)
	requireHostInterface(t, ctx, h, ownedRecord.Bridge, true)

	netA, memberA := networkCreateJail(t, ctx, run, env, "netapp", "net-a", "10.60.0.129")
	netB, _ := networkCreateJail(t, ctx, run, env, "netapp", "net-b", "10.60.0.130")
	netConn, _ := networkCreateJail(t, ctx, run, env, "netinternal", "net-conn", "10.61.0.2")
	netStatic, baseStatic := networkCreateJail(t, ctx, run, env, "netinternal", "net-static", "10.61.0.3")

	app = inspectNetworkJSON(t, run, "netapp")
	if len(app.Memberships) != 2 {
		t.Fatalf("netapp memberships after creates = %+v", app.Memberships)
	}
	internal = inspectNetworkJSON(t, run, "netinternal")
	if len(internal.Memberships) != 2 {
		t.Fatalf("netinternal memberships after creates = %+v", internal.Memberships)
	}

	networkStartJail(t, ctx, h, run, "net-a", "10.60.0.129")
	appBridge := requireHostInterface(t, ctx, h, app.Bridge, true)
	requireQuickstartOutput(t, appBridge, memberA.EpairHost)
	requireHostInterface(t, ctx, h, memberA.EpairHost, true)

	for _, testCase := range []struct {
		args []string
		want string
	}{
		{[]string{"network", "connect", "--ip6", "fd00::1", "netapp", "net-a"}, "--ip6"},
		{[]string{"network", "connect", "--link", "net-b", "netapp", "net-a"}, "--link"},
		{[]string{"network", "connect", "--link-local-ip", "fe80::1", "netapp", "net-a"}, "--link-local-ip"},
	} {
		result := run(testCase.args...)
		if result.exit == 0 || !strings.Contains(result.stderr, "not supported") ||
			!strings.Contains(result.stderr, testCase.want) {
			t.Fatalf("connect %v = exit %d stderr %q, want %s not supported",
				testCase.args, result.exit, result.stderr, testCase.want)
		}
	}
	app = inspectNetworkJSON(t, run, "netapp")
	if len(app.Memberships) != 2 {
		t.Fatalf("unsupported connect flags mutated memberships: %+v", app.Memberships)
	}

	connectResult := run("network", "connect", "netapp", "net-conn",
		"--ip", "10.60.0.200", "--alias", "api")
	requireQuickstartExit(t, connectResult, "network connect net-conn static alias")
	app = inspectNetworkJSON(t, run, "netapp")
	connMember := networkMembershipFor(t, app, netConn.ID)
	if connMember.IPAddress != "10.60.0.200" || strings.Join(connMember.Aliases, ",") != "api" {
		t.Fatalf("net-conn netapp membership = %+v", connMember)
	}
	requireNetworkLease(t, app.ID, "10.60.0.200")
	requireHostInterface(t, ctx, h, connMember.EpairHost, false)
	connRecord := lifecycleRecord(t, ctx, env, netConn.ID)
	if len(connRecord.Networks) != 2 || connRecord.Networks[1].NetworkName != "netapp" ||
		connRecord.Networks[1].IPAddress != "10.60.0.200" ||
		strings.Join(connRecord.Networks[1].Aliases, ",") != "api" {
		t.Fatalf("net-conn endpoints = %+v", connRecord.Networks)
	}

	duplicate := run("network", "connect", "netapp", "net-conn")
	if duplicate.exit == 0 || !strings.Contains(duplicate.stderr, "already connected") {
		t.Fatalf("duplicate connect = exit %d stderr %q", duplicate.exit, duplicate.stderr)
	}
	last := run("network", "disconnect", "netapp", "net-a")
	if last.exit == 0 || !strings.Contains(last.stderr, "last network") {
		t.Fatalf("disconnect last network = exit %d stderr %q", last.exit, last.stderr)
	}

	disconnectResult := run("network", "disconnect", "netapp", "net-conn")
	requireQuickstartExit(t, disconnectResult, "network disconnect net-conn")
	app = inspectNetworkJSON(t, run, "netapp")
	for _, membership := range app.Memberships {
		if membership.JailID == netConn.ID {
			t.Fatalf("net-conn membership remains after disconnect: %+v", membership)
		}
	}
	if count := networkLeaseCount(t, app.ID, "10.60.0.200"); count != 0 {
		t.Fatalf("disconnect retained 10.60.0.200 lease")
	}
	requireHostInterface(t, ctx, h, connMember.EpairHost, false)
	connRecord = lifecycleRecord(t, ctx, env, netConn.ID)
	if len(connRecord.Networks) != 1 || connRecord.Networks[0].NetworkName != "netinternal" {
		t.Fatalf("net-conn endpoints after disconnect = %+v", connRecord.Networks)
	}

	for _, testCase := range []struct {
		ip   string
		want string
	}{
		{"10.60.0.5", "address is reserved"},
		{"10.60.0.129", "address is already in use"},
		{"10.60.0.200", "address is already in use"},
	} {
		result := run("network", "connect", "netapp", "net-static", "--ip", testCase.ip)
		if result.exit == 0 || !strings.Contains(result.stderr, testCase.want) {
			t.Fatalf("connect static %s = exit %d stderr %q, want %q",
				testCase.ip, result.exit, result.stderr, testCase.want)
		}
	}
	networkConnectStopped(t, ctx, h, env, run, "netapp", "net-static", "")
	staticMember := networkMembershipFor(t, inspectNetworkJSON(t, run, "netapp"), netStatic.ID)
	if staticMember.IPAddress != "10.60.0.131" {
		t.Fatalf("auto IPAM after static reservations = %s, want 10.60.0.131",
			staticMember.IPAddress)
	}
	requireNetworkLease(t, app.ID, "10.60.0.131")
	requireHostInterface(t, ctx, h, staticMember.EpairHost, false)

	busyRemove := run("network", "rm", "netapp")
	if busyRemove.exit == 0 || !strings.Contains(busyRemove.stderr, "still has memberships") {
		t.Fatalf("rm busy network = exit %d stderr %q", busyRemove.exit, busyRemove.stderr)
	}
	busyPrune := run("network", "prune", "--force", "--filter", "label=role=backend")
	requireQuickstartExit(t, busyPrune, "prune busy networks")
	if strings.TrimSpace(busyPrune.stdout) != "" {
		t.Fatalf("prune removed busy networks: %q", busyPrune.stdout)
	}
	nonForce := run("network", "prune", "--filter", "label=tier=temp")
	if nonForce.exit == 0 || !strings.Contains(nonForce.stderr, "requires confirmation") {
		t.Fatalf("non-forced prune = exit %d stderr %q", nonForce.exit, nonForce.stderr)
	}
	pruned := run("network", "prune", "--force", "--filter", "label=tier=temp")
	requireQuickstartExit(t, pruned, "network prune netprune")
	if pruned.stdout != "netprune\n" {
		t.Fatalf("network prune output = %q", pruned.stdout)
	}
	requireNetworkRemoved(t, ctx, h, pruneRecord)
	delete(trackedNetworks, pruneRecord.ID)

	requireQuickstartExit(t, run("stop", "net-a"), "stop net-a")
	requireHostInterface(t, ctx, h, memberA.EpairHost, false)
	requireQuickstartExit(t, run("rm", "net-a"), "rm net-a")
	requireJailRemoved(t, ctx, env, netA)
	app = inspectNetworkJSON(t, run, "netapp")
	for _, membership := range app.Memberships {
		if membership.JailID == netA.ID {
			t.Fatalf("removed net-a membership remains: %+v", membership)
		}
	}
	if count := networkLeaseCount(t, app.ID, "10.60.0.129"); count != 0 {
		t.Fatalf("rm net-a retained 10.60.0.129 lease")
	}
	reused := networkConnectStopped(t, ctx, h, env, run, "netapp", "net-conn", "10.60.0.129")
	disconnectResult = run("network", "disconnect", "netapp", "net-conn")
	requireQuickstartExit(t, disconnectResult, "network disconnect reused net-conn")
	requireHostInterface(t, ctx, h, reused.EpairHost, false)
	requireHostInterface(t, ctx, h, baseStatic.EpairHost, false)

	requireQuickstartExit(t, run("rm", "net-conn", "net-b", "net-static"), "rm remaining jails")
	for _, record := range []jail.Jail{netConn, netB, netStatic} {
		requireJailRemoved(t, ctx, env, record)
	}
	for _, networkID := range []string{app.ID, internal.ID} {
		record := requireNetworkStateRecord(t, networkID)
		if len(record.Memberships) != 0 {
			t.Fatalf("network %s retains memberships after rm jails: %+v",
				record.Name, record.Memberships)
		}
		if count := networkLeaseCount(t, networkID, ""); count != 0 {
			t.Fatalf("network %s retains %d leases after rm jails", record.Name, count)
		}
	}

	removeNetworks := run("network", "rm", "netapp", "netinternal", "netowned", "netkeep")
	requireQuickstartExit(t, removeNetworks, "network rm remaining")
	if fields := strings.Fields(removeNetworks.stdout); len(fields) != 4 {
		t.Fatalf("network rm output = %q", removeNetworks.stdout)
	}
	for _, name := range []string{"netapp", "netinternal", "netowned", "netkeep"} {
		requireQuickstartOutput(t, removeNetworks.stdout, name+"\n")
	}
	for _, record := range trackedNetworks {
		requireNetworkRemoved(t, ctx, h, record)
	}
	for _, ref := range []string{"netapp", "netinternal", "netowned", "netkeep", "netprune"} {
		result := run("network", "inspect", ref)
		if result.exit == 0 || !strings.Contains(result.stderr, "not found") {
			t.Fatalf("inspect removed network %s = exit %d stderr %q",
				ref, result.exit, result.stderr)
		}
	}
	remaining := run("network", "ls", "--filter", "label=role=backend", "--format", "json")
	requireQuickstartExit(t, remaining, "network ls after removal")
	if records := decodeFormatJSON[[]vnet.NetworkRecord](t, remaining.stdout); len(records) != 0 {
		t.Fatalf("removed networks remain in ls: %+v", records)
	}
	requireNoNetworkJournalOrTempResidue(t)
}
