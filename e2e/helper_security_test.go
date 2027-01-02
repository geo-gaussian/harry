//go:build freebsd

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const helperClientSocketEnv = "HARRY_E2E_HELPER_CLIENT_SOCKET"

// runHelperSocketClientChild is the re-exec entry point used to execute raw
// helper protocol probes under an unprivileged kernel credential.
func runHelperSocketClientChild() (bool, int) {
	socket := os.Getenv(helperClientSocketEnv)
	if socket == "" {
		return false, 0
	}
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return true, 90
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	payload, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return true, 91
	}
	if len(payload) > 0 {
		// A denied peer may be closed before the payload is consumed; any
		// partial write or reset is observed as an empty response below.
		_, _ = conn.Write(payload)
	}
	response, _ := io.ReadAll(conn)
	if len(response) > 0 {
		_, _ = os.Stdout.Write(response)
	}
	return true, 0
}

func helperRequestPayload(t *testing.T, id, operation string, params any) []byte {
	t.Helper()
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	body, err := protocol.EncodeMessage(protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: id,
		Operation: operation, Params: rawParams,
	})
	if err != nil {
		t.Fatal(err)
	}
	var payload bytes.Buffer
	if err := protocol.WriteFrame(&payload, body); err != nil {
		t.Fatal(err)
	}
	return payload.Bytes()
}

func helperStreamPayload(
	t *testing.T, id, operation string, params any, stream uint32, data []byte,
) []byte {
	t.Helper()
	payload := helperRequestPayload(t, id, operation, params)
	frame, err := protocol.EncodeMessage(protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: id,
		Stream: stream, Channel: protocol.ChannelData, Data: data, EOF: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, _ = out.Write(payload)
	if err := protocol.WriteFrame(&out, frame); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func decodeHelperResponse(t *testing.T, raw []byte) protocol.Response {
	t.Helper()
	frame, err := protocol.ReadFrame(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("reading helper response frame: %v", err)
	}
	message, err := protocol.DecodeMessage(frame)
	if err != nil {
		t.Fatalf("decoding helper response: %v", err)
	}
	response, ok := message.(protocol.Response)
	if !ok {
		t.Fatalf("helper returned %T, want response", message)
	}
	return response
}

func helperExchange(t *testing.T, socket string, payload []byte) (protocol.Response, error) {
	t.Helper()
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return protocol.Response{}, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(payload); err != nil {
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

func runRawHelperClient(
	ctx context.Context, t *testing.T, binary string, cred *syscall.Credential,
	socket string, payload []byte,
) quickstartResult {
	t.Helper()
	command := exec.CommandContext(ctx, binary)
	if cred != nil {
		command.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	}
	command.Env = append(os.Environ(), helperClientSocketEnv+"="+socket)
	command.Stdin = bytes.NewReader(payload)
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
		t.Fatalf("running raw helper client: %v", err)
	}
	return result
}

func rawHelperResponse(
	ctx context.Context, t *testing.T, binary string, cred *syscall.Credential,
	socket string, payload []byte,
) protocol.Response {
	t.Helper()
	result := runRawHelperClient(ctx, t, binary, cred, socket, payload)
	if result.exit != 0 {
		t.Fatalf("raw helper client exit=%d stderr=%q", result.exit, result.stderr)
	}
	return decodeHelperResponse(t, []byte(result.stdout))
}

type securityHelper struct {
	cmd      *exec.Cmd
	exited   chan struct{}
	waitErr  error
	socket   string
	stateDir string
}

func lookupGroupGID(t *testing.T, name string) uint32 {
	t.Helper()
	group, err := user.LookupGroup(name)
	mustOK(t, err, "looking up group "+name)
	parsed, err := strconv.ParseUint(group.Gid, 10, 32)
	mustOK(t, err, "parsing group id "+group.Gid)
	return uint32(parsed)
}

func startSecurityHelper(
	t *testing.T, ctx context.Context, h *harness, cli string,
	socketGroup uint32, allowedGroup string, maxControlBytes int,
) *securityHelper {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "helper-policy.yaml"))
	mustOK(t, err, "reading helper policy fixture")
	tempDir, err := os.MkdirTemp("/tmp", "harry-e2e-security-")
	mustOK(t, err, "creating isolated helper directory")
	t.Cleanup(func() { _ = os.RemoveAll(tempDir) })
	mustOK(t, os.Chmod(tempDir, 0o755), "setting isolated helper directory mode")
	stateDir := filepath.Join(tempDir, "state")
	mustOK(t, os.MkdirAll(stateDir, 0o700), "creating helper state directory")
	socket := filepath.Join(tempDir, "potter.sock")
	policy := string(fixture)
	replacements := map[string]string{
		"path: /var/run/harry/potter.sock": "path: " + socket,
		"dir: /var/run/harry/e2e-state":    "dir: " + stateDir,
		"allowed_groups: [wheel]":          "allowed_groups: [" + allowedGroup + "]",
		"datasets: [zroot/harry]":          "datasets: [" + h.pool + "]",
		"max_control_bytes: 65536":         fmt.Sprintf("max_control_bytes: %d", maxControlBytes),
	}
	for old, next := range replacements {
		policy = strings.Replace(policy, old, next, 1)
	}
	policyPath := filepath.Join(tempDir, "potter.yaml")
	mustOK(t, os.WriteFile(policyPath, []byte(policy), 0o600), "writing helper policy")
	command := exec.CommandContext(ctx, cli, "helper", "serve", "--config", policyPath)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	mustOK(t, command.Start(), "starting isolated helper")
	instance := &securityHelper{
		cmd: command, exited: make(chan struct{}), socket: socket, stateDir: stateDir,
	}
	go func() {
		instance.waitErr = command.Wait()
		close(instance.exited)
	}()
	t.Cleanup(func() {
		if err := instance.stop(); err != nil {
			t.Errorf("stopping isolated helper: %v", err)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-instance.exited:
			t.Fatalf("isolated helper exited before listening: %v", instance.waitErr)
		default:
		}
		info, err := os.Lstat(socket)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			stat, ok := info.Sys().(*syscall.Stat_t)
			if ok && stat.Uid == 0 && stat.Gid == socketGroup {
				return instance
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for isolated helper socket %s", socket)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *securityHelper) stop() error {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	var failures []error
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil &&
		!errors.Is(err, os.ErrProcessDone) {
		select {
		case <-s.exited:
		default:
			failures = append(failures, fmt.Errorf("signalling isolated helper: %w", err))
		}
	}
	select {
	case <-s.exited:
		if s.waitErr != nil && !errors.Is(s.waitErr, os.ErrProcessDone) {
			failures = append(failures, fmt.Errorf("isolated helper: %w", s.waitErr))
		}
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
		failures = append(failures, errors.New("isolated helper did not stop"))
	}
	if err := os.Remove(s.socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing isolated socket: %w", err))
	}
	return errors.Join(failures...)
}

func loadAuditRecords(t *testing.T, path string) []helper.AuditRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	mustOK(t, err, "reading helper audit log")
	records := make([]helper.AuditRecord, 0)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record helper.AuditRecord
		mustOK(t, json.Unmarshal([]byte(line), &record), "decoding audit record")
		records = append(records, record)
	}
	return records
}

func requireNoOwnership(t *testing.T, stateDir string) {
	t.Helper()
	state, err := helper.OpenHelperState(stateDir,
		filepath.Join(stateDir, helper.DefaultAuditLogName), helper.DefaultMaxAuditBytes)
	mustOK(t, err, "opening helper state")
	ownership, err := state.LoadOwnership()
	mustOK(t, err, "loading helper ownership")
	if len(ownership.Records) != 0 {
		t.Fatalf("security probes changed helper ownership: %+v", ownership.Records)
	}
}

func copySecurityBinary(t *testing.T, source, label string) string {
	t.Helper()
	info, err := os.Stat(source)
	mustOK(t, err, "stat "+source)
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		t.Fatalf("%s has setuid/setgid mode %v", source, info.Mode())
	}
	data, err := os.ReadFile(source)
	mustOK(t, err, "reading "+source)
	target := filepath.Join(os.TempDir(),
		fmt.Sprintf("harry-e2e-security-%s-%d", label, os.Getpid()))
	mustOK(t, os.WriteFile(target, data, 0o755), "writing "+target)
	mustOK(t, os.Chmod(target, 0o755), "chmod "+target)
	t.Cleanup(func() { _ = os.Remove(target) })
	return target
}

func TestHelperSecurityBoundaries(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), helperTestTimeout)
	defer cancel()
	cli := quickstartCLIPath(t)
	executable, err := os.Executable()
	mustOK(t, err, "resolving the E2E test binary")
	clientBinary := copySecurityBinary(t, executable, "client")
	operatorCLI := copySecurityBinary(t, cli, "cli")
	_, wheelGID, _ := hostOwnerMode(t, helperSocketPath)
	daemonGID := lookupGroupGID(t, "daemon")
	operatorCred := &syscall.Credential{
		Uid: 65534, Gid: wheelGID, Groups: []uint32{wheelGID},
	}
	operatorEnv := []string{
		"HOME=/nonexistent", "USER=nobody", "LOGNAME=nobody", "PATH=/nonexistent",
	}

	t.Run("kernel peer denial", func(t *testing.T) {
		isolated := startSecurityHelper(t, ctx, h, cli, wheelGID, "daemon", 65536)
		positive, err := helperExchange(t, isolated.socket,
			helperRequestPayload(t, "peer-root", "helper.info", map[string]any{}))
		if err != nil || !positive.OK {
			t.Fatalf("isolated helper root probe = %+v, %v", positive, err)
		}
		payload := helperRequestPayload(t, "peer-denied", "helper.info", map[string]any{})
		denied := runRawHelperClient(ctx, t, clientBinary, operatorCred, isolated.socket, payload)
		if denied.exit != 0 || denied.stdout != "" {
			t.Fatalf("denied peer result exit=%d stdout=%q stderr=%q\"",
				denied.exit, denied.stdout, denied.stderr)
		}
		auditPath := filepath.Join(isolated.stateDir, helper.DefaultAuditLogName)
		records := loadAuditRecords(t, auditPath)
		denials := 0
		for _, record := range records {
			if record.Operation == "connect" && record.Outcome == helper.AuditOutcomeDenied &&
				record.PeerUID == 65534 && record.ErrorCode == string(protocol.CodeUnauthorized) {
				denials++
			}
		}
		if denials != 1 {
			t.Fatalf("peer denial audit count = %d, want 1", denials)
		}
		osDeniedCred := &syscall.Credential{
			Uid: 65534, Gid: daemonGID, Groups: []uint32{daemonGID},
		}
		osDenied := runRawHelperClient(ctx, t, clientBinary, osDeniedCred, isolated.socket, payload)
		if osDenied.exit == 0 ||
			!strings.Contains(strings.ToLower(osDenied.stderr), "permission denied") {
			t.Fatalf("socket permission denial exit=%d stderr=%q",
				osDenied.exit, osDenied.stderr)
		}
		if count := len(loadAuditRecords(t, auditPath)); count != len(records) {
			t.Fatalf("socket permission denial wrote audit records: count=%d want=%d",
				count, len(records))
		}
		after, err := helperExchange(t, isolated.socket,
			helperRequestPayload(t, "peer-after", "helper.info", map[string]any{}))
		if err != nil || !after.OK {
			t.Fatalf("isolated helper after denial = %+v, %v", after, err)
		}
		requireNoOwnership(t, isolated.stateDir)
	})

	t.Run("malformed and oversize frames", func(t *testing.T) {
		before, err := loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading harness helper ownership before probes")
		requireHelperProbeError(t,
			`{"kind":"bogus","protocol":1,"id":"bad-kind","operation":"helper.info","params":{}}`,
			protocol.CodeBadFrame)
		requireHelperProbeError(t,
			`{"kind":"request","protocol":1,"id":"bad-field","operation":"helper.info","params":{},"extra":true}`,
			protocol.CodeUnknownField)
		requireHelperProbeError(t,
			`{"kind":"request","protocol":2,"id":"bad-version","operation":"helper.info","params":{}}`,
			protocol.CodeBadVersion)
		requireHelperProbeError(t,
			`{"kind":"request","protocol":1,"id":"bad-op","operation":"host.exec","params":{}}`,
			protocol.CodeUnknownOperation)
		requireHelperProbeError(t,
			`{"kind":"request","protocol":1,"id":"bad-params","operation":"helper.info","params":[]}`,
			protocol.CodeInvalidArgument)
		requireHelperProbeClosed(t, []byte("not-json"))
		requireHelperProbeClosed(t, []byte(`{"kind":"request","protocol":1,"id":"dangling"`))
		conn := dialHelperSocket(t)
		truncated := []byte{0, 0, 0, 40, '{', '"', 'k'}
		_, err = conn.Write(truncated)
		mustOK(t, err, "writing truncated helper frame")
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := protocol.ReadFrame(conn); err == nil {
			_ = conn.Close()
			t.Fatal("truncated helper frame received a response")
		}
		_ = conn.Close()
		conn = dialHelperSocket(t)
		oversize := make([]byte, protocol.FrameHeaderSize)
		oversize[0], oversize[1], oversize[2], oversize[3] = 0, 1, 0, 1
		_, err = conn.Write(oversize)
		mustOK(t, err, "writing oversize helper frame header")
		if _, err := protocol.ReadFrame(conn); err == nil {
			_ = conn.Close()
			t.Fatal("oversize helper frame received a response")
		}
		_ = conn.Close()
		isolated := startSecurityHelper(t, ctx, h, cli, wheelGID, "daemon", 512)
		body := `{"kind":"request","protocol":1,"id":"oversize-body",` +
			`"operation":"helper.info","params":{}}` + strings.Repeat(" ", 600)
		big, err := helperExchange(t, isolated.socket, helperFrame([]byte(body)))
		if err != nil || big.Error == nil || big.Error.Code != protocol.CodeTooLarge ||
			big.ID != "oversize-body" {
			t.Fatalf("oversize control frame response = %+v, %v", big, err)
		}
		after, err := loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading harness helper ownership after probes")
		if len(after.Records) != len(before.Records) {
			t.Fatalf("malformed frames changed helper ownership")
		}
		positive, err := helperExchange(t, helperSocketPath,
			helperRequestPayload(t, "after-probes", "helper.info", map[string]any{}))
		if err != nil || !positive.OK {
			t.Fatalf("helper after malformed probes = %+v, %v", positive, err)
		}
	})

	t.Run("path escapes", func(t *testing.T) {
		before, err := loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading harness helper ownership before path probes")
		escapeDigest := "sha256:" + strings.Repeat("0", 64)
		cases := []struct {
			name     string
			manifest helper.BuildApplyManifest
		}{
			{
				name: "traversal",
				manifest: helper.BuildApplyManifest{Sources: []helper.BuildApplySource{{
					Source: "link",
					Entries: []helper.BuildApplyEntry{{
						Path: "../escape", Type: "file", Mode: 0o644, Size: 1,
						Digest: escapeDigest, FileID: 1,
					}},
				}}},
			},
			{
				name: "symlink",
				manifest: helper.BuildApplyManifest{Sources: []helper.BuildApplySource{{
					Source: "link",
					Entries: []helper.BuildApplyEntry{{
						Path: "link", Type: "symlink", Mode: 0o777, LinkTarget: "../outside",
					}},
				}}},
			},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				raw, err := json.Marshal(testCase.manifest)
				mustOK(t, err, "encoding build manifest")
				payload := helperStreamPayload(t, "escape-"+testCase.name, "build.apply",
					helper.BuildApplyParams{
						Dataset: h.dataset, Kind: "COPY", Mode: "docker", Line: 1,
						Args: []string{"link", "/app"},
					}, 1, raw)
				response, err := helperExchange(t, helperSocketPath, payload)
				if err != nil || response.Error == nil ||
					response.Error.Code != protocol.CodePathEscape {
					t.Fatalf("build apply escape response = %+v, %v", response, err)
				}
			})
		}
		copyPath := helperRequestPayload(t, "escape-copy", "jail.copy", helper.JailCopyParams{
			Ref: "demo", Dataset: h.dataset, Path: "/../escape", Direction: "out", Archive: true,
		})
		copyResponse, err := helperExchange(t, helperSocketPath, copyPath)
		if err != nil || copyResponse.Error == nil ||
			copyResponse.Error.Code != protocol.CodeInvalidArgument {
			t.Fatalf("jail copy escape response = %+v, %v", copyResponse, err)
		}
		hostPlan := helperRequestPayload(t, "escape-host", "host.setup.plan", helper.HostSetupParams{
			DatasetRoot: h.pool, Loopback: "lo1", Subnet: "10.0.0.0/24",
			DataDir: "/var/run/harry/../escape",
		})
		hostResponse, err := helperExchange(t, helperSocketPath, hostPlan)
		if err != nil || hostResponse.Error == nil ||
			hostResponse.Error.Code != protocol.CodeInvalidPath {
			t.Fatalf("host setup escape response = %+v, %v", hostResponse, err)
		}
		after, err := loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading harness helper ownership after path probes")
		if len(after.Records) != len(before.Records) {
			t.Fatalf("path escape probes changed helper ownership")
		}
	})

	t.Run("unreadable bind and copy sources", func(t *testing.T) {
		root, err := os.MkdirTemp("/tmp", "harry-e2e-sources-")
		mustOK(t, err, "creating source fixture directory")
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		mustOK(t, os.Chmod(root, 0o755), "setting source fixture mode")
		readableDir := filepath.Join(root, "readable")
		unreadableDir := filepath.Join(root, "unreadable")
		mustOK(t, os.Mkdir(readableDir, 0o755), "creating readable directory")
		mustOK(t, os.Mkdir(unreadableDir, 0o700), "creating unreadable directory")
		readableFile := filepath.Join(root, "readable.txt")
		unreadableFile := filepath.Join(root, "unreadable.txt")
		mustOK(t, os.WriteFile(readableFile, []byte("ok"), 0o644), "writing readable file")
		mustOK(t, os.WriteFile(unreadableFile, []byte("secret"), 0o600), "writing unreadable file")
		link := filepath.Join(root, "link")
		mustOK(t, os.Symlink(readableDir, link), "creating source symlink")
		mounts := func(source string) []jail.Mount {
			return []jail.Mount{{
				Source: source, Destination: "/data", Type: jail.MountTypeBind, ReadOnly: true,
			}}
		}
		callMount := func(id, source string, cred *syscall.Credential) protocol.Response {
			payload := helperRequestPayload(t, id, "volume.mount", helper.VolumeMountParams{
				DatasetRoot: h.dataset, Mounts: mounts(source), ValidateOnly: true,
			})
			if cred == nil {
				response, err := helperExchange(t, helperSocketPath, payload)
				if err != nil {
					t.Fatalf("%s exchange: %v", id, err)
				}
				return response
			}
			return rawHelperResponse(ctx, t, clientBinary, cred, helperSocketPath, payload)
		}
		if response := callMount("bind-readable", readableDir, operatorCred); !response.OK {
			t.Fatalf("readable bind source rejected: %+v", response)
		}
		denied := callMount("bind-denied", unreadableDir, operatorCred)
		if denied.Error == nil || denied.Error.Code != protocol.CodeUnauthorized {
			t.Fatalf("unreadable bind source response = %+v", denied)
		}
		symlink := callMount("bind-symlink", link, operatorCred)
		if symlink.Error == nil || symlink.Error.Code != protocol.CodeInvalidPath {
			t.Fatalf("symlink bind source response = %+v", symlink)
		}
		probe := func(source string) quickstartResult {
			return runHelperTestCLI(ctx, t, operatorCLI, operatorCred, operatorEnv,
				"__harry-helper-source-probe", "copy", source)
		}
		if result := probe(readableFile); result.exit != 0 {
			t.Fatalf("readable copy source probe exit=%d stderr=%q", result.exit, result.stderr)
		}
		if result := probe(unreadableFile); result.exit != 10 || result.stdout != "" {
			t.Fatalf("unreadable copy source probe exit=%d stdout=%q stderr=%q",
				result.exit, result.stdout, result.stderr)
		}
		if result := probe(link); result.exit != 12 {
			t.Fatalf("symlink copy source probe exit=%d, want 12", result.exit)
		}
	})

	t.Run("cross-owner denial", func(t *testing.T) {
		volumeRoot := h.dataset + "/security-volumes"
		volumeRemoved := false
		defer func() {
			if !volumeRemoved {
				request := helperRequestPayload(t, "owner-cleanup", "volume.remove",
					helper.VolumeRemoveParams{DatasetRoot: volumeRoot, Ref: "sec-owned"})
				_, _ = helperExchange(t, helperSocketPath, request)
			}
			_ = zfs.New(h.host).Destroy(ctx, volumeRoot, true)
		}()
		create := helperRequestPayload(t, "owner-create", "volume.create", helper.VolumeCreateParams{
			DatasetRoot: volumeRoot, Name: "sec-owned", Driver: "local",
		})
		created, err := helperExchange(t, helperSocketPath, create)
		if err != nil || !created.OK {
			t.Fatalf("root volume create = %+v, %v", created, err)
		}
		var volumeResult helper.VolumeResult
		mustOK(t, json.Unmarshal(created.Result, &volumeResult), "decoding volume result")
		volume := volumeResult.Volume
		if volume.Name != "sec-owned" {
			t.Fatalf("created volume = %+v", volume)
		}
		ownership, err := loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading harness helper ownership")
		owned := false
		for _, record := range ownership.Records {
			if record.Kind == "volume" && record.ID == volume.ID &&
				record.OwnerUID == 0 {
				owned = true
			}
		}
		if !owned {
			t.Fatalf("root volume ownership is missing: %+v", ownership.Records)
		}
		remove := helperRequestPayload(t, "owner-remove-denied", "volume.remove",
			helper.VolumeRemoveParams{DatasetRoot: volumeRoot, Ref: "sec-owned"})
		removed := rawHelperResponse(ctx, t, clientBinary, operatorCred, helperSocketPath, remove)
		if removed.Error == nil || removed.Error.Code != protocol.CodeNotOwner {
			t.Fatalf("operator volume remove response = %+v", removed)
		}
		exists, err := zfs.New(h.host).Exists(ctx, volume.Dataset)
		if err != nil || !exists {
			t.Fatalf("operator removed protected dataset %s (exists=%v err=%v)",
				volume.Dataset, exists, err)
		}
		dfParams := helper.ObserveDFParams{
			Images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion},
			Jails:  state.JailsFile{SchemaVersion: state.JailsSchemaVersion},
			Volumes: state.VolumesFile{
				SchemaVersion: state.VolumesSchemaVersion,
				Volumes:       []jail.Volume{volume},
			},
		}
		dfPayload := helperRequestPayload(t, "owner-observe", "observe.df", dfParams)
		operatorDF := rawHelperResponse(ctx, t, clientBinary, operatorCred, helperSocketPath, dfPayload)
		if !operatorDF.OK {
			t.Fatalf("operator observe.df failed: %+v", operatorDF)
		}
		var operatorUsage helper.ObserveDFResult
		mustOK(t, json.Unmarshal(operatorDF.Result, &operatorUsage), "decoding operator df")
		if len(operatorUsage.Usage.Volumes.Items) != 0 {
			t.Fatalf("operator saw foreign volume usage: %+v", operatorUsage.Usage.Volumes)
		}
		rootDF, err := helperExchange(t, helperSocketPath,
			helperRequestPayload(t, "root-observe", "observe.df", dfParams))
		if err != nil || !rootDF.OK {
			t.Fatalf("root observe.df = %+v, %v", rootDF, err)
		}
		var rootUsage helper.ObserveDFResult
		mustOK(t, json.Unmarshal(rootDF.Result, &rootUsage), "decoding root df")
		if len(rootUsage.Usage.Volumes.Items) != 1 ||
			rootUsage.Usage.Volumes.Items[0].Name != "sec-owned" {
			t.Fatalf("root volume usage = %+v", rootUsage.Usage.Volumes)
		}
		rootRemove, err := helperExchange(t, helperSocketPath,
			helperRequestPayload(t, "owner-remove", "volume.remove",
				helper.VolumeRemoveParams{DatasetRoot: volumeRoot, Ref: "sec-owned"}))
		if err != nil || !rootRemove.OK {
			t.Fatalf("root volume remove = %+v, %v", rootRemove, err)
		}
		volumeRemoved = true
		exists, err = zfs.New(h.host).Exists(ctx, volume.Dataset)
		if err != nil || exists {
			t.Fatalf("volume dataset remains after cleanup (exists=%v err=%v)", exists, err)
		}
		ownership, err = loadHelperStateOwnership(helperStateDir)
		mustOK(t, err, "loading helper ownership after cleanup")
		for _, record := range ownership.Records {
			if record.Kind == "volume" && record.ID == volume.ID {
				t.Fatalf("volume ownership remains after cleanup: %+v", record)
			}
		}
	})
}

func loadHelperStateOwnership(stateDir string) (helper.OwnershipFile, error) {
	state, err := helper.OpenHelperState(stateDir,
		filepath.Join(stateDir, helper.DefaultAuditLogName), helper.DefaultMaxAuditBytes)
	if err != nil {
		return helper.OwnershipFile{}, err
	}
	return state.LoadOwnership()
}
