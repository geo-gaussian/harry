//go:build freebsd

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const (
	helperRuntimeDir = "/var/run/harry"
	helperSocketPath = helperRuntimeDir + "/potter.sock"
	helperPolicyPath = helperRuntimeDir + "/e2e-policy.yaml"
	helperStateDir   = helperRuntimeDir + "/e2e-state"
)

func (h *harness) startHelper() error {
	policy, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "helper-policy.yaml"))
	if err != nil {
		return fmt.Errorf("reading the helper policy fixture: %w", err)
	}
	policy = []byte(strings.ReplaceAll(string(policy), "zroot/harry", h.pool))
	if _, err := os.Stat(helperRuntimeDir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(helperRuntimeDir, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", helperRuntimeDir, err)
		}
		h.helperDirMade = true
	} else if err != nil {
		return fmt.Errorf("inspecting %s: %w", helperRuntimeDir, err)
	}
	if err := os.MkdirAll(helperStateDir, 0o700); err != nil {
		return errors.Join(fmt.Errorf("creating %s: %w", helperStateDir, err), h.stopHelper())
	}
	if err := os.WriteFile(helperPolicyPath, policy, 0o600); err != nil {
		return errors.Join(fmt.Errorf("writing %s: %w", helperPolicyPath, err), h.stopHelper())
	}
	cli, err := e2eCLIPath()
	if err != nil {
		return errors.Join(err, h.stopHelper())
	}
	command := exec.Command(cli, "helper", "serve", "--config", helperPolicyPath)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return errors.Join(fmt.Errorf("starting the helper service: %w", err), h.stopHelper())
	}
	h.helperCmd = command
	done := make(chan struct{})
	h.helperDone = done
	go func() {
		h.helperErr = command.Wait()
		close(done)
	}()
	if err := h.waitForHelper(); err != nil {
		return errors.Join(err, h.stopHelper())
	}
	return nil
}

func (h *harness) waitForHelper() error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-h.helperDone:
			if h.helperErr != nil {
				return fmt.Errorf("helper exited before listening: %w", h.helperErr)
			}
			return errors.New("helper exited before listening")
		default:
		}
		info, err := os.Stat(helperSocketPath)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for the helper socket")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *harness) stopHelper() error {
	var failures []error
	if h.helperCmd != nil {
		command, done := h.helperCmd, h.helperDone
		h.helperCmd, h.helperDone = nil, nil
		if err := command.Process.Signal(syscall.SIGTERM); err != nil &&
			!errors.Is(err, os.ErrProcessDone) {
			failures = append(failures, fmt.Errorf("signalling the helper service: %w", err))
		}
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = command.Process.Kill()
			<-done
			failures = append(failures, errors.New("helper service did not stop after SIGTERM"))
		}
		if h.helperErr != nil && !errors.Is(h.helperErr, os.ErrProcessDone) {
			failures = append(failures, fmt.Errorf("helper service: %w", h.helperErr))
		}
		h.helperErr = nil
	}
	if err := os.Remove(helperSocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperSocketPath, err))
	}
	if err := h.cleanupHelperNetworks(); err != nil {
		failures = append(failures, err)
	}
	if err := os.RemoveAll(helperStateDir); err != nil {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperStateDir, err))
	}
	if err := os.Remove(helperPolicyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing %s: %w", helperPolicyPath, err))
	}
	if h.helperDirMade {
		h.helperDirMade = false
		if err := os.RemoveAll(helperRuntimeDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("removing %s: %w", helperRuntimeDir, err))
		}
	}
	return errors.Join(failures...)
}

func (h *harness) cleanupHelperNetworks() error {
	if _, err := os.Stat(helperStateDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspecting %s: %w", helperStateDir, err)
	}
	state, err := helper.OpenHelperState(
		helperStateDir, filepath.Join(helperStateDir, "audit.jsonl"), 1,
	)
	if err != nil {
		return fmt.Errorf("opening helper state for network cleanup: %w", err)
	}
	networks, err := state.LoadNetworks()
	if err != nil {
		return fmt.Errorf("loading helper networks for cleanup: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, record := range networks.Networks {
		_, _ = h.host.Run(ctx, "/sbin/ifconfig", record.Bridge, "destroy")
		_, _ = h.host.Run(ctx, "/sbin/pfctl", "-a", "harry/net-"+record.ID, "-F", "all")
	}
	return nil
}

const helperTestTimeout = 10 * time.Minute

type helperSetupEnvironment struct {
	h                 *harness
	cli               string
	workDir           string
	username          string
	configPath        string
	dataDir           string
	homeDir           string
	datasetRoot       string
	uid               uint32
	gid               uint32
	harryGroupExisted bool
	rcDirExisted      bool
	rcConfDirExisted  bool
	runtimeDirExisted bool
	createdUser       bool
	cleaned           bool
}

func mustOK(t *testing.T, err error, message string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", message, err)
	}
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func copyHelperCLI(t *testing.T, source string) string {
	t.Helper()
	info, err := os.Stat(source)
	mustOK(t, err, "stat CLI "+source)
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		t.Fatalf("CLI %s has setuid/setgid mode %v", source, info.Mode())
	}
	data, err := os.ReadFile(source)
	mustOK(t, err, "reading CLI "+source)
	target := filepath.Join(os.TempDir(), fmt.Sprintf("harry-e2e-helper-cli-%d", os.Getpid()))
	mustOK(t, os.WriteFile(target, data, 0o755), "writing CLI copy")
	mustOK(t, os.Chmod(target, 0o755), "setting CLI copy mode")
	return target
}

func runHelperTestCLI(
	ctx context.Context, t *testing.T, cli string, cred *syscall.Credential, env []string, args ...string,
) quickstartResult {
	t.Helper()
	command := exec.CommandContext(ctx, cli, args...)
	if cred != nil {
		command.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	}
	command.Env = env
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	command.WaitDelay = 5 * time.Second
	err := command.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	result := quickstartResult{stdout: stdout.String(), stderr: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.exit = exitErr.ExitCode()
		return result
	}
	if err != nil {
		t.Fatalf("running %s %v: %v", cli, args, err)
	}
	return result
}

func requireOwnerMode(t *testing.T, path string, uid uint32, mode os.FileMode) {
	t.Helper()
	gotUID, _, gotMode := hostOwnerMode(t, path)
	if gotUID != uid || gotMode != mode {
		t.Errorf("%s owner/mode = %d:%04o, want %d:%04o", path, gotUID, gotMode, uid, mode)
	}
}

func helperHarnessGID(t *testing.T) uint32 {
	t.Helper()
	group, err := user.LookupGroup("harry")
	mustOK(t, err, "looking up harry group")
	parsed, err := strconv.ParseUint(group.Gid, 10, 32)
	mustOK(t, err, "parsing harry group id "+group.Gid)
	return uint32(parsed)
}

func waitForHelperSocket(t *testing.T, path string, groupID uint32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid == 0 && stat.Gid == groupID {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for helper socket %s root:%d 0660", path, groupID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func readPotterPID() int {
	data, err := os.ReadFile("/var/run/potter.pid")
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func stopPotterService(ctx context.Context, h *harness) error {
	var failures []error
	if pathExists(helper.DefaultRCPath) {
		result, err := h.host.Run(ctx, helper.DefaultServiceCommand, "potter", "stop")
		if err != nil {
			failures = append(failures, fmt.Errorf("service potter stop: %w", err))
		} else if result.ExitCode != 0 && pathExists(helperSocketPath) {
			failures = append(failures, fmt.Errorf("service potter stop: %s",
				strings.TrimSpace(string(result.Stderr))))
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for pathExists(helperSocketPath) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if pathExists(helperSocketPath) {
		if pid := readPotterPID(); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		killDeadline := time.Now().Add(5 * time.Second)
		for pathExists(helperSocketPath) && time.Now().Before(killDeadline) {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if pathExists(helperSocketPath) {
		failures = append(failures, fmt.Errorf("helper socket %s remains after stop", helperSocketPath))
	}
	return errors.Join(failures...)
}

func createStaleHelperSocket(t *testing.T) uint64 {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: helperSocketPath, Net: "unix"})
	mustOK(t, err, "creating stale socket")
	listener.SetUnlinkOnClose(false)
	mustOK(t, listener.Close(), "closing stale socket")
	info, err := os.Lstat(helperSocketPath)
	mustOK(t, err, "stat stale socket")
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("stale socket has no inode metadata")
	}
	return stat.Ino
}

func loadHelperOwnership(t *testing.T) helper.OwnershipFile {
	t.Helper()
	helperState, err := helper.OpenHelperState(helper.DefaultStateDir,
		filepath.Join(helper.DefaultStateDir, helper.DefaultAuditLogName), helper.DefaultMaxAuditBytes)
	mustOK(t, err, "opening helper state")
	ownership, err := helperState.LoadOwnership()
	mustOK(t, err, "loading helper ownership")
	return ownership
}

func loadHelperAudit(t *testing.T) []helper.AuditRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(helper.DefaultStateDir, helper.DefaultAuditLogName))
	mustOK(t, err, "reading helper audit log")
	records := make([]helper.AuditRecord, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record helper.AuditRecord
		mustOK(t, json.Unmarshal([]byte(line), &record), "decoding helper audit record")
		records = append(records, record)
	}
	return records
}

func requireHelperAudit(t *testing.T, records []helper.AuditRecord, operation string, uid uint32) {
	t.Helper()
	for _, record := range records {
		if record.Operation == operation && record.PeerUID == uid &&
			record.Outcome == helper.AuditOutcomeSuccess {
			return
		}
	}
	t.Fatalf("helper audit has no successful %s for uid %d: %+v", operation, uid, records)
}

func loadUserVolumes(t *testing.T, dataDir string) state.VolumesFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, state.VolumesName))
	if errors.Is(err, os.ErrNotExist) {
		return state.VolumesFile{}
	}
	mustOK(t, err, "reading user volumes state")
	var file state.VolumesFile
	mustOK(t, json.Unmarshal(data, &file), "decoding user volumes state")
	return file
}

func (e *helperSetupEnvironment) credential() *syscall.Credential {
	return &syscall.Credential{Uid: e.uid, Gid: e.gid, Groups: []uint32{e.gid}}
}

func (e *helperSetupEnvironment) operatorEnv() []string {
	return []string{
		"HOME=" + e.homeDir, "USER=" + e.username, "LOGNAME=" + e.username, "PATH=/nonexistent",
	}
}

func (e *helperSetupEnvironment) runOperator(
	ctx context.Context, t *testing.T, args ...string,
) quickstartResult {
	t.Helper()
	full := append([]string{"--config", e.configPath}, args...)
	return runHelperTestCLI(ctx, t, e.cli, e.credential(), e.operatorEnv(), full...)
}

func (e *helperSetupEnvironment) createOperator(ctx context.Context, t *testing.T) {
	t.Helper()
	result, err := e.h.host.Run(ctx, helper.DefaultPWCommand,
		"useradd", "-n", e.username, "-g", "harry", "-d", e.homeDir, "-s", "/bin/sh")
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("creating operator %s: err=%v exit=%d stderr=%s",
			e.username, err, result.ExitCode, result.Stderr)
	}
	e.createdUser = true
	account, err := user.Lookup(e.username)
	mustOK(t, err, "looking up operator "+e.username)
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	mustOK(t, err, "parsing operator uid "+account.Uid)
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	mustOK(t, err, "parsing operator gid "+account.Gid)
	e.uid, e.gid = uint32(uid), uint32(gid)
	for _, dir := range []string{e.homeDir, e.dataDir, filepath.Join(e.dataDir, "logs"), e.workDir} {
		mustOK(t, os.MkdirAll(dir, 0o700), "creating operator directory "+dir)
		mustOK(t, os.Chown(dir, int(e.uid), int(e.gid)), "chown operator directory "+dir)
		mustOK(t, os.Chmod(dir, 0o700), "chmod operator directory "+dir)
	}
	config := e2eConfigContents(e.h.pool, e.datasetRoot, e.dataDir, "lo1", "10.0.0.0/24", defaultE2EMirror)
	mustOK(t, os.WriteFile(e.configPath, []byte(config), 0o600), "writing operator config")
	mustOK(t, os.Chown(e.configPath, int(e.uid), int(e.gid)), "chown operator config")
	mustOK(t, os.Chmod(e.configPath, 0o600), "chmod operator config")
}

func requireOperatorPrivateFiles(t *testing.T, root string, uid uint32) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s has unexpected metadata type %T", path, info.Sys())
		}
		if stat.Uid != uid {
			return fmt.Errorf("%s owner = %d, want operator uid %d", path, stat.Uid, uid)
		}
		if info.IsDir() && info.Mode().Perm() != 0o700 {
			return fmt.Errorf("%s directory mode = %04o, want 0700", path, info.Mode().Perm())
		}
		if info.Mode().IsRegular() && info.Mode().Perm() != 0o600 {
			return fmt.Errorf("%s file mode = %04o, want 0600", path, info.Mode().Perm())
		}
		return nil
	})
	mustOK(t, err, "checking operator private files")
}

func (e *helperSetupEnvironment) cleanup(t *testing.T) {
	if e == nil || e.cleaned {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var failures []error
	if err := stopPotterService(ctx, e.h); err != nil {
		failures = append(failures, err)
	}
	if e.createdUser {
		result, err := e.h.host.Run(ctx, helper.DefaultPWCommand, "userdel", "-n", e.username)
		if err != nil || result.ExitCode != 0 {
			failures = append(failures, fmt.Errorf("deleting operator %s: err=%v exit=%d stderr=%s",
				e.username, err, result.ExitCode, strings.TrimSpace(string(result.Stderr))))
		}
	}
	if !e.harryGroupExisted {
		result, err := e.h.host.Run(ctx, helper.DefaultPWCommand, "groupdel", "-n", "harry")
		if err != nil || result.ExitCode != 0 {
			if _, lookupErr := user.LookupGroup("harry"); lookupErr == nil {
				failures = append(failures, fmt.Errorf("deleting harry group: err=%v exit=%d stderr=%s",
					err, result.ExitCode, strings.TrimSpace(string(result.Stderr))))
			}
		}
	}
	for _, path := range []string{
		helper.DefaultPolicyPath, helper.DefaultRCPath, helper.DefaultRCConfPath,
		"/var/run/potter.pid", helperSocketPath, helper.DefaultRuntimeJailDir, helper.DefaultStateDir,
	} {
		if err := os.RemoveAll(path); err != nil {
			failures = append(failures, fmt.Errorf("removing %s: %w", path, err))
		}
	}
	_ = os.Remove(filepath.Dir(helper.DefaultPolicyPath))
	if !e.rcDirExisted {
		_ = os.Remove(filepath.Dir(helper.DefaultRCPath))
	}
	if !e.rcConfDirExisted {
		_ = os.Remove(filepath.Dir(helper.DefaultRCConfPath))
	}
	if !e.runtimeDirExisted {
		_ = os.RemoveAll(helperRuntimeDir)
	}
	if err := zfs.New(e.h.host).Destroy(ctx, e.datasetRoot, true); err != nil &&
		!errors.Is(err, zfs.ErrNotFound) {
		failures = append(failures, fmt.Errorf("destroying %s: %w", e.datasetRoot, err))
	}
	for _, path := range []string{e.workDir, e.cli} {
		if path != "" {
			if err := os.RemoveAll(path); err != nil {
				failures = append(failures, fmt.Errorf("removing %s: %w", path, err))
			}
		}
	}
	if err := e.h.startHelper(); err != nil {
		failures = append(failures, fmt.Errorf("restarting harness helper: %w", err))
	}
	if len(failures) > 0 {
		t.Errorf("helper setup cleanup: %v", errors.Join(failures...))
	}
	e.cleaned = true
}
