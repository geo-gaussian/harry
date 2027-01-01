// cspell:ignore hpe2e
//go:build freebsd

package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func helperFrame(body []byte) []byte {
	frame := make([]byte, protocol.FrameHeaderSize+len(body))
	binary.BigEndian.PutUint32(frame[:protocol.FrameHeaderSize], uint32(len(body)))
	copy(frame[protocol.FrameHeaderSize:], body)
	return frame
}

func dialHelperSocket(t *testing.T) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("unix", helperSocketPath, 2*time.Second)
	mustOK(t, err, "connecting to helper socket")
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	return conn
}

func rawHelperCall(socket string, body []byte) (protocol.Response, error) {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return protocol.Response{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write(helperFrame(body)); err != nil {
		return protocol.Response{}, err
	}
	raw, err := protocol.ReadFrame(conn)
	if err != nil {
		return protocol.Response{}, err
	}
	message, err := protocol.DecodeMessage(raw)
	if err != nil {
		return protocol.Response{}, err
	}
	response, ok := message.(protocol.Response)
	if !ok {
		return protocol.Response{}, fmt.Errorf("helper returned %T, want response", message)
	}
	return response, nil
}

func requireHelperProbeError(t *testing.T, body string, code protocol.ErrorCode) {
	t.Helper()
	response, err := rawHelperCall(helperSocketPath, []byte(body))
	if err != nil {
		t.Fatalf("helper probe %q failed to read response: %v", body, err)
	}
	if response.OK || response.Error == nil || response.Error.Code != code {
		t.Fatalf("helper probe %q response = %+v, want error %s", body, response, code)
	}
}

func requireHelperProbeClosed(t *testing.T, body []byte) {
	t.Helper()
	conn := dialHelperSocket(t)
	defer conn.Close()
	_, err := conn.Write(helperFrame(body))
	mustOK(t, err, "writing closed probe")
	if _, err := protocol.ReadFrame(conn); err == nil {
		t.Fatal("malformed helper frame received a response")
	}
}

func TestHelperSetupRootlessAndFailureModes(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), helperTestTimeout)
	defer cancel()
	for _, path := range []string{
		filepath.Dir(helper.DefaultPolicyPath),
		helper.DefaultPolicyPath,
		helper.DefaultRCPath,
		helper.DefaultRCConfPath,
		helper.DefaultStateDir,
	} {
		if pathExists(path) {
			t.Skipf("potter installation path %s already exists; refusing to replace it", path)
		}
	}

	workDir, err := os.MkdirTemp("/tmp", "harry-e2e-helper-user-")
	mustOK(t, err, "creating operator workspace")
	accountName := fmt.Sprintf("hpe2e%d", os.Getpid())
	env := &helperSetupEnvironment{
		h:           h,
		cli:         copyHelperCLI(t, quickstartCLIPath(t)),
		workDir:     workDir,
		username:    accountName,
		configPath:  filepath.Join(workDir, "config.yaml"),
		dataDir:     filepath.Join(workDir, "state"),
		homeDir:     filepath.Join(workDir, "home"),
		datasetRoot: h.dataset + "/helper-rootless",
	}
	if _, err := user.LookupGroup("harry"); err == nil {
		env.harryGroupExisted = true
	}
	env.rcDirExisted = pathExists(filepath.Dir(helper.DefaultRCPath))
	env.rcConfDirExisted = pathExists(filepath.Dir(helper.DefaultRCConfPath))
	t.Cleanup(func() { env.cleanup(t) })

	if err := h.stopHelper(); err != nil {
		t.Fatalf("stopping harness helper before setup: %v", err)
	}
	env.runtimeDirExisted = pathExists(helperRuntimeDir)
	if pathExists(helperPolicyPath) {
		t.Fatalf("harness helper policy %s remains after stop", helperPolicyPath)
	}
	mustOK(t, os.MkdirAll(filepath.Dir(helper.DefaultPolicyPath), 0o700), "creating policy directory")
	policydata := strings.ReplaceAll(string(helper.DefaultPolicyTemplate()), "zroot/harry", h.pool)
	mustOK(t, os.WriteFile(helper.DefaultPolicyPath, []byte(policydata), 0o600), "writing setup policy")
	mustOK(t, os.Chmod(helper.DefaultPolicyPath, 0o600), "setting setup policy mode")

	dry := runHelperTestCLI(ctx, t, env.cli, nil, nil, "helper", "setup", "--dry-run")
	requireQuickstartExit(t, dry, "helper setup --dry-run")
	requireQuickstartOutput(t, dry.stdout,
		"would change: create rc.d script "+helper.DefaultRCPath,
		"would change: create rc.conf enable flag "+helper.DefaultRCConfPath,
		"would change: create directory "+helper.DefaultStateDir,
		"would change: start potter service",
	)
	if !env.harryGroupExisted && !strings.Contains(dry.stdout, "would change: create group harry") {
		t.Fatalf("helper setup dry-run did not plan group creation:\n%s", dry.stdout)
	}
	for _, path := range []string{
		helper.DefaultRCPath, helper.DefaultRCConfPath, helper.DefaultStateDir, helperSocketPath,
	} {
		if pathExists(path) {
			t.Fatalf("helper setup --dry-run created %s", path)
		}
	}
	if _, err := user.LookupGroup("harry"); err == nil && !env.harryGroupExisted {
		t.Fatal("helper setup --dry-run created the harry group")
	}

	setupCtx, setupCancel := context.WithTimeout(ctx, 2*time.Minute)
	applied := runHelperTestCLI(setupCtx, t, env.cli, nil, nil, "helper", "setup", "-y")
	setupCancel()
	requireQuickstartExit(t, applied, "helper setup -y")
	requireQuickstartOutput(t, applied.stdout,
		"change: create rc.d script "+helper.DefaultRCPath,
		"change: create rc.conf enable flag "+helper.DefaultRCConfPath,
		"change: start potter service",
	)
	harryGID := helperHarnessGID(t)
	waitForHelperSocket(t, helperSocketPath, harryGID)
	if status, err := h.host.Run(ctx, helper.DefaultServiceCommand, "potter", "status"); err != nil ||
		status.ExitCode != 0 {
		t.Fatalf("service potter status: err=%v exit=%d stderr=%s",
			err, status.ExitCode, status.Stderr)
	}
	for path, mode := range map[string]os.FileMode{
		helper.DefaultRCPath:                   0o755,
		helper.DefaultRCConfPath:               0o644,
		filepath.Dir(helper.DefaultPolicyPath): 0o700,
		helper.DefaultPolicyPath:               0o600,
		helper.DefaultStateDir:                 0o700,
		helperRuntimeDir:                       0o755,
		helper.DefaultRuntimeJailDir:           0o700,
	} {
		requireOwnerMode(t, path, 0, mode)
	}
	rcData, err := os.ReadFile(helper.DefaultRCPath)
	mustOK(t, err, "reading potter rc script")
	requireQuickstartOutput(t, string(rcData), env.cli+" helper serve --config "+helper.DefaultPolicyPath)
	confData, err := os.ReadFile(helper.DefaultRCConfPath)
	mustOK(t, err, "reading potter rc.conf")
	if string(confData) != "potter_enable=\"YES\"\n" {
		t.Fatalf("potter rc.conf = %q", confData)
	}
	if uid, gid, mode := hostOwnerMode(t, helperSocketPath); uid != 0 || gid != harryGID || mode != 0o660 {
		t.Fatalf("helper socket owner = %d:%d mode=%04o, want 0:%d 0660", uid, gid, mode, harryGID)
	}

	repeat := runHelperTestCLI(ctx, t, env.cli, nil, nil, "helper", "setup", "-y")
	requireQuickstartExit(t, repeat, "helper setup idempotent rerun")
	if strings.Contains(repeat.stdout, "change:") {
		t.Fatalf("idempotent helper setup reported changes:\n%s", repeat.stdout)
	}
	requireQuickstartOutput(t, repeat.stdout,
		"check: policy: "+helper.DefaultPolicyPath,
		"check: managed dataset: "+h.pool,
		"check: service: potter is running",
	)

	env.createOperator(ctx, t)
	created := env.runOperator(ctx, t, "volume", "create", "rootless-data")
	requireQuickstartExit(t, created, "operator volume create")
	if created.stdout != "rootless-data\n" {
		t.Fatalf("operator volume create output = %q", created.stdout)
	}
	volumes := loadUserVolumes(t, env.dataDir)
	if len(volumes.Volumes) != 1 || volumes.Volumes[0].Name != "rootless-data" ||
		volumes.Volumes[0].Dataset != env.datasetRoot+"/volumes/rootless-data" {
		t.Fatalf("operator volumes state = %+v", volumes.Volumes)
	}
	volumeID := volumes.Volumes[0].ID
	if exists, err := zfs.New(h.host).Exists(ctx, volumes.Volumes[0].Dataset); err != nil || !exists {
		t.Fatalf("operator volume dataset %s exists=%v err=%v", volumes.Volumes[0].Dataset, exists, err)
	}
	ownership := loadHelperOwnership(t)
	var volumeOwner helper.OwnershipRecord
	for _, record := range ownership.Records {
		if record.Kind == "volume" && record.Name == "rootless-data" {
			volumeOwner = record
		}
	}
	if volumeOwner.ID != volumeID || volumeOwner.OwnerUID != env.uid {
		t.Fatalf("helper ownership = %+v, want volume %s owned by %d", ownership.Records, volumeID, env.uid)
	}
	requireHelperAudit(t, loadHelperAudit(t), "volume.create", env.uid)
	requireOperatorPrivateFiles(t, env.workDir, env.uid)
	for _, name := range []string{state.VolumesName, state.EventsName, state.LockName} {
		requireOwnerMode(t, filepath.Join(env.dataDir, name), env.uid, 0o600)
	}

	listed := env.runOperator(ctx, t, "volume", "ls", "--format", "json")
	requireQuickstartExit(t, listed, "operator volume ls")
	listRecords := decodeFormatJSON[[]map[string]any](t, listed.stdout)
	if len(listRecords) != 1 || listRecords[0]["name"] != "rootless-data" ||
		listRecords[0]["dataset"] != volumes.Volumes[0].Dataset || listRecords[0]["in_use"] != false {
		t.Fatalf("operator volume ls = %s", listed.stdout)
	}
	inspected := env.runOperator(ctx, t, "volume", "inspect", "--format", "json", "rootless-data")
	requireQuickstartExit(t, inspected, "operator volume inspect")
	inspectRecords := decodeFormatJSON[[]map[string]any](t, inspected.stdout)
	if len(inspectRecords) != 1 || inspectRecords[0]["id"] != volumeID ||
		inspectRecords[0]["driver"] != "local" {
		t.Fatalf("operator volume inspect = %s", inspected.stdout)
	}
	info := env.runOperator(ctx, t, "system", "info", "--format", "json")
	requireQuickstartExit(t, info, "operator system info")
	requireQuickstartOutput(t, info.stdout, `"version"`, `"available"`)
	df := env.runOperator(ctx, t, "system", "df", "--format", "json")
	requireQuickstartExit(t, df, "operator system df")
	requireQuickstartOutput(t, df.stdout, `"rootless-data"`, `"available"`)
	rootOnly := env.runOperator(ctx, t, "helper", "setup", "--dry-run")
	if rootOnly.exit == 0 || !strings.Contains(rootOnly.stderr, "requires root") {
		t.Fatalf("non-root helper setup exit=%d stderr=%q", rootOnly.exit, rootOnly.stderr)
	}

	if err := stopPotterService(ctx, h); err != nil {
		t.Fatalf("stopping potter for fail-closed checks: %v", err)
	}
	if pathExists(helperSocketPath) {
		t.Fatalf("helper socket %s remained after clean stop", helperSocketPath)
	}
	volumesBytes, err := os.ReadFile(filepath.Join(env.dataDir, state.VolumesName))
	mustOK(t, err, "reading volumes state before failure")
	eventsBytes, err := os.ReadFile(filepath.Join(env.dataDir, state.EventsName))
	mustOK(t, err, "reading events before failure")
	rootWork := t.TempDir()
	rootData := filepath.Join(rootWork, "state")
	mustOK(t, os.MkdirAll(filepath.Join(rootData, "logs"), 0o700), "creating root state directory")
	rootConfig := filepath.Join(rootWork, "config.yaml")
	rootText := e2eConfigContents(h.pool, env.datasetRoot, rootData, "lo1", "10.0.0.0/24", defaultE2EMirror)
	mustOK(t, os.WriteFile(rootConfig, []byte(rootText), 0o600), "writing root config")
	operatorFailure := env.runOperator(ctx, t, "volume", "create", "blocked-data")
	rootFailure := runHelperTestCLI(ctx, t, env.cli, nil, nil,
		"--config", rootConfig, "volume", "create", "root-blocked")
	for name, result := range map[string]quickstartResult{
		"operator": operatorFailure, "root": rootFailure,
	} {
		t.Run("stopped helper "+name, func(t *testing.T) {
			if result.exit == 0 || !strings.Contains(result.stderr, "helper is unavailable") ||
				!strings.Contains(result.stderr, "potter service") {
				t.Fatalf("stopped-helper %s exit=%d stderr=%q stdout=%q",
					name, result.exit, result.stderr, result.stdout)
			}
		})
	}
	for _, name := range []string{"blocked-data", "root-blocked"} {
		exists, err := zfs.New(h.host).Exists(ctx, env.datasetRoot+"/volumes/"+name)
		if err != nil || exists {
			t.Fatalf("failed volume %s created dataset (exists=%v err=%v)", name, exists, err)
		}
	}
	afterVolumes, err := os.ReadFile(filepath.Join(env.dataDir, state.VolumesName))
	mustOK(t, err, "reading volumes state after failure")
	if !bytes.Equal(afterVolumes, volumesBytes) {
		t.Fatalf("failed volume changed local volume state: before=%s after=%s", volumesBytes, afterVolumes)
	}
	afterEvents, err := os.ReadFile(filepath.Join(env.dataDir, state.EventsName))
	mustOK(t, err, "reading events after failure")
	if !bytes.Equal(afterEvents, eventsBytes) {
		t.Fatal("failed volume changed local events")
	}
	ownership = loadHelperOwnership(t)
	if len(ownership.Records) != 1 || ownership.Records[0].ID != volumeID {
		t.Fatalf("failed volume changed helper ownership: %+v", ownership.Records)
	}

	staleInode := createStaleHelperSocket(t)
	if conn, err := net.DialTimeout("unix", helperSocketPath, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("stale helper socket unexpectedly accepted a connection")
	}
	restarted := runHelperTestCLI(ctx, t, env.cli, nil, nil, "helper", "setup", "-y")
	requireQuickstartExit(t, restarted, "helper setup restart after stale socket")
	requireQuickstartOutput(t, restarted.stdout, "change: start potter service")
	waitForHelperSocket(t, helperSocketPath, harryGID)
	restartedInfo, err := os.Lstat(helperSocketPath)
	mustOK(t, err, "stat restarted helper socket")
	if stat, ok := restartedInfo.Sys().(*syscall.Stat_t); !ok || stat.Ino == staleInode {
		t.Fatalf("helper did not replace the stale socket inode %d", staleInode)
	}
	if status, err := h.host.Run(ctx, helper.DefaultServiceCommand, "potter", "status"); err != nil ||
		status.ExitCode != 0 {
		t.Fatalf("service potter status after restart: err=%v exit=%d stderr=%s",
			err, status.ExitCode, status.Stderr)
	}
	resumedInfo := env.runOperator(ctx, t, "system", "info", "--format", "json")
	requireQuickstartExit(t, resumedInfo, "operator system info after restart")
	requireQuickstartOutput(t, resumedInfo.stdout, `"version"`, `"available"`)

	removed := env.runOperator(ctx, t, "volume", "rm", "rootless-data")
	requireQuickstartExit(t, removed, "operator volume rm")
	if removed.stdout != "rootless-data\n" {
		t.Fatalf("operator volume rm output = %q", removed.stdout)
	}
	volumes = loadUserVolumes(t, env.dataDir)
	if len(volumes.Volumes) != 0 {
		t.Fatalf("operator volumes remain after rm: %+v", volumes.Volumes)
	}
	if exists, err := zfs.New(h.host).Exists(ctx, env.datasetRoot+"/volumes/rootless-data"); err != nil || exists {
		t.Fatalf("volume dataset remains after rm (exists=%v err=%v)", exists, err)
	}
	ownership = loadHelperOwnership(t)
	if len(ownership.Records) != 0 {
		t.Fatalf("helper ownership remains after rm: %+v", ownership.Records)
	}
	requireHelperAudit(t, loadHelperAudit(t), "volume.remove", env.uid)

	beforeProbeVolumes, err := os.ReadFile(filepath.Join(env.dataDir, state.VolumesName))
	mustOK(t, err, "reading volumes state after rm")
	requireHelperProbeError(t,
		`{"kind":"bogus","protocol":1,"id":"probe-kind","operation":"helper.info","params":{}}`,
		protocol.CodeBadFrame)
	requireHelperProbeError(t,
		`{"kind":"request","protocol":1,"id":"probe-field","operation":"helper.info","params":{},"extra":true}`,
		protocol.CodeUnknownField)
	requireHelperProbeError(t,
		`{"kind":"request","protocol":2,"id":"probe-version","operation":"helper.info","params":{}}`,
		protocol.CodeBadVersion)
	requireHelperProbeError(t,
		`{"kind":"request","protocol":1,"id":"probe-op","operation":"host.exec","params":{}}`,
		protocol.CodeUnknownOperation)
	requireHelperProbeError(t,
		`{"kind":"request","protocol":1,"id":"probe-params","operation":"helper.info","params":[]}`,
		protocol.CodeInvalidArgument)
	requireHelperProbeClosed(t, []byte("not-json"))
	requireHelperProbeClosed(t, []byte(`{"kind":"request","protocol":1,"id":"probe-dangling"`))
	conn := dialHelperSocket(t)
	oversize := make([]byte, protocol.FrameHeaderSize)
	binary.BigEndian.PutUint32(oversize, protocol.MaxFrameBytes+1)
	_, err = conn.Write(oversize)
	mustOK(t, err, "writing oversize helper frame header")
	if _, err := protocol.ReadFrame(conn); err == nil {
		_ = conn.Close()
		t.Fatal("oversize helper frame received a response")
	}
	_ = conn.Close()
	positive, err := rawHelperCall(helperSocketPath, []byte(
		`{"kind":"request","protocol":1,"id":"probe-ok","operation":"helper.info","params":{}}`))
	if err != nil || !positive.OK || !strings.Contains(string(positive.Result), `"protocol":1`) {
		t.Fatalf("valid helper.info after probes = %+v, %v", positive, err)
	}
	ownership = loadHelperOwnership(t)
	if len(ownership.Records) != 0 {
		t.Fatalf("protocol probes changed helper ownership: %+v", ownership.Records)
	}
	afterProbeVolumes, err := os.ReadFile(filepath.Join(env.dataDir, state.VolumesName))
	mustOK(t, err, "reading volumes state after probes")
	if !bytes.Equal(afterProbeVolumes, beforeProbeVolumes) {
		t.Fatal("protocol probes changed local volumes state")
	}
	entries, err := os.ReadDir(helper.DefaultRuntimeJailDir)
	mustOK(t, err, "reading helper runtime jail directory")
	if len(entries) != 0 {
		t.Fatalf("protocol probes left helper runtime jail files: %v", entries)
	}

	env.cleanup(t)
	for _, path := range []string{
		helper.DefaultPolicyPath,
		helper.DefaultRCPath,
		helper.DefaultRCConfPath,
		helper.DefaultStateDir,
		helper.DefaultRuntimeJailDir,
		"/var/run/potter.pid",
		env.workDir,
		env.cli,
	} {
		if pathExists(path) {
			t.Errorf("helper setup residue %s remains after cleanup", path)
		}
	}
	if exists, err := zfs.New(h.host).Exists(ctx, env.datasetRoot); err != nil || exists {
		t.Errorf("helper setup dataset %s remains (exists=%v err=%v)", env.datasetRoot, exists, err)
	}
	if !env.harryGroupExisted {
		if _, err := user.LookupGroup("harry"); err == nil {
			t.Error("harry group remains after cleanup")
		}
	}
	if _, err := user.Lookup(env.username); err == nil {
		t.Errorf("operator %s remains after cleanup", env.username)
	}
	if _, err := os.Lstat(helperSocketPath); err != nil {
		t.Errorf("harness helper socket was not restored: %v", err)
	}
}
