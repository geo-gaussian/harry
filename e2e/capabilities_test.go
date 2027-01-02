//go:build freebsd

package e2e

// cspell:ignore Wextra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const capabilityProbeImage = "capability-probe:latest"

type capabilityEnvironment struct {
	t            *testing.T
	h            *harness
	ctx          context.Context
	env          *failureEnvironment
	cli          string
	clientBinary string
	configPath   string
	dataDir      string
	workDir      string
	credential   *syscall.Credential
	uid          uint32
	gid          uint32
	networkName  string
	networkID    string
}

func capabilityFixtureDir(h *harness) string {
	return filepath.Join(h.root, "e2e", "testdata", "capabilities")
}
func compileCapabilityProbe(t *testing.T, ctx context.Context, h *harness, sourceDir, contextDir string) string {
	t.Helper()
	source := filepath.Join(sourceDir, "ipc_probe.c")
	binary := filepath.Join(contextDir, "ipc-probe")
	result, err := h.host.Run(ctx, "/usr/bin/cc", "-O2", "-Wall", "-Wextra", "-o", binary, source)
	if err != nil {
		t.Fatalf("compiling capability probe: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("compiling capability probe exited %d:\n%s", result.ExitCode, result.Stderr)
	}
	mustOK(t, os.Chmod(binary, 0o755), "setting capability probe mode")
	return binary
}
func buildCapabilityProbeImage(
	t *testing.T, ctx context.Context, h *harness, env *failureEnvironment, cli, contextDir string,
) string {
	t.Helper()
	built := runQuickstartCLI(ctx, t, cli, env.config,
		"build", "-t", capabilityProbeImage, contextDir)
	requireQuickstartExit(t, built, "build capability probe image")
	requireQuickstartOutput(t, built.stdout, "built "+capabilityProbeImage+"@sha256:")
	return capabilityProbeImage
}
func newCapabilityEnvironment(
	t *testing.T, ctx context.Context, h *harness, env *failureEnvironment, cli string,
) *capabilityEnvironment {
	t.Helper()
	operatorCLI := copySecurityBinary(t, cli, "capability-cli")
	executable, err := os.Executable()
	mustOK(t, err, "resolving the E2E test binary")
	clientBinary := copySecurityBinary(t, executable, "capability-client")
	_, gid, _ := hostOwnerMode(t, helperSocketPath)
	const uid = uint32(65534)
	workDir, err := os.MkdirTemp("/tmp", "harry-e2e-capabilities-")
	mustOK(t, err, "creating capability operator workspace")
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	mustOK(t, os.Chmod(workDir, 0o700), "setting capability workspace mode")
	mustOK(t, os.Chown(workDir, int(uid), int(gid)), "chown capability workspace")
	dataDir := filepath.Join(workDir, "state")
	for _, path := range []string{dataDir, filepath.Join(dataDir, "logs")} {
		mustOK(t, os.MkdirAll(path, 0o700), "creating capability state directory")
		mustOK(t, os.Chown(path, int(uid), int(gid)), "chown capability state directory")
		mustOK(t, os.Chmod(path, 0o700), "setting capability state directory mode")
	}
	configPath := filepath.Join(workDir, "config.yaml")
	contents := e2eConfigContents(
		h.pool, env.datasetRoot, dataDir, env.interfaceName, env.subnet, defaultE2EMirror)
	mustOK(t, os.WriteFile(configPath, []byte(contents), 0o600), "writing capability operator config")
	mustOK(t, os.Chown(configPath, int(uid), int(gid)), "chown capability operator config")
	mustOK(t, os.Chmod(configPath, 0o600), "setting capability operator config mode")
	images, err := os.ReadFile(filepath.Join(env.dataDir, state.ImagesName))
	mustOK(t, err, "reading seeded capability images state")
	imagesPath := filepath.Join(dataDir, state.ImagesName)
	mustOK(t, os.WriteFile(imagesPath, images, 0o600), "writing capability operator images state")
	mustOK(t, os.Chown(imagesPath, int(uid), int(gid)), "chown capability operator images state")
	mustOK(t, os.Chmod(imagesPath, 0o600), "setting capability operator images state mode")
	op := &capabilityEnvironment{
		t: t, h: h, ctx: ctx, env: env, cli: operatorCLI, clientBinary: clientBinary,
		configPath: configPath, dataDir: dataDir, workDir: workDir,
		credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{gid}},
		uid:        uid, gid: gid,
	}
	t.Cleanup(func() { op.cleanup(t) })
	return op
}
func (c *capabilityEnvironment) operatorEnv() []string {
	return []string{
		"HOME=" + c.workDir, "USER=nobody", "LOGNAME=nobody", "PATH=/nonexistent",
	}
}
func (c *capabilityEnvironment) run(args ...string) quickstartResult {
	c.t.Helper()
	full := append([]string{"--config", c.configPath}, args...)
	return runHelperTestCLI(c.ctx, c.t, c.cli, c.credential, c.operatorEnv(), full...)
}
func (c *capabilityEnvironment) cleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	file := decodeCapabilityState[state.JailsFile](t, filepath.Join(c.dataDir, state.JailsName))
	for _, record := range file.Jails {
		full := []string{"--config", c.configPath, "stop", record.Name}
		_ = runHelperTestCLI(ctx, t, c.cli, c.credential, c.operatorEnv(), full...)
		full = []string{"--config", c.configPath, "rm", record.Name}
		_ = runHelperTestCLI(ctx, t, c.cli, c.credential, c.operatorEnv(), full...)
	}
	if c.networkName != "" {
		full := []string{"--config", c.configPath, "network", "rm", c.networkName}
		_ = runHelperTestCLI(ctx, t, c.cli, c.credential, c.operatorEnv(), full...)
	}
}
func (c *capabilityEnvironment) createNetwork(t *testing.T, name, cidr string) vnet.NetworkRecord {
	t.Helper()
	created := c.run("network", "create", "--subnet", cidr, name)
	requireQuickstartExit(t, created, "operator network create "+name)
	if created.stdout != name+"\n" {
		t.Fatalf("network create output = %q, want %q", created.stdout, name+"\n")
	}
	c.networkName = name
	record := inspectNetworkJSON(t, c.run, name)
	c.networkID = record.ID
	if record.OwnerUID != c.uid || record.Internal || record.Bridge == "" {
		t.Fatalf("operator network = %+v, want owned by %d", record, c.uid)
	}
	requireNetworkOwnership(t, "network", record.ID, "", c.uid)
	requireHostInterface(t, c.ctx, c.h, record.Bridge, true)
	requireNetworkAnchor(t, c.ctx, c.h, record)
	return record
}
func decodeCapabilityState[T any](t *testing.T, path string) T {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var zero T
		return zero
	}
	mustOK(t, err, "reading operator state "+path)
	var value T
	mustOK(t, json.Unmarshal(data, &value), "decoding operator state "+path)
	return value
}
func (c *capabilityEnvironment) jailsState(t *testing.T) state.JailsFile {
	t.Helper()
	return decodeCapabilityState[state.JailsFile](t, filepath.Join(c.dataDir, state.JailsName))
}
func (c *capabilityEnvironment) loadJail(t *testing.T, ref string) jail.Jail {
	t.Helper()
	file := c.jailsState(t)
	for _, record := range file.Jails {
		if record.ID == ref || record.Name == ref {
			return record
		}
	}
	t.Fatalf("operator jail %q not found in state: %+v", ref, file.Jails)
	return jail.Jail{}
}
func (c *capabilityEnvironment) inspectCapabilities(t *testing.T, ref string, want []string) map[string]any {
	t.Helper()
	result := c.run("inspect", "--format", "json", ref)
	requireQuickstartExit(t, result, "inspect "+ref)
	records := decodeFormatJSON[[]map[string]any](t, result.stdout)
	if len(records) != 1 {
		t.Fatalf("inspect %s returned %d records: %s", ref, len(records), result.stdout)
	}
	raw, ok := records[0]["capabilities"]
	if !ok {
		t.Fatalf("inspect %s has no capabilities field: %+v", ref, records[0])
	}
	values, ok := raw.([]any)
	if !ok {
		t.Fatalf("inspect %s capabilities = %#v, want JSON array", ref, raw)
	}
	got := make([]string, len(values))
	for index, value := range values {
		text, ok := value.(string)
		if !ok {
			t.Fatalf("inspect %s capability %d = %#v, want string", ref, index, value)
		}
		got[index] = text
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("inspect %s capabilities = %v, want %v", ref, got, want)
	}
	return records[0]
}
func (c *capabilityEnvironment) requireTemplateCapabilities(t *testing.T, ref, want string) {
	t.Helper()
	result := c.run("inspect", "--format", "{{range .capabilities}}{{.}},{{end}}", ref)
	requireQuickstartExit(t, result, "template inspect "+ref)
	if result.stdout != want {
		t.Fatalf("template capabilities for %s = %q, want %q", ref, result.stdout, want)
	}
}
func helperJailConfigPath(name string) string {
	return filepath.Join(helper.DefaultRuntimeJailDir, name+".conf")
}
func requireCapabilityConfig(t *testing.T, path string, want, absent, forbidden []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	mustOK(t, err, "reading jail config "+path)
	text := string(data)
	last := -1
	for _, capability := range want {
		line := capability + " = \"new\";"
		index := strings.Index(text, line)
		if index < 0 {
			t.Fatalf("config %s missing %q:\n%s", path, line, text)
		}
		if index < last {
			t.Fatalf("config %s capability %q is out of order:\n%s", path, capability, text)
		}
		last = index
	}
	for _, capability := range absent {
		if strings.Contains(text, capability+" = ") {
			t.Fatalf("config %s contains unexpected %q:\n%s", path, capability, text)
		}
	}
	for _, token := range forbidden {
		if strings.Contains(text, token) {
			t.Fatalf("config %s contains forbidden %q:\n%s", path, token, text)
		}
	}
}
func readOperatorAudit(t *testing.T) []helper.AuditRecord {
	t.Helper()
	path := filepath.Join(helperStateDir, helper.DefaultAuditLogName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return loadAuditRecords(t, path)
}
func requireAuditRecord(
	t *testing.T, records []helper.AuditRecord,
	match func(helper.AuditRecord) bool, description string,
) {
	t.Helper()
	for _, record := range records {
		if match(record) {
			return
		}
	}
	t.Fatalf("helper audit has no %s: %+v", description, records)
}
func (c *capabilityEnvironment) requireJailOwnership(t *testing.T, record jail.Jail) {
	t.Helper()
	ownership, err := helperState(t).LoadOwnership()
	mustOK(t, err, "loading helper ownership")
	for _, owned := range ownership.Records {
		if owned.Kind == "jail" && owned.Name == record.Name {
			if owned.ID != record.ID || owned.OwnerUID != c.uid {
				t.Fatalf("jail ownership = %+v, want id=%s uid=%d", owned, record.ID, c.uid)
			}
			return
		}
	}
	t.Fatalf("jail ownership %s is missing: %+v", record.Name, ownership.Records)
}
func (c *capabilityEnvironment) assertNoJailResidue(
	t *testing.T, record jail.Jail, networkName string,
) {
	t.Helper()
	file := c.jailsState(t)
	for _, current := range file.Jails {
		if current.ID == record.ID || current.Name == record.Name {
			t.Fatalf("operator jail record remains after removal: %+v", current)
		}
	}
	exists, err := zfs.New(c.h.host).Exists(c.ctx, record.Dataset)
	mustOK(t, err, "checking removed jail dataset")
	if exists {
		t.Fatalf("jail clone %s remains", record.Dataset)
	}
	if record.ConfigPath != "" {
		if _, err := os.Stat(record.ConfigPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("user jail config %s remains (err=%v)", record.ConfigPath, err)
		}
	}
	if _, err := os.Stat(helperJailConfigPath(record.Name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("helper jail config %s remains (err=%v)", helperJailConfigPath(record.Name), err)
	}
	runtimes, err := jail.New(c.h.host).List(c.ctx)
	mustOK(t, err, "listing host jails after removal")
	for _, runtime := range runtimes {
		if runtime.Name == record.Name || runtime.Path == "/"+record.Dataset {
			t.Fatalf("jail %s remains running at %s", runtime.Name, runtime.Path)
		}
	}
	ownership, err := helperState(t).LoadOwnership()
	mustOK(t, err, "loading helper ownership after removal")
	for _, owned := range ownership.Records {
		if owned.Kind == "jail" && (owned.ID == record.ID || owned.Name == record.Name) {
			t.Fatalf("jail ownership remains: %+v", owned)
		}
		if owned.Kind == "membership" && owned.Name == networkName+"/"+record.Name {
			t.Fatalf("membership ownership remains: %+v", owned)
		}
	}
	networks, err := helperState(t).LoadNetworks()
	mustOK(t, err, "loading helper networks after removal")
	for _, network := range networks.Networks {
		if network.ID != c.networkID {
			continue
		}
		for _, membership := range network.Memberships {
			if membership.JailID == record.ID {
				t.Fatalf("network membership remains: %+v", membership)
			}
		}
	}
	leases, err := helperState(t).LoadLeases()
	mustOK(t, err, "loading helper leases after removal")
	for _, lease := range leases.Addresses {
		if lease.ResourceKind == "membership" && lease.Address == record.Address {
			t.Fatalf("membership lease remains: %+v", lease)
		}
	}
	ports := decodeCapabilityState[state.PortsFile](t,
		filepath.Join(c.dataDir, state.PortsName))
	for _, allocation := range ports.Addresses {
		if allocation.JailID == record.ID {
			t.Fatalf("address allocation remains: %+v", allocation)
		}
	}
	for _, allocation := range ports.Ports {
		if allocation.JailID == record.ID {
			t.Fatalf("port allocation remains: %+v", allocation)
		}
	}
	for _, endpoint := range record.Networks {
		requireHostInterface(t, c.ctx, c.h, endpoint.EpairHost, false)
		requireHostInterface(t, c.ctx, c.h, endpoint.EpairJail, false)
	}
}
func (c *capabilityEnvironment) removeJail(t *testing.T, record jail.Jail, running bool) {
	t.Helper()
	if running {
		stopped := c.run("stop", record.Name)
		requireQuickstartExit(t, stopped, "stop "+record.Name)
	}
	removed := c.run("rm", record.Name)
	requireQuickstartExit(t, removed, "rm "+record.Name)
	c.assertNoJailResidue(t, record, c.networkName)
}
func capabilityProbeExec(
	t *testing.T, c *capabilityEnvironment, jailName, mode string, probeArgs ...string,
) quickstartResult {
	t.Helper()
	args := []string{"exec", jailName, "/bin/ipc-probe", mode}
	args = append(args, probeArgs...)
	return c.run(args...)
}
func requireProbeDisabled(t *testing.T, result quickstartResult, operation, key string) {
	t.Helper()
	if result.exit == 0 {
		t.Fatalf("default jail %s %s unexpectedly succeeded: %+v", operation, key, result)
	}
	requireQuickstartOutput(t, result.stderr+result.stdout, "Function not implemented")
}
func requireProbeSuccess(t *testing.T, result quickstartResult, operation, key string) {
	t.Helper()
	if result.exit != 0 {
		t.Fatalf("%s %s exited %d\nstdout:\n%s\nstderr:\n%s",
			operation, key, result.exit, result.stdout, result.stderr)
	}
}
func capabilityHostProbe(t *testing.T, ctx context.Context, h *harness, binary string, args ...string) {
	t.Helper()
	result, err := h.host.Run(ctx, binary, args...)
	if err != nil {
		t.Fatalf("host probe %v: %v", args, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("host probe %v exited %d:\n%s", args, result.ExitCode, result.Stderr)
	}
}
func TestTypedPrivateNamespaceCapabilitiesThroughHelper(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 42, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	contextDir := phase2CopyFixture(t, capabilityFixtureDir(h))
	probe := compileCapabilityProbe(t, ctx, h, capabilityFixtureDir(h), contextDir)
	image := buildCapabilityProbeImage(t, ctx, h, env, cli, contextDir)
	op := newCapabilityEnvironment(t, ctx, h, env, cli)
	suffix := strconv.Itoa(os.Getpid())
	networkName := "capnet" + suffix
	networkCIDR := fmt.Sprintf("10.78.%d.0/24", os.Getpid()%200+1)
	network := op.createNetwork(t, networkName, networkCIDR)
	disabledName := "cap-disabled-" + suffix
	aliasName := "cap-alias-" + suffix
	granularName := "cap-granular-" + suffix
	peerName := "cap-peer-" + suffix
	// Invalid CLI input must fail before reconciliation or helper mutation.
	ownershipBefore, err := helperState(t).LoadOwnership()
	mustOK(t, err, "loading helper ownership before invalid capabilities")
	networkBefore := inspectNetworkJSON(t, op.run, networkName)
	datasetsBefore := jailDatasetCount(t, ctx, env)
	auditBefore := len(readOperatorAudit(t))
	for _, invalid := range []struct {
		name  string
		flag  string
		value string
	}{
		{"unknown", "cap-add", "ALL"},
		{"mixed case", "cap-add", "SYSVSHM"},
		{"legacy inherit", "cap-add", "inherit"},
		{"legacy alias parameter", "cap-add", "allow.sysvipc"},
		{"raw parameter", "cap-add", "sysvshm=inherit"},
		{"empty csv token", "cap-add", "sysvshm,,sysvsem"},
		{"empty token", "cap-add", ""},
		{"blank drop", "cap-drop", " "},
	} {
		result := op.run("run", "-d", "--name", disabledName, "--network", networkName,
			"--"+invalid.flag, invalid.value, image, "/bin/sleep", "300")
		if result.exit == 0 || !strings.Contains(result.stderr, "invalid jail capability") {
			t.Fatalf("invalid %s capability exit=%d stderr=%q stdout=%q",
				invalid.name, result.exit, result.stderr, result.stdout)
		}
	}
	if got := len(readOperatorAudit(t)); got != auditBefore {
		t.Fatalf("invalid CLI capabilities reached helper audit: %d -> %d", auditBefore, got)
	}
	ownershipAfter, err := helperState(t).LoadOwnership()
	mustOK(t, err, "loading helper ownership after invalid capabilities")
	if len(ownershipAfter.Records) != len(ownershipBefore.Records) {
		t.Fatalf("invalid capabilities changed helper ownership: %+v", ownershipAfter.Records)
	}
	networkAfter := inspectNetworkJSON(t, op.run, networkName)
	if len(networkAfter.Memberships) != len(networkBefore.Memberships) ||
		jailDatasetCount(t, ctx, env) != datasetsBefore {
		t.Fatal("invalid CLI capabilities mutated network or dataset state")
	}
	if file := op.jailsState(t); len(file.Jails) != 0 {
		t.Fatalf("invalid CLI capabilities mutated operator state: %+v", file.Jails)
	}

	// Malformed raw helper capability input is rejected before any mutation.
	malformedName := "cap-rawbad-" + suffix
	malformedParams := helper.JailStartParams{
		ID: "a1b2c3d4e5", Name: malformedName,
		Dataset:     env.datasetRoot + "/jails/a1b2c3d4e5",
		NetworkMode: jail.NetworkModeVNET, DevfsRuleset: "10",
		Capabilities: []jail.Capability{"sysvipc"},
	}
	malformed := rawHelperResponse(ctx, t, op.clientBinary, op.credential, helperSocketPath,
		helperRequestPayload(t, "cap-malformed", "jail.start", malformedParams))
	if malformed.Error == nil || malformed.Error.Code != protocol.CodeInvalidArgument {
		t.Fatalf("malformed helper capability response = %+v, want invalid_argument", malformed)
	}
	if _, err := os.Stat(helperJailConfigPath(malformedName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("malformed capability wrote helper config: %v", err)
	}
	requireAuditRecord(t, readOperatorAudit(t), func(record helper.AuditRecord) bool {
		return record.RequestID == "cap-malformed" && record.Operation == "jail.start" &&
			record.PeerUID == op.uid && record.Outcome == helper.AuditOutcomeFailure &&
			record.ErrorCode == string(protocol.CodeInvalidArgument) &&
			strings.Contains(record.Detail, "capabilities=none")
	}, "malformed capability audit record")
	if ownership, err := helperState(t).LoadOwnership(); err != nil {
		t.Fatalf("loading helper ownership after malformed capability: %v", err)
	} else {
		for _, owned := range ownership.Records {
			if owned.Kind == "jail" && owned.Name == malformedName {
				t.Fatalf("malformed capability claimed jail ownership: %+v", owned)
			}
		}
	}

	// A host-held key stays invisible to jails with private namespaces.
	baseKey := 0x22000000 | int((time.Now().UnixNano()^int64(os.Getpid()<<8))&0x0fffffff)
	hostKey := strconv.Itoa(baseKey)
	jailKey := strconv.Itoa(baseKey + 1)
	hostHeld := false
	t.Cleanup(func() {
		if hostHeld {
			_, _ = h.host.Run(context.Background(), probe, "release", hostKey)
		}
	})
	capabilityHostProbe(t, ctx, h, probe, "hold", hostKey, "host-secret")
	hostHeld = true
	// Default jail: no capabilities, no rendered parameters, IPC calls fail.
	disabledRun := op.run("run", "-d", "--name", disabledName, "--network", networkName,
		"--cap-drop", "sysvmsg", image, "/bin/sleep", "300")
	requireQuickstartExit(t, disabledRun, "run disabled capability jail")
	disabledID := strings.TrimSpace(disabledRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), disabledName)
	disabled := op.loadJail(t, disabledID)
	if len(disabled.Capabilities) != 0 {
		t.Fatalf("default jail capabilities = %v, want empty", disabled.Capabilities)
	}
	op.inspectCapabilities(t, disabledName, nil)
	op.requireTemplateCapabilities(t, disabledName, "")
	requireCapabilityConfig(t, helperJailConfigPath(disabledName), nil,
		[]string{"sysvmsg", "sysvsem", "sysvshm"},
		[]string{"sysvipc", "inherit", "allow.sysvipc"})
	for index, mode := range []string{"shm", "sem", "msg"} {
		key := strconv.Itoa(baseKey + 10 + index)
		result := capabilityProbeExec(t, op, disabledName, mode, key)
		requireProbeDisabled(t, result, mode, key)
	}

	// Aggregate alias expands to sorted canonical capabilities and survives
	// start, stop and restart with the same rendered configuration.
	aliasRun := op.run("run", "-d", "--name", aliasName, "--network", networkName,
		"--cap-add", "sysvipc", image, "/bin/sleep", "300")
	requireQuickstartExit(t, aliasRun, "run alias capability jail")
	aliasID := strings.TrimSpace(aliasRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), aliasName)
	alias := op.loadJail(t, aliasID)
	wantAlias := []string{"sysvmsg", "sysvsem", "sysvshm"}
	if strings.Join(capabilityStrings(alias.Capabilities), ",") != strings.Join(wantAlias, ",") {
		t.Fatalf("alias state capabilities = %v, want %v", alias.Capabilities, wantAlias)
	}
	op.inspectCapabilities(t, aliasName, wantAlias)
	op.requireTemplateCapabilities(t, aliasName, "sysvmsg,sysvsem,sysvshm,\n")
	requireCapabilityConfig(t, helperJailConfigPath(aliasName), wantAlias, nil,
		[]string{"sysvipc", "inherit", "allow.sysvipc"})
	op.requireJailOwnership(t, alias)
	requireAuditRecord(t, readOperatorAudit(t), func(record helper.AuditRecord) bool {
		return record.Operation == "jail.start" && record.PeerUID == op.uid &&
			record.Outcome == helper.AuditOutcomeSuccess &&
			strings.Contains(record.Detail, "capabilities=sysvmsg,sysvsem,sysvshm; outcome=success")
	}, "capability jail.start audit record")
	for index, mode := range []string{"shm", "sem", "msg"} {
		key := strconv.Itoa(baseKey + 20 + index)
		result := capabilityProbeExec(t, op, aliasName, mode, key)
		requireProbeSuccess(t, result, mode, key)
	}

	// Capabilities are immutable after creation.
	for _, flag := range []string{"--cap-add", "--cap-drop"} {
		updated := op.run("update", flag, "sysvshm", aliasName)
		if updated.exit == 0 || !strings.Contains(updated.stderr, flag) {
			t.Fatalf("update %s = exit %d stderr %q", flag, updated.exit, updated.stderr)
		}
	}
	if got := op.loadJail(t, aliasID); strings.Join(capabilityStrings(got.Capabilities), ",") !=
		strings.Join(wantAlias, ",") {
		t.Fatalf("update changed persisted capabilities: %v", got.Capabilities)
	}

	// A foreign unprivileged peer cannot stop the operator's jail.
	foreignCred := &syscall.Credential{
		Uid: op.uid - 1, Gid: op.gid, Groups: []uint32{op.gid},
	}
	deniedStop := rawHelperResponse(ctx, t, op.clientBinary, foreignCred, helperSocketPath,
		helperRequestPayload(t, "cap-foreign-stop", "jail.stop",
			helper.JailRefParams{Ref: aliasName}))
	if deniedStop.Error == nil || deniedStop.Error.Code != protocol.CodeNotOwner {
		t.Fatalf("foreign jail.stop response = %+v, want not_owner", deniedStop)
	}
	requireAuditRecord(t, readOperatorAudit(t), func(record helper.AuditRecord) bool {
		return record.RequestID == "cap-foreign-stop" && record.Operation == "jail.stop" &&
			record.PeerUID == op.uid-1 && record.Outcome == helper.AuditOutcomeDenied &&
			record.ErrorCode == string(protocol.CodeNotOwner)
	}, "foreign ownership audit record")

	// Private namespaces isolate host and peer-jail keys.
	absentHost := capabilityProbeExec(t, op, aliasName, "absent", hostKey)
	requireProbeSuccess(t, absentHost, "alias absent host key", hostKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "create", jailKey, "alias-marker"),
		"alias create", jailKey)
	peerRun := op.run("run", "-d", "--name", peerName, "--network", networkName,
		"--cap-add", "sysvipc", image, "/bin/sleep", "300")
	requireQuickstartExit(t, peerRun, "run peer capability jail")
	waitForJail(ctx, t, jail.New(h.host), peerName)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "absent", hostKey),
		"peer absent host key", hostKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "create", jailKey, "peer-marker"),
		"peer create", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "read", jailKey, "alias-marker"),
		"alias read", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "read", jailKey, "peer-marker"),
		"peer read", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "destroy", jailKey),
		"alias destroy", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "exists", jailKey),
		"peer exists after alias destroy", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "absent", jailKey),
		"alias absent after destroy", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "destroy", jailKey),
		"peer destroy", jailKey)
	requireProbeSuccess(t, capabilityProbeExec(t, op, peerName, "absent", jailKey),
		"peer absent after destroy", jailKey)
	requireQuickstartExit(t, op.run("stop", aliasName), "stop alias jail")
	stoppedAlias := op.loadJail(t, aliasID)
	if stoppedAlias.State != jail.StateStopped ||
		strings.Join(capabilityStrings(stoppedAlias.Capabilities), ",") != strings.Join(wantAlias, ",") {
		t.Fatalf("stopped alias = %+v", stoppedAlias)
	}
	started := op.run("start", aliasName)
	requireQuickstartExit(t, started, "start alias jail")
	requireQuickstartOutput(t, started.stdout, aliasName+" running")
	waitForJail(ctx, t, jail.New(h.host), aliasName)
	requireCapabilityConfig(t, helperJailConfigPath(aliasName), wantAlias, nil,
		[]string{"sysvipc", "inherit", "allow.sysvipc"})
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "shm",
		strconv.Itoa(baseKey+30)), "restarted shm", strconv.Itoa(baseKey+30))
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "sem",
		strconv.Itoa(baseKey+31)), "restarted sem", strconv.Itoa(baseKey+31))
	restarted := op.run("restart", aliasName)
	requireQuickstartExit(t, restarted, "restart alias jail")
	requireQuickstartOutput(t, restarted.stdout, aliasName+" running")
	waitForJail(ctx, t, jail.New(h.host), aliasName)
	op.inspectCapabilities(t, aliasName, wantAlias)
	requireCapabilityConfig(t, helperJailConfigPath(aliasName), wantAlias, nil,
		[]string{"sysvipc", "inherit", "allow.sysvipc"})
	requireProbeSuccess(t, capabilityProbeExec(t, op, aliasName, "shm",
		strconv.Itoa(baseKey+32)), "restarted2 shm", strconv.Itoa(baseKey+32))

	// Granular explicit tokens, whitespace, duplicates and drop precedence;
	// create persists state before start applies it.
	granularCreate := op.run("create", "--name", granularName, "--network", networkName,
		"--cap-add", " sysvshm , sysvsem ", "--cap-add", "sysvshm",
		"--cap-drop", "sysvmsg", image, "/bin/sleep", "300")
	requireQuickstartExit(t, granularCreate, "create granular capability jail")
	fields := strings.Fields(granularCreate.stdout)
	if len(fields) != 2 || fields[1] != granularName {
		t.Fatalf("granular create output = %q", granularCreate.stdout)
	}
	granular := op.loadJail(t, fields[0])
	wantGranular := []string{"sysvsem", "sysvshm"}
	if strings.Join(capabilityStrings(granular.Capabilities), ",") != strings.Join(wantGranular, ",") {
		t.Fatalf("granular created capabilities = %v, want %v", granular.Capabilities, wantGranular)
	}
	if _, err := os.Stat(helperJailConfigPath(granularName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("create unexpectedly wrote helper config: %v", err)
	}
	requireCapabilityConfig(t, granular.ConfigPath, wantGranular, []string{"sysvmsg"},
		[]string{"sysvipc", "inherit", "allow.sysvipc"})
	requireQuickstartExit(t, op.run("start", granularName), "start granular jail")
	waitForJail(ctx, t, jail.New(h.host), granularName)
	op.inspectCapabilities(t, granularName, wantGranular)
	requireCapabilityConfig(t, helperJailConfigPath(granularName), wantGranular,
		[]string{"sysvmsg"}, []string{"sysvipc", "inherit", "allow.sysvipc"})
	requireProbeSuccess(t, capabilityProbeExec(t, op, granularName, "shm",
		strconv.Itoa(baseKey+40)), "granular shm", strconv.Itoa(baseKey+40))
	requireProbeSuccess(t, capabilityProbeExec(t, op, granularName, "sem",
		strconv.Itoa(baseKey+41)), "granular sem", strconv.Itoa(baseKey+41))
	requireProbeDisabled(t, capabilityProbeExec(t, op, granularName, "msg",
		strconv.Itoa(baseKey+42)), "msg", strconv.Itoa(baseKey+42))
	peer := op.loadJail(t, peerName)
	op.removeJail(t, peer, true)
	op.removeJail(t, granular, true)
	disabled = op.loadJail(t, disabledID)
	op.removeJail(t, disabled, true)
	alias = op.loadJail(t, aliasID)
	op.removeJail(t, alias, true)
	if result := op.run("inspect", aliasName); result.exit == 0 || !strings.Contains(result.stderr, "not found") {
		t.Fatalf("inspect removed alias = exit %d stderr %q", result.exit, result.stderr)
	}
	requireQuickstartExit(t, op.run("network", "rm", networkName), "remove capability network")
	requireNetworkRemoved(t, ctx, h, network)
	requireNoNetworkJournalOrTempResidue(t)
	if file := op.jailsState(t); len(file.Jails) != 0 {
		t.Fatalf("operator jails remain after cleanup: %+v", file.Jails)
	}
	env.assertNoJail(t, ctx, "")
	env.assertNoClone(t, ctx)
	entries, err := os.ReadDir(filepath.Join(op.dataDir, "jails"))
	if err == nil {
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".conf") {
				t.Fatalf("operator jail config %s remains", entry.Name())
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading operator jail configs: %v", err)
	}

	// A helper policy denial rejects the operator run before jail mutation,
	// records capability audit detail and leaves zero residue.
	t.Run("policy denied capability", func(t *testing.T) {
		t.Cleanup(func() {
			if err := h.stopHelper(); err != nil {
				t.Errorf("stopping restricted helper: %v", err)
			}
			if err := h.startHelper(); err != nil {
				t.Errorf("restoring default helper: %v", err)
			}
		})
		restartHarnessHelperCapabilities(t, h, "sysvshm, sysvsem")
		deniedNetName := "capdeny" + suffix
		denied := op.run("network", "create", "--subnet", networkCIDR, deniedNetName)
		requireQuickstartExit(t, denied, "create policy-denial network")
		deniedName := "cap-denied-" + suffix
		result := op.run("run", "-d", "--name", deniedName, "--network", deniedNetName,
			"--cap-add", "sysvmsg", image, "/bin/sleep", "300")
		if result.exit == 0 || !strings.Contains(result.stderr, "sysvmsg") ||
			!strings.Contains(result.stderr, "not allowed by policy") {
			t.Fatalf("policy denied run exit=%d stderr=%q stdout=%q",
				result.exit, result.stderr, result.stdout)
		}
		requireAuditRecord(t, readOperatorAudit(t), func(record helper.AuditRecord) bool {
			return record.Operation == "jail.start" && record.PeerUID == op.uid &&
				record.Outcome == helper.AuditOutcomeDenied &&
				record.ErrorCode == string(protocol.CodeUnauthorized) &&
				strings.Contains(record.Detail, "capabilities=sysvmsg")
		}, "policy denied capability audit record")
		if file := op.jailsState(t); len(file.Jails) != 0 {
			t.Fatalf("policy denied run left operator state: %+v", file.Jails)
		}
		if count := jailDatasetCount(t, ctx, env); count != 0 {
			t.Fatalf("policy denied run left %d jail datasets", count)
		}
		if _, err := os.Stat(helperJailConfigPath(deniedName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("policy denied run left helper config: %v", err)
		}
		if ownership, err := helperState(t).LoadOwnership(); err != nil {
			t.Fatalf("loading helper ownership after policy denial: %v", err)
		} else {
			for _, owned := range ownership.Records {
				if owned.Kind == "jail" && owned.Name == deniedName {
					t.Fatalf("policy denied run left jail ownership: %+v", owned)
				}
			}
		}
		deniedNetwork := inspectNetworkJSON(t, op.run, deniedNetName)
		if len(deniedNetwork.Memberships) != 0 {
			t.Fatalf("policy denied run left network memberships: %+v", deniedNetwork.Memberships)
		}
		if count := networkLeaseCount(t, deniedNetwork.ID, ""); count != 0 {
			t.Fatalf("policy denied run left %d leases", count)
		}
		requireQuickstartExit(t, op.run("network", "rm", deniedNetName),
			"remove policy-denial network")
		requireNetworkRemoved(t, ctx, h, deniedNetwork)
	})
}
func restartHarnessHelperCapabilities(t *testing.T, h *harness, allowed string) {
	t.Helper()
	if err := h.stopHelper(); err != nil {
		t.Fatalf("stopping harness helper: %v", err)
	}
	policy, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "helper-policy.yaml"))
	mustOK(t, err, "reading helper policy fixture for capability restriction")
	text := strings.ReplaceAll(string(policy), "zroot/harry", h.pool)
	const original = "allowed_capabilities: [sysvshm, sysvsem, sysvmsg]"
	if !strings.Contains(text, original) {
		t.Fatal("helper policy fixture has no default allowed_capabilities entry")
	}
	text = strings.Replace(text, original, "allowed_capabilities: ["+allowed+"]", 1)
	if err := h.startHelperPolicy([]byte(text)); err != nil {
		t.Fatalf("starting restricted capability helper: %v", err)
	}
}
func capabilityStrings(capabilities []jail.Capability) []string {
	out := make([]string, len(capabilities))
	for index, capability := range capabilities {
		out[index] = string(capability)
	}
	return out
}
