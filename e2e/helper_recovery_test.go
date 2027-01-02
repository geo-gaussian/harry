//go:build freebsd

// cspell:ignore hvfeedfacea

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func installRepairPolicy(t *testing.T, h *harness, stateDir, socket string) string {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "helper-policy.yaml"))
	mustOK(t, err, "reading helper policy fixture")
	policy := string(fixture)
	replacements := map[string]string{
		"path: /var/run/harry/potter.sock": "path: " + socket,
		"dir: /var/run/harry/e2e-state":    "dir: " + stateDir,
		"datasets: [zroot/harry]":          "datasets: [" + h.pool + "]",
	}
	for old, next := range replacements {
		policy = strings.Replace(policy, old, next, 1)
	}
	policyPath := helper.DefaultPolicyPath
	parent := filepath.Dir(policyPath)
	_, parentErr := os.Stat(parent)
	parentExisted := parentErr == nil
	mustOK(t, os.MkdirAll(parent, 0o700), "creating policy parent directory")
	mustOK(t, os.WriteFile(policyPath, []byte(policy), 0o600), "writing repair policy")
	mustOK(t, os.Chmod(policyPath, 0o600), "setting repair policy mode")
	t.Cleanup(func() {
		_ = os.Remove(policyPath)
		if !parentExisted {
			_ = os.RemoveAll(parent)
		} else {
			_ = os.Remove(parent)
		}
	})
	return policyPath
}

func startHelperFromPolicy(
	t *testing.T, ctx context.Context, cli, policyPath, socket string, groupID uint32,
) *securityHelper {
	t.Helper()
	command := exec.CommandContext(ctx, cli, "helper", "serve", "--config", policyPath)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	mustOK(t, command.Start(), "starting helper from repair policy")
	instance := &securityHelper{
		cmd: command, exited: make(chan struct{}), socket: socket,
	}
	go func() {
		instance.waitErr = command.Wait()
		close(instance.exited)
	}()
	t.Cleanup(func() {
		if err := instance.stop(); err != nil {
			t.Errorf("stopping helper from repair policy: %v", err)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-instance.exited:
			t.Fatalf("helper exited before serving: %v", instance.waitErr)
		default:
		}
		info, err := os.Lstat(socket)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			stat, ok := info.Sys().(*syscall.Stat_t)
			if ok && stat.Uid == 0 && stat.Gid == groupID {
				return instance
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for repair helper socket %s", socket)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func helperRepairResult(t *testing.T, ctx context.Context, cli string, args ...string) quickstartResult {
	t.Helper()
	return runHelperTestCLI(ctx, t, cli, nil, nil, append([]string{"helper", "repair"}, args...)...)
}

func TestHelperRootRepairCrashRecoveryAndResidue(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), helperTestTimeout)
	defer cancel()
	cli := quickstartCLIPath(t)
	tempRoot, err := os.MkdirTemp("/tmp", "harry-e2e-repair-")
	mustOK(t, err, "creating repair state directory")
	t.Cleanup(func() { _ = os.RemoveAll(tempRoot) })
	mustOK(t, os.Chmod(tempRoot, 0o755), "setting repair directory mode")
	stateDir := filepath.Join(tempRoot, "state")
	mustOK(t, os.MkdirAll(stateDir, 0o700), "creating helper state directory")
	socket := filepath.Join(tempRoot, "potter.sock")
	policyPath := installRepairPolicy(t, h, stateDir, socket)
	_, wheelGID, _ := hostOwnerMode(t, helperSocketPath)
	now := time.Now().UTC()

	orphanBridge := "harrydeadbeef"
	orphanVolume := h.pool + "/volumes/repairorphan"
	uncommitted := h.pool + "/repair-uncommitted"
	t.Cleanup(func() {
		_, _ = h.host.Run(context.Background(), "/sbin/ifconfig", orphanBridge, "destroy")
		datasets := zfs.New(h.host)
		_ = datasets.Destroy(context.Background(), uncommitted, true)
		_ = datasets.Destroy(context.Background(), orphanVolume, true)
		_ = datasets.Destroy(context.Background(), h.pool+"/volumes", true)
	})
	if _, err := network.NewVNet(runner.New()).EnsureBridge(ctx, orphanBridge, "10.58.0.1/24", false); err != nil {
		t.Fatalf("creating orphan bridge: %v", err)
	}
	datasets := zfs.New(h.host)
	if _, err := datasets.EnsureDataset(ctx, orphanVolume); err != nil {
		t.Fatalf("creating orphan volume dataset: %v", err)
	}
	if _, err := datasets.EnsureDataset(ctx, uncommitted); err != nil {
		t.Fatalf("creating uncommitted dataset: %v", err)
	}
	if err := datasets.Snapshot(ctx, uncommitted, "layer"); err != nil {
		t.Fatalf("creating uncommitted snapshot: %v", err)
	}

	state, err := helper.OpenHelperState(
		stateDir, filepath.Join(stateDir, helper.DefaultAuditLogName), helper.DefaultMaxAuditBytes,
	)
	mustOK(t, err, "opening helper state")
	mustOK(t, state.SaveOwnership(helper.OwnershipFile{Records: []helper.OwnershipRecord{
		{
			ID: "ffffffffff", Kind: "network", Name: "ghost", OwnerUID: 1000,
			State: "active", CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "aaaaaaaaaa", Kind: "jail", Name: "token:secret", OwnerUID: 1000,
			State: "active", CreatedAt: now, UpdatedAt: now,
		},
	}}), "saving ownership fixture")
	mustOK(t, state.SaveLeases(helper.LeasesFile{Addresses: []helper.AddressLease{{
		NetworkID: "9999999999", Address: "10.90.0.2", PrefixLen: 24, OwnerUID: 1000,
		ResourceKind: "jail", ResourceID: "dddddddddd", AllocatedAt: now,
	}}}), "saving orphan lease fixture")
	mustOK(t, state.SaveJournal(helper.OperationJournal{
		ID: "1111111111", Operation: "network.remove", OwnerUID: 1000,
		ResourceID: "abcdef0123", Phase: helper.JournalCommitted,
		StartedAt: now, UpdatedAt: now,
	}), "saving terminal journal")
	mustOK(t, state.SaveJournal(helper.OperationJournal{
		ID: "2222222222", Operation: "build.prepare", OwnerUID: 1000,
		ResourceID: "dddddddddd", Phase: helper.JournalPending,
		StartedAt: now, UpdatedAt: now,
		Sentinels: helper.JournalSentinels{
			Datasets:   []string{uncommitted},
			Snapshots:  []string{uncommitted + "@layer"},
			Interfaces: []string{"hvfeedfacea"},
			Paths:      []string{"/var/run/harry/jails/recovery-crashed"},
		},
	}), "saving pending journal")
	auditPath := filepath.Join(stateDir, helper.DefaultAuditLogName)

	blocked := runHelperTestCLI(ctx, t, cli, nil, nil,
		"helper", "serve", "--config", policyPath)
	if blocked.exit == 0 || !strings.Contains(blocked.stderr, "unresolved journals") {
		t.Fatalf("helper serve with pending journal exit=%d stderr=%q",
			blocked.exit, blocked.stderr)
	}
	if _, err := state.LoadJournal("1111111111"); err == nil {
		t.Fatal("blocked helper startup did not clean the terminal journal")
	}
	mustOK(t, state.SaveJournal(helper.OperationJournal{
		ID: "1111111111", Operation: "network.remove", OwnerUID: 1000,
		ResourceID: "abcdef0123", Phase: helper.JournalCommitted,
		StartedAt: now, UpdatedAt: now,
	}), "seeding terminal journal for repair")

	dry := helperRepairResult(t, ctx, cli, "--dry-run", "--transfer", "jail:aaaaaaaaaa=2000")
	requireQuickstartExit(t, dry, "helper repair --dry-run")
	for _, want := range []string{
		"check: managed dataset: " + h.pool,
		"warning: journal 2222222222 has unresolved interface residue: hvfeedfacea",
		"warning: journal 2222222222 has unresolved path residue: /var/run/harry/jails/recovery-crashed",
		"would change: remove orphan bridge " + orphanBridge,
		"would change: remove orphan volume dataset " + orphanVolume,
		"would change: remove orphan network ownership ffffffffff (ghost)",
		"would change: remove orphan address lease 9999999999/10.90.0.2",
		"would change: remove terminal journal 1111111111",
		"would change: remove uncommitted journal 2222222222 (build.prepare)",
		"would change: remove uncommitted dataset " + uncommitted,
		"would change: remove uncommitted snapshot " + uncommitted + "@layer",
		"would change: transfer jail ownership aaaaaaaaaa (token:secret) from 1000 to 2000",
	} {
		requireQuickstartOutput(t, dry.stdout, want)
	}
	if _, err := os.Stat(auditPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote audit log: %v", err)
	}
	ownership, err := state.LoadOwnership()
	mustOK(t, err, "loading ownership after dry-run")
	for _, record := range ownership.Records {
		if record.ID == "aaaaaaaaaa" && record.OwnerUID != 1000 {
			t.Fatalf("dry-run changed ownership: %+v", record)
		}
	}
	if _, err := state.LoadJournal("2222222222"); err != nil {
		t.Fatalf("dry-run removed pending journal: %v", err)
	}
	exists, err := datasets.Exists(ctx, orphanVolume)
	if err != nil || !exists {
		t.Fatalf("dry-run removed orphan dataset (exists=%v err=%v)", exists, err)
	}
	if result, err := h.host.Run(ctx, "/sbin/ifconfig", orphanBridge); err != nil ||
		result.ExitCode != 0 {
		t.Fatalf("dry-run removed orphan bridge: err=%v exit=%d", err, result.ExitCode)
	}

	applied := helperRepairResult(t, ctx, cli, "-y", "--transfer", "jail:aaaaaaaaaa=2000")
	requireQuickstartExit(t, applied, "helper repair -y")
	for _, want := range []string{
		"change: remove orphan bridge " + orphanBridge,
		"change: remove orphan volume dataset " + orphanVolume,
		"change: remove orphan network ownership ffffffffff (ghost)",
		"change: remove orphan address lease 9999999999/10.90.0.2",
		"change: remove terminal journal 1111111111",
		"change: remove uncommitted journal 2222222222 (build.prepare)",
		"change: remove uncommitted dataset " + uncommitted,
		"change: remove uncommitted snapshot " + uncommitted + "@layer",
		"change: transfer jail ownership aaaaaaaaaa (token:secret) from 1000 to 2000",
	} {
		requireQuickstartOutput(t, applied.stdout, want)
	}
	if result, err := h.host.Run(ctx, "/sbin/ifconfig", orphanBridge); err == nil &&
		result.ExitCode == 0 {
		t.Fatalf("orphan bridge remains after repair:\n%s", result.Stdout)
	}
	for _, dataset := range []string{orphanVolume, uncommitted} {
		exists, err := datasets.Exists(ctx, dataset)
		if err != nil || exists {
			t.Fatalf("dataset %s remains after repair (exists=%v err=%v)", dataset, exists, err)
		}
	}
	ownership, err = state.LoadOwnership()
	mustOK(t, err, "loading ownership after repair")
	if len(ownership.Records) != 1 || ownership.Records[0].ID != "aaaaaaaaaa" ||
		ownership.Records[0].OwnerUID != 2000 {
		t.Fatalf("ownership after repair = %+v", ownership.Records)
	}
	leases, err := state.LoadLeases()
	mustOK(t, err, "loading leases after repair")
	if len(leases.Addresses) != 0 {
		t.Fatalf("leases remain after repair: %+v", leases.Addresses)
	}
	for _, id := range []string{"1111111111", "2222222222"} {
		if _, err := state.LoadJournal(id); err == nil {
			t.Fatalf("journal %s remains after repair", id)
		}
	}
	auditData, err := os.ReadFile(auditPath)
	mustOK(t, err, "reading repair audit log")
	auditText := string(auditData)
	for _, want := range []string{
		`"operation":"helper.repair"`, `"outcome":"success"`,
		`"resource_id":"aaaaaaaaaa"`, "transfer jail ownership from 1000 to 2000",
	} {
		if !strings.Contains(auditText, want) {
			t.Errorf("repair audit missing %q:\n%s", want, auditText)
		}
	}
	if strings.Contains(auditText, "token:secret") || strings.Contains(auditText, "secret") {
		t.Fatalf("repair audit leaked secret-like resource name:\n%s", auditText)
	}
	redaction := helper.AuditRecord{
		RequestID: "redaction-check", PeerUID: 1000, PeerGID: 1000,
		Operation: "helper.repair", Outcome: helper.AuditOutcomeSuccess,
		Detail: "https://user:pass@example.test/x?token=abc " +
			"password=hunter2 env=SECRET=value",
	}
	mustOK(t, state.AppendAudit(redaction), "appending redaction audit record")
	auditData, err = os.ReadFile(auditPath)
	mustOK(t, err, "reading redacted audit log")
	redactedText := string(auditData)
	for _, secret := range []string{"user:pass", "token=abc", "hunter2", "SECRET=value"} {
		if strings.Contains(redactedText, secret) {
			t.Fatalf("audit log leaked %q:\n%s", secret, redactedText)
		}
	}
	for _, want := range []string{"https://***@example.test", "token=***", "password=***", "env=***"} {
		if !strings.Contains(redactedText, want) {
			t.Errorf("audit log missing redaction %q:\n%s", want, redactedText)
		}
	}

	recovered := startHelperFromPolicy(t, ctx, cli, policyPath, socket, wheelGID)
	info, err := helperExchange(t, socket,
		helperRequestPayload(t, "after-repair", "helper.info", map[string]any{}))
	if err != nil || !info.OK {
		t.Fatalf("recovered helper.info = %+v, %v", info, err)
	}
	mustOK(t, recovered.stop(), "stopping recovered helper")
	if pathExists(socket) {
		t.Fatalf("recovered helper socket %s remains after stop", socket)
	}

	again := helperRepairResult(t, ctx, cli, "--dry-run")
	requireQuickstartExit(t, again, "idempotent helper repair --dry-run")
	if strings.Contains(again.stdout, "would change:") {
		t.Fatalf("repeated repair still planned changes:\n%s", again.stdout)
	}
	nonRootCLI := copySecurityBinary(t, cli, "repair-nonroot")
	nonRoot := runHelperTestCLI(ctx, t, nonRootCLI,
		&syscall.Credential{Uid: 65534, Gid: wheelGID, Groups: []uint32{wheelGID}},
		[]string{"HOME=/nonexistent", "USER=nobody", "LOGNAME=nobody", "PATH=/nonexistent"},
		"helper", "repair", "--dry-run")
	if nonRoot.exit == 0 || !strings.Contains(nonRoot.stderr, "requires root") {
		t.Fatalf("non-root helper repair exit=%d stderr=%q", nonRoot.exit, nonRoot.stderr)
	}
	requireNoHelperTempFiles(t, stateDir)
}

func requireNoHelperTempFiles(t *testing.T, stateDir string) {
	t.Helper()
	entries, err := os.ReadDir(stateDir)
	mustOK(t, err, "reading helper state directory")
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("helper state temporary file %s remains", entry.Name())
		}
	}
	journals, err := os.ReadDir(filepath.Join(stateDir, helper.JournalsDirName))
	mustOK(t, err, "reading helper journals directory")
	if len(journals) != 0 {
		t.Fatalf("helper journal residue remains: %v", journals)
	}
}

func auditRecordExists(t *testing.T, data []byte, operation, resourceID string) bool {
	t.Helper()
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var record helper.AuditRecord
		mustOK(t, json.Unmarshal(line, &record), "decoding audit record")
		if record.Operation == operation && record.ResourceID == resourceID &&
			record.Outcome == helper.AuditOutcomeSuccess {
			return true
		}
	}
	return false
}
