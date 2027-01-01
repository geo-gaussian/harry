//go:build freebsd

package e2e

// cspell:ignore vnetapp vnetinternal vnet-web vnet-peer vnet-default badpub

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func requireNoMembership(t *testing.T, record vnet.NetworkRecord, jailID string) {
	t.Helper()
	for _, membership := range record.Memberships {
		if membership.JailID == jailID {
			t.Fatalf("network %s still has membership %+v", record.Name, membership)
		}
	}
}

func requireNoOwnershipNamed(t *testing.T, kind, name string) {
	t.Helper()
	ownership, err := helperState(t).LoadOwnership()
	if err != nil {
		t.Fatalf("loading helper ownership: %v", err)
	}
	for _, record := range ownership.Records {
		if record.Kind == kind && record.Name == name {
			t.Fatalf("ownership %s/%s remains: %+v", kind, name, record)
		}
	}
}

func requireNoHostEpairs(t *testing.T, ctx context.Context, h *harness, names []string) {
	t.Helper()
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		requireHostInterface(t, ctx, h, name, false)
	}
}

func jailDatasetCount(t *testing.T, ctx context.Context, env *failureEnvironment) int {
	t.Helper()
	names, err := zfs.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets: %v", err)
	}
	prefix := env.datasetRoot + "/jails/"
	count := 0
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			count++
		}
	}
	return count
}

func waitForVNETPeerResponse(ctx context.Context, t *testing.T,
	run func(...string) quickstartResult, jailName, address string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	script := fmt.Sprintf("printf 'GET / HTTP/1.0\\r\\n\\r\\n' | /usr/bin/nc -w 2 %s 80", address)
	for {
		result := run("exec", jailName, "/bin/sh", "-c", script)
		if result.exit == 0 && strings.Contains(result.stdout, "ok") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("jail %s could not reach %s: exit=%d stdout=%q stderr=%q",
				jailName, address, result.exit, result.stdout, result.stderr)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestVNETJailsPublishingInternalAndLegacyGating exercises VNET jail network
// stacks, the default network, running and stopped connect/disconnect, pf
// publishing/NAT and cleanup, internal-network publishing rejection, and
// explicit legacy loopback-alias gating without silent conversion.
func TestVNETJailsPublishingInternalAndLegacyGating(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 41, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}

	created := run("network", "create", "--subnet", "10.70.0.0/24", "vnetapp")
	requireQuickstartExit(t, created, "network create vnetapp")
	app := inspectNetworkJSON(t, run, "vnetapp")
	requireNetworkAnchor(t, ctx, h, app)
	created = run("network", "create", "--internal", "--subnet", "10.71.0.0/24", "vnetinternal")
	requireQuickstartExit(t, created, "network create vnetinternal")
	internal := inspectNetworkJSON(t, run, "vnetinternal")
	requireNetworkAnchor(t, ctx, h, internal)

	hostPort := 22000 + os.Getpid()%10000
	webScript := "while true; do printf 'HTTP/1.1 200 OK\\r\\nContent-Length: 2\\r\\n" +
		"Connection: close\\r\\n\\r\\nok' | /usr/bin/nc -4 -l 80; done"
	webRun := run("run", "-d", "--name", "vnet-web", "--network", "vnetapp",
		"-p", fmt.Sprintf("%d:80", hostPort), "freebsd:14.5-RELEASE",
		"/bin/sh", "-c", webScript)
	requireQuickstartExit(t, webRun, "run vnet-web")
	webID := strings.TrimSpace(webRun.stdout)
	if !quickstartJailID.MatchString(webID) {
		t.Fatalf("vnet-web id = %q", webID)
	}
	waitForJail(ctx, t, jail.New(h.host), "vnet-web")
	webRecord := lifecycleRecord(t, ctx, env, webID)
	if webRecord.NetworkMode != jail.NetworkModeVNET || len(webRecord.Networks) != 1 ||
		webRecord.Networks[0].NetworkName != "vnetapp" || webRecord.Address != "10.70.0.2" ||
		len(webRecord.Ports) != 1 || webRecord.Ports[0].HostPort != fmt.Sprint(hostPort) {
		t.Fatalf("vnet-web record = %+v", webRecord)
	}
	webMember := networkMembershipFor(t, inspectNetworkJSON(t, run, "vnetapp"), webID)
	if webMember.IPAddress != "10.70.0.2" || webMember.State != vnet.MembershipActive {
		t.Fatalf("vnet-web membership = %+v", webMember)
	}
	requireNetworkLease(t, app.ID, "10.70.0.2")
	h.requireOnlyGatewayAddress(ctx, t, env.interfaceName, env.gateway)
	appBridge := requireHostInterface(t, ctx, h, app.Bridge, true)
	requireQuickstartOutput(t, appBridge, "10.70.0.1", webMember.EpairHost)
	requireHostInterface(t, ctx, h, webMember.EpairJail, false)
	webIfconfig := run("exec", "vnet-web", "/sbin/ifconfig")
	requireQuickstartExit(t, webIfconfig, "exec vnet-web ifconfig")
	requireQuickstartOutput(t, webIfconfig.stdout, "10.70.0.2", webMember.EpairJail)
	waitForPublishedPort(ctx, t, h, hostPort, "vnet-web", webID, webRecord.Address)
	ps := run("ps")
	requireQuickstartExit(t, ps, "ps with VNET published port")
	requireQuickstartOutput(t, ps.stdout, fmt.Sprintf("%d->80/tcp", hostPort))
	redirects := runHostCommand(ctx, t, h, "/sbin/pfctl", "-a", "harry/"+webID, "-sn")
	requireQuickstartOutput(t, redirects, webRecord.Address, fmt.Sprint(hostPort), "port 80")

	peerRun := run("run", "-d", "--name", "vnet-peer", "--network", "vnetapp",
		"freebsd:14.5-RELEASE", "/bin/sh", "-c", lifecycleSleepScript)
	requireQuickstartExit(t, peerRun, "run vnet-peer")
	peerID := strings.TrimSpace(peerRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), "vnet-peer")
	peerRecord := lifecycleRecord(t, ctx, env, peerID)
	if peerRecord.NetworkMode != jail.NetworkModeVNET || len(peerRecord.Networks) != 1 ||
		peerRecord.Networks[0].NetworkName != "vnetapp" || peerRecord.Address != "10.70.0.3" {
		t.Fatalf("vnet-peer record = %+v", peerRecord)
	}
	peerMember := networkMembershipFor(t, inspectNetworkJSON(t, run, "vnetapp"), peerID)
	requireNetworkLease(t, app.ID, "10.70.0.3")
	appBridge = requireHostInterface(t, ctx, h, app.Bridge, true)
	requireQuickstartOutput(t, appBridge, peerMember.EpairHost)
	requireHostInterface(t, ctx, h, peerMember.EpairJail, false)
	peerIfconfig := run("exec", "vnet-peer", "/sbin/ifconfig")
	requireQuickstartExit(t, peerIfconfig, "exec vnet-peer ifconfig")
	requireQuickstartOutput(t, peerIfconfig.stdout, "10.70.0.3", peerMember.EpairJail)
	if strings.Contains(peerIfconfig.stdout, webMember.EpairJail) {
		t.Fatalf("VNET jails share an interface namespace:\n%s", peerIfconfig.stdout)
	}
	waitForVNETPeerResponse(ctx, t, run, "vnet-peer", "10.70.0.2")

	defaultRun := run("run", "-d", "--name", "vnet-default", "freebsd:14.5-RELEASE",
		"/bin/sh", "-c", lifecycleSleepScript)
	requireQuickstartExit(t, defaultRun, "run default-network jail")
	defaultID := strings.TrimSpace(defaultRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), "vnet-default")
	defaultRecord := lifecycleRecord(t, ctx, env, defaultID)
	if defaultRecord.NetworkMode != jail.NetworkModeVNET || len(defaultRecord.Networks) != 1 ||
		defaultRecord.Networks[0].NetworkName != "harry" || defaultRecord.Address != env.jailAddress {
		t.Fatalf("vnet-default record = %+v", defaultRecord)
	}
	harry := inspectNetworkJSON(t, run, "harry")
	if harry.Subnet != env.subnet || harry.Gateway != env.gateway ||
		harry.Bridge != "harry"+harry.ID[:8] {
		t.Fatalf("default network = %+v", harry)
	}
	defaultMember := networkMembershipFor(t, harry, defaultID)
	requireNetworkLease(t, harry.ID, env.jailAddress)
	requireNetworkAnchor(t, ctx, h, harry)
	defaultBridge := requireHostInterface(t, ctx, h, harry.Bridge, true)
	requireQuickstartOutput(t, defaultBridge, env.gateway, defaultMember.EpairHost)
	requireHostInterface(t, ctx, h, defaultMember.EpairJail, false)
	defaultIfconfig := run("exec", "vnet-default", "/sbin/ifconfig")
	requireQuickstartExit(t, defaultIfconfig, "exec vnet-default ifconfig")
	requireQuickstartOutput(t, defaultIfconfig.stdout, env.jailAddress, defaultMember.EpairJail)
	refusedDefault := run("network", "rm", "harry")
	if refusedDefault.exit == 0 || !strings.Contains(refusedDefault.stderr, "default network cannot be removed") {
		t.Fatalf("rm default network = exit %d stderr %q", refusedDefault.exit, refusedDefault.stderr)
	}

	connect := run("network", "connect", "vnetinternal", "vnet-peer",
		"--ip", "10.71.0.20", "--alias", "peer-svc")
	requireQuickstartExit(t, connect, "network connect running peer")
	peerInternal := networkMembershipFor(t, inspectNetworkJSON(t, run, "vnetinternal"), peerID)
	if peerInternal.IPAddress != "10.71.0.20" ||
		strings.Join(peerInternal.Aliases, ",") != "peer-svc" {
		t.Fatalf("running connect membership = %+v", peerInternal)
	}
	requireNetworkLease(t, internal.ID, "10.71.0.20")
	internalBridge := requireHostInterface(t, ctx, h, internal.Bridge, true)
	requireQuickstartOutput(t, internalBridge, peerInternal.EpairHost)
	requireHostInterface(t, ctx, h, peerInternal.EpairJail, false)
	peerIfconfig = run("exec", "vnet-peer", "/sbin/ifconfig")
	requireQuickstartExit(t, peerIfconfig, "exec vnet-peer ifconfig after connect")
	requireQuickstartOutput(t, peerIfconfig.stdout, "10.70.0.3", "10.71.0.20", peerInternal.EpairJail)
	peerRecord = lifecycleRecord(t, ctx, env, peerID)
	if len(peerRecord.Networks) != 2 || peerRecord.Address != "10.70.0.3" ||
		peerRecord.Networks[1].NetworkName != "vnetinternal" ||
		peerRecord.Networks[1].IPAddress != "10.71.0.20" ||
		strings.Join(peerRecord.Networks[1].Aliases, ",") != "peer-svc" {
		t.Fatalf("peer record after running connect = %+v", peerRecord)
	}
	disconnect := run("network", "disconnect", "vnetinternal", "vnet-peer")
	requireQuickstartExit(t, disconnect, "network disconnect running peer")
	requireNoMembership(t, inspectNetworkJSON(t, run, "vnetinternal"), peerID)
	if count := networkLeaseCount(t, internal.ID, ""); count != 0 {
		t.Fatalf("running disconnect retained %d internal leases", count)
	}
	requireHostInterface(t, ctx, h, peerInternal.EpairHost, false)
	peerIfconfig = run("exec", "vnet-peer", "/sbin/ifconfig")
	requireQuickstartExit(t, peerIfconfig, "exec vnet-peer ifconfig after disconnect")
	if strings.Contains(peerIfconfig.stdout, "10.71.0.20") ||
		strings.Contains(peerIfconfig.stdout, peerInternal.EpairJail) {
		t.Fatalf("running disconnect left interface inside jail:\n%s", peerIfconfig.stdout)
	}
	if peerRecord = lifecycleRecord(t, ctx, env, peerID); len(peerRecord.Networks) != 1 {
		t.Fatalf("peer record after running disconnect = %+v", peerRecord)
	}

	connect = run("network", "connect", "vnetinternal", "vnet-web", "--ip", "10.71.0.10")
	requireQuickstartExit(t, connect, "network connect web internal")
	webInternal := networkMembershipFor(t, inspectNetworkJSON(t, run, "vnetinternal"), webID)
	if webInternal.IPAddress != "10.71.0.10" {
		t.Fatalf("web internal membership = %+v", webInternal)
	}
	refuse := run("network", "disconnect", "vnetapp", "vnet-web")
	if refuse.exit == 0 || !strings.Contains(refuse.stderr, "requires --force") {
		t.Fatalf("disconnect published primary = exit %d stderr %q", refuse.exit, refuse.stderr)
	}
	waitForPublishedPort(ctx, t, h, hostPort, "vnet-web", webID, webRecord.Address)
	forced := run("network", "disconnect", "--force", "vnetapp", "vnet-web")
	requireQuickstartExit(t, forced, "force disconnect published primary")
	assertPublishedPortClosed(ctx, t, h, hostPort)
	if webRecord = lifecycleRecord(t, ctx, env, webID); len(webRecord.Networks) != 1 ||
		webRecord.Networks[0].NetworkName != "vnetinternal" ||
		webRecord.Address != "10.71.0.10" || len(webRecord.Ports) != 0 {
		t.Fatalf("web record after forced disconnect = %+v", webRecord)
	}
	for _, flag := range []string{"-sn", "-sr"} {
		if output := runHostCommand(ctx, t, h, "/sbin/pfctl", "-a", "harry/"+webID, flag); strings.TrimSpace(output) != "" {
			t.Fatalf("forced disconnect left redirect %s rules:\n%s", flag, output)
		}
	}
	ports, err := state.New(env.dataDir).LoadPorts(ctx)
	if err != nil {
		t.Fatalf("loading ports after forced disconnect: %v", err)
	}
	for _, allocation := range ports.Ports {
		if allocation.JailID == webID {
			t.Fatalf("forced disconnect left port allocation: %+v", allocation)
		}
	}
	requireNoMembership(t, inspectNetworkJSON(t, run, "vnetapp"), webID)
	requireHostInterface(t, ctx, h, webMember.EpairHost, false)
	internalBridge = requireHostInterface(t, ctx, h, internal.Bridge, true)
	requireQuickstartOutput(t, internalBridge, webInternal.EpairHost)
	requireHostInterface(t, ctx, h, webInternal.EpairHost, true)
	requireHostInterface(t, ctx, h, webInternal.EpairJail, false)
	webIfconfig = run("exec", "vnet-web", "/sbin/ifconfig")
	requireQuickstartExit(t, webIfconfig, "exec vnet-web ifconfig after force disconnect")
	if strings.Contains(webIfconfig.stdout, "10.70.0.2") {
		t.Fatalf("forced disconnect left primary address inside jail:\n%s", webIfconfig.stdout)
	}
	requireQuickstartOutput(t, webIfconfig.stdout, "10.71.0.10")

	internalBefore := inspectNetworkJSON(t, run, "vnetinternal")
	leaseCount := networkLeaseCount(t, internal.ID, "")
	jailCount := jailDatasetCount(t, ctx, env)
	anchorsBefore := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sA")
	badPort := hostPort + 1
	badRun := run("run", "-d", "--name", "badpub", "--network", "vnetinternal",
		"-p", fmt.Sprintf("%d:80", badPort), "freebsd:14.5-RELEASE", "/bin/sh", "-c", lifecycleSleepScript)
	if badRun.exit == 0 || !strings.Contains(badRun.stderr, "internal network") {
		t.Fatalf("internal publish = exit %d stderr %q", badRun.exit, badRun.stderr)
	}
	internalNow := inspectNetworkJSON(t, run, "vnetinternal")
	if len(internalNow.Memberships) != len(internalBefore.Memberships) {
		t.Fatalf("internal publish mutated memberships: %+v", internalNow.Memberships)
	}
	if networkLeaseCount(t, internal.ID, "") != leaseCount {
		t.Fatal("internal publish changed helper leases")
	}
	if jailDatasetCount(t, ctx, env) != jailCount {
		t.Fatal("internal publish created a jail clone dataset")
	}
	requireNoOwnershipNamed(t, "jail", "badpub")
	jails, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails after internal publish rejection: %v", err)
	}
	for _, record := range jails.Jails {
		if record.Name == "badpub" {
			t.Fatalf("internal publish recorded jail: %+v", record)
		}
	}
	if anchors := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sA"); anchors != anchorsBefore {
		t.Fatalf("internal publish changed pf anchors:\nbefore:\n%s\nafter:\n%s", anchorsBefore, anchors)
	}

	epairs := []string{
		webMember.EpairHost, webMember.EpairJail, peerMember.EpairHost, peerMember.EpairJail,
		peerInternal.EpairHost, peerInternal.EpairJail, defaultMember.EpairHost,
		defaultMember.EpairJail, webInternal.EpairHost, webInternal.EpairJail,
	}
	records := []jail.Jail{webRecord, peerRecord, defaultRecord}
	for _, name := range []string{"vnet-web", "vnet-peer", "vnet-default"} {
		requireQuickstartExit(t, run("stop", name), "stop "+name)
	}
	for _, record := range records {
		result := run("rm", record.Name)
		if result.exit != 0 {
			mountpoint := "/" + record.Dataset
			for _, command := range [][]string{
				{"/usr/sbin/jls", "-v"},
				{"/bin/ps", "-axo", "pid,jid,stat,command"},
				{"/sbin/zfs", "list", "-t", "all", "-H", "-o",
					"name,mounted,mountpoint,clones", "-r", record.Dataset},
				{"/sbin/zfs", "destroy", "-r", record.Dataset},
				{"/sbin/umount", mountpoint},
				{"/sbin/umount", "-f", mountpoint},
			} {
				output, err := h.host.Run(ctx, command[0], command[1:]...)
				t.Logf("rm %s diagnostics %v: err=%v exit=%d stdout=%s stderr=%s",
					record.Name, command, err, output.ExitCode, output.Stdout, output.Stderr)
			}
			output, err := h.host.Run(ctx, "/usr/bin/procstat", "-f", "-a")
			t.Logf("rm %s procstat: err=%v exit=%d stderr=%s\n%s", record.Name, err,
				output.ExitCode, output.Stderr, output.Stdout)
			mountOutput, mountErr := h.host.Run(ctx, "/sbin/mount")
			t.Logf("rm %s mount: err=%v exit=%d stdout=%s stderr=%s", record.Name,
				mountErr, mountOutput.ExitCode, mountOutput.Stdout, mountOutput.Stderr)
		}
		requireQuickstartExit(t, result, "rm "+record.Name)
		requireJailRemoved(t, ctx, env, record)
	}
	requireNoHostEpairs(t, ctx, h, epairs)
	requireQuickstartExit(t, run("network", "rm", "vnetapp", "vnetinternal"), "remove custom networks")
	requireNetworkRemoved(t, ctx, h, app)
	requireNetworkRemoved(t, ctx, h, internal)
	harry = inspectNetworkJSON(t, run, "harry")
	if len(harry.Memberships) != 0 || networkLeaseCount(t, harry.ID, "") != 0 {
		t.Fatalf("default network retained runtime state: %+v", harry)
	}
	env.assertNoJail(t, ctx, "")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	h.requireOnlyGatewayAddress(ctx, t, env.interfaceName, env.gateway)
	requireNoNetworkJournalOrTempResidue(t)

	legacyRecord := fmt.Sprintf(
		`{"schema_version":2,"jails":[{"id":"a1b2c3d4e5","name":"legacy",`+
			`"state":"stopped","runtime_mode":"entry-point","network_mode":"loopback-alias",`+
			`"restart_policy":"no","address":"10.97.42.99","dataset":"%s/jails/a1b2c3d4e5"}]}`,
		env.datasetRoot)
	if err := os.WriteFile(filepath.Join(env.dataDir, state.JailsName),
		[]byte(legacyRecord), 0o600); err != nil {
		t.Fatalf("writing legacy jails state: %v", err)
	}
	legacyPS := run("ps", "-a")
	requireQuickstartExit(t, legacyPS, "ps legacy state")
	requireQuickstartOutput(t, legacyPS.stdout, "legacy", "stopped")
	raw, err := os.ReadFile(filepath.Join(env.dataDir, state.JailsName))
	if err != nil {
		t.Fatalf("reading migrated jails state: %v", err)
	}
	if onDisk := decodeFormatJSON[state.JailsFile](t, string(raw)); onDisk.SchemaVersion != state.JailsSchemaVersion {
		t.Fatalf("legacy schema version = %d, want %d", onDisk.SchemaVersion, state.JailsSchemaVersion)
	}
	migrated, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil || len(migrated.Jails) != 1 ||
		migrated.Jails[0].NetworkMode != jail.NetworkLoopbackAlias ||
		len(migrated.Jails[0].Networks) != 0 {
		t.Fatalf("migrated legacy record = %+v, %v", migrated.Jails, err)
	}
	foundMigration := false
	for _, event := range loadFailureEvents(t, env.dataDir) {
		if event.Action == state.ActionStateMigrate && event.Subject == state.JailsName &&
			event.Outcome == state.OutcomeSuccess &&
			event.Detail["from_version"] == float64(2) &&
			event.Detail["to_version"] == float64(3) {
			foundMigration = true
		}
	}
	if !foundMigration {
		t.Fatal("legacy jails migration event is missing")
	}
	for _, legacyCommand := range [][]string{
		{"start", "legacy"},
		{"restart", "legacy"},
		{"network", "connect", "harry", "legacy"},
		{"network", "disconnect", "harry", "legacy"},
	} {
		result := run(legacyCommand...)
		if result.exit == 0 || !strings.Contains(result.stderr, jail.ErrLegacyLoopback.Error()) ||
			!strings.Contains(result.stderr, jail.MigrationGuide) ||
			!strings.Contains(result.stderr, jail.LegacyJailsPath) {
			t.Fatalf("legacy %v = exit %d stderr %q", legacyCommand, result.exit, result.stderr)
		}
		if current, err := state.New(env.dataDir).LoadJails(ctx); err != nil ||
			len(current.Jails) != 1 || current.Jails[0].NetworkMode != jail.NetworkLoopbackAlias {
			t.Fatalf("legacy record changed after %v: %+v, %v", legacyCommand, current.Jails, err)
		}
	}
	requireQuickstartExit(t, run("rm", "legacy"), "remove legacy record")
	afterLegacy, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil || len(afterLegacy.Jails) != 0 {
		t.Fatalf("jails after legacy removal = %+v, %v", afterLegacy.Jails, err)
	}
	removedEvent := false
	for _, record := range loadFailureEvents(t, env.dataDir) {
		if record.Action == "jail.rm" && record.Subject == "a1b2c3d4e5" &&
			record.Outcome == state.OutcomeSuccess {
			removedEvent = true
		}
	}
	if !removedEvent {
		t.Fatal("legacy removal event is missing")
	}
	env.assertNoJail(t, ctx, "legacy")
	h.requireOnlyGatewayAddress(ctx, t, env.interfaceName, env.gateway)
	if _, err := os.Stat(filepath.Join(env.dataDir, state.JailsName)); err != nil {
		t.Fatalf("jails state after legacy removal: %v", err)
	}
}
