//go:build freebsd

// cspell:ignore tailfail chatter ufffd

package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

const buildOutputSecret = "split-secret-token"

func buildOutputRunContext(
	t *testing.T, h *harness, op *capabilityEnvironment, mode, scenario string,
) string {
	t.Helper()
	source := filepath.Join(h.root, "e2e", "testdata", "phase3", "output", "run")
	dir := filepath.Join(op.workDir, "context-"+scenario)
	mustOK(t, os.MkdirAll(dir, 0o700), "creating build output context")
	for _, name := range []string{"entrypoint.sh", "Jailfile"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		mustOK(t, err, "reading build output fixture "+name)
		if name == "Jailfile" {
			text := strings.ReplaceAll(string(data), "SCENARIO=base", "SCENARIO="+scenario)
			text = strings.Replace(text, "/opt/entrypoint.sh basic", "/opt/entrypoint.sh "+mode, 1)
			data = []byte(text)
		}
		target := filepath.Join(dir, name)
		mustOK(t, os.WriteFile(target, data, 0o644), "writing "+target)
		mustOK(t, os.Chown(target, int(op.uid), int(op.credential.Gid)), "chown "+target)
	}
	mustOK(t, os.Chown(dir, int(op.uid), int(op.credential.Gid)), "chown "+dir)
	return dir
}

func buildOutputCommand(
	ctx context.Context, op *capabilityEnvironment, name string, args ...string,
) *exec.Cmd {
	command := exec.CommandContext(ctx, name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{Credential: op.credential}
	command.Env = op.operatorEnv()
	return command
}

func buildOutputArgs(op *capabilityEnvironment, args ...string) []string {
	return append([]string{"--config", op.configPath}, args...)
}

func startBuildOutputProcess(
	ctx context.Context, t *testing.T, op *capabilityEnvironment, args ...string,
) *observeProcess {
	t.Helper()
	command := buildOutputCommand(ctx, op, op.cli, buildOutputArgs(op, args...)...)
	return startObserveCommand(t, command, &lockedBuffer{}, &lockedBuffer{})
}

func startBuildOutputTTYProcess(
	ctx context.Context, t *testing.T, op *capabilityEnvironment, args ...string,
) *observeProcess {
	t.Helper()
	scriptArgs := append([]string{"-q", "/dev/null", op.cli}, buildOutputArgs(op, args...)...)
	command := buildOutputCommand(ctx, op, "/usr/bin/script", scriptArgs...)
	output := &lockedBuffer{}
	return startObserveCommand(t, command, output, output)
}

func startBuildOutputClosedStdout(
	ctx context.Context, t *testing.T, op *capabilityEnvironment, args ...string,
) (*observeProcess, func()) {
	t.Helper()
	reader, writer, err := os.Pipe()
	mustOK(t, err, "creating closed stdout pipe")
	command := buildOutputCommand(ctx, op, op.cli, buildOutputArgs(op, args...)...)
	process := newObserveProcess(command, &lockedBuffer{}, &lockedBuffer{})
	command.Stdout = writer
	command.Stderr = process.stderr
	startObserveProcess(t, process)
	mustOK(t, writer.Close(), "closing parent stdout writer")
	go func() {
		buffer := make([]byte, 4096)
		for {
			count, readErr := reader.Read(buffer)
			if count > 0 {
				_, _ = process.stdout.Write(buffer[:count])
			}
			if readErr != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = reader.Close() })
	return process, func() { _ = reader.Close() }
}

func requireBuildOutputSecretRedacted(t *testing.T, label, output string) {
	t.Helper()
	if strings.Contains(output, buildOutputSecret) {
		t.Fatalf("%s leaked the ENV secret:\n%s", label, output)
	}
}

func buildOutputImage(t *testing.T, op *capabilityEnvironment, tag string) jail.Image {
	t.Helper()
	images := decodeCapabilityState[state.ImagesFile](t,
		filepath.Join(op.dataDir, state.ImagesName))
	for _, record := range images.Images {
		if record.Repository+":"+record.Tag == tag {
			return record
		}
	}
	t.Fatalf("operator image %s is not registered", tag)
	return jail.Image{}
}

func requireNoBuildOutputImage(t *testing.T, op *capabilityEnvironment, tag string) {
	t.Helper()
	images := decodeCapabilityState[state.ImagesFile](t,
		filepath.Join(op.dataDir, state.ImagesName))
	for _, record := range images.Images {
		if record.Repository+":"+record.Tag == tag {
			t.Fatalf("operator image %s was registered unexpectedly: %+v", tag, record)
		}
	}
}

func requireNoBuildOutputResidue(
	ctx context.Context, t *testing.T, h *harness, env *failureEnvironment,
	op *capabilityEnvironment,
) {
	t.Helper()
	builds := decodeCapabilityState[state.BuildsFile](t,
		filepath.Join(op.dataDir, state.BuildsName))
	if len(builds.Builds) != 0 {
		t.Fatalf("operator build transactions remain: %+v", builds.Builds)
	}
	configs, err := filepath.Glob(filepath.Join(op.dataDir, "build", "*.conf"))
	mustOK(t, err, "globbing operator build configs")
	if len(configs) != 0 {
		t.Fatalf("operator build configs remain: %v", configs)
	}
	runtimes, err := jail.New(h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing jails: %v", err)
	}
	for _, runtime := range runtimes {
		if strings.HasPrefix(runtime.Name, "hp-build-") {
			t.Fatalf("ephemeral build jail %s remains", runtime.Name)
		}
	}
	configs, err = filepath.Glob(filepath.Join(helper.DefaultRuntimeJailDir, "hp-build-*.conf"))
	mustOK(t, err, "globbing helper build jail configs")
	if len(configs) != 0 {
		t.Fatalf("helper build jail configs remain: %v", configs)
	}
	phase2RequireNoWorkingDatasets(ctx, t, env)
}

func requireNoBuildOutputPersistence(t *testing.T, root string, markers []string) {
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, marker := range markers {
			if bytes.Contains(data, []byte(marker)) {
				t.Errorf("%s persisted RUN output marker %q", path, marker)
			}
		}
		return nil
	})
	mustOK(t, err, "scanning persisted output under "+root)
}

var buildOutputPersistenceMarkers = []string{
	"live-out-one", "live-err-one", "stream-out-one", "stream-err-one",
	"split-before-", "secret-stderr-", "ansi- red", "binary-",
	"long-start-", "unterminated-tail", "fail-stdout-one", "fail-stderr-",
	"fail-ansi-red", "fail-long-", "tail-line-1", "tail-failure-detail-",
	"live-ready", "live-heartbeat-",
}

func ttyTailWindow(t *testing.T, output, marker string) string {
	t.Helper()
	index := strings.Index(output, marker)
	if index < 0 {
		t.Fatalf("TTY output missing %q:\n%s", marker, output)
	}
	prefix := output[:index]
	clear := "\x1b[J"
	lastClear := strings.LastIndex(prefix, clear)
	if lastClear < 0 {
		t.Fatalf("TTY output has no clear sequence before %q:\n%q", marker, output)
	}
	return prefix[lastClear+len(clear):]
}

func requireTTYSuccess(t *testing.T, output, mode, identity string) {
	t.Helper()
	marker := "entrypoint.sh " + mode + " (success)"
	index := strings.Index(output, marker)
	if index < 0 {
		t.Fatalf("TTY success output missing %q:\n%s", marker, output)
	}
	prefix := output[:index]
	clear := "\x1b[J"
	successClear := strings.LastIndex(prefix, clear)
	if successClear < 0 || !strings.HasSuffix(prefix[:successClear], "\x1b[8A") {
		t.Fatalf("TTY success did not clear the bounded tail before %q:\n%q", marker, output)
	}
	if strings.Contains(output[successClear:index], "tail-line-") {
		t.Fatalf("TTY successful RUN output remained visible:\n%q", output[successClear:index])
	}
	previousClear := strings.LastIndex(prefix[:successClear], clear)
	if previousClear < 0 {
		t.Fatalf("TTY output has no rolling tail redraw:\n%s", output)
	}
	window := prefix[previousClear+len(clear):]
	for line := 5; line <= 12; line++ {
		if !strings.Contains(window, fmt.Sprintf("tail-line-%d\r\n", line)) {
			t.Fatalf("TTY rolling tail missing line %d:\n%s", line, window)
		}
	}
	for line := 1; line <= 4; line++ {
		if strings.Contains(window, fmt.Sprintf("tail-line-%d\r\n", line)) {
			t.Fatalf("TTY rolling tail retained line %d beyond eight lines:\n%s", line, window)
		}
	}
	built := strings.Index(output, "built "+identity)
	if built < index || strings.Contains(output[index:built], "tail-line-") {
		t.Fatalf("TTY output after success retained RUN lines:\n%s", output)
	}
}

func requireTTYFailure(t *testing.T, output, mode string) {
	t.Helper()
	marker := "entrypoint.sh " + mode + " (failure)"
	window := ttyTailWindow(t, output, marker)
	for line := 3; line <= 10; line++ {
		if !strings.Contains(window, fmt.Sprintf("tail-line-%d\r\n", line)) {
			t.Fatalf("TTY failure window missing line %d:\n%s", line, window)
		}
	}
	for line := 1; line <= 2; line++ {
		if strings.Contains(window, fmt.Sprintf("tail-line-%d\r\n", line)) {
			t.Fatalf("TTY failure window retained line %d:\n%s", line, window)
		}
	}
	if !strings.Contains(output, "tail-failure-detail-***") || !strings.Contains(output, "Error:") {
		t.Fatalf("TTY failure output missing redacted error:\n%s", output)
	}
}

func stopHelperForDisconnect(t *testing.T, h *harness) {
	t.Helper()
	command, done := h.helperCmd, h.helperDone
	if command == nil || command.Process == nil || done == nil {
		t.Fatal("harness helper is not running")
	}
	mustOK(t, command.Process.Signal(syscall.SIGTERM), "signalling helper disconnect")
	select {
	case <-done:
	case <-time.After(45 * time.Second):
		_ = command.Process.Kill()
		<-done
		t.Fatal("helper did not drain the active build and disconnect")
	}
	if h.helperErr != nil {
		t.Fatalf("helper disconnect exit: %v", h.helperErr)
	}
	h.helperCmd, h.helperDone, h.helperErr = nil, nil, nil
}

func helperMembershipTotals(t *testing.T) (int, int, []string) {
	t.Helper()
	leases, err := helperState(t).LoadLeases()
	mustOK(t, err, "loading helper leases")
	networks, err := helperState(t).LoadNetworks()
	mustOK(t, err, "loading helper networks")
	memberships := 0
	names := make([]string, 0)
	for _, network := range networks.Networks {
		memberships += len(network.Memberships)
		for _, membership := range network.Memberships {
			names = append(names, membership.ID+"="+membership.JailID)
		}
	}
	return len(leases.Addresses), memberships, names
}

func TestBuildRUNOutputThroughHelper(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 43, true, true, defaultE2EMirror)
	op := newCapabilityEnvironment(t, ctx, h, env, quickstartCLIPath(t))
	resolverBefore, resolverErr := os.ReadFile("/etc/resolv.conf")

	t.Run("plain streaming cache hit and no-cache", func(t *testing.T) {
		dir := buildOutputRunContext(t, h, op, "order", "s01")
		tag := "output:plain"
		live := startBuildOutputProcess(ctx, t, op, "build", "-t", tag,
			"--progress", "plain", dir)
		live.waitForOutput(t, "stream-out-one", 30*time.Second)
		select {
		case <-live.done:
			t.Fatalf("plain build exited before RUN output could be observed live")
		default:
		}
		if strings.Contains(live.stdout.String(), "built ") {
			t.Fatalf("plain build reported completion before RUN output finished")
		}
		first := live.wait(t, 2*time.Minute)
		requireQuickstartExit(t, first, "plain cache miss build")
		image := buildOutputImage(t, op, tag)
		if first.stderr != "" || strings.Contains(first.stdout, "\x1b[") {
			t.Fatalf("plain build output = %q stderr = %q", first.stdout, first.stderr)
		}
		requireBuildOutputSecretRedacted(t, "plain stdout", first.stdout)
		requireObserveOrder(t, first.stdout,
			"using "+filepath.Join(dir, "Jailfile")+" (bsd mode)",
			"[3/3] RUN /bin/sh /opt/entrypoint.sh order (cache miss)",
			"stream-out-one", "stream-err-one", "stream-out-two", "stream-err-two",
			"[3/3] RUN /bin/sh /opt/entrypoint.sh order (success)",
			"built "+image.Identity)

		hit := op.run("build", "-t", tag, "--progress", "plain", "--keep-run-output", dir)
		requireQuickstartExit(t, hit, "plain cache hit build")
		requireBuildOutputSecretRedacted(t, "plain cache hit stdout", hit.stdout)
		if hit.stderr != "" || strings.Contains(hit.stdout, "stream-") ||
			strings.Contains(hit.stdout, "(cache miss)") ||
			strings.Count(hit.stdout, "(cache hit)") != 3 ||
			!strings.Contains(hit.stdout, "built "+image.Identity) {
			t.Fatalf("plain cache hit output:\n%s", hit.stdout)
		}

		rebuilt := op.run("build", "-t", tag, "--progress", "plain",
			"--no-cache", "--keep-run-output", dir)
		requireQuickstartExit(t, rebuilt, "plain no-cache build")
		requireBuildOutputSecretRedacted(t, "plain no-cache stdout", rebuilt.stdout)
		requireObserveOrder(t, rebuilt.stdout,
			"[3/3] RUN /bin/sh /opt/entrypoint.sh order (cache rebuild)",
			"stream-out-one", "stream-err-one", "stream-out-two", "stream-err-two",
			"[3/3] RUN /bin/sh /opt/entrypoint.sh order (success)")
		if strings.Count(rebuilt.stdout, "(cache rebuild)") != 3 {
			t.Fatalf("plain no-cache count is wrong:\n%s", rebuilt.stdout)
		}
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("rawjson redacts sanitises bounds and streams again", func(t *testing.T) {
		dir := buildOutputRunContext(t, h, op, "complex", "s02")
		tag := "output:rawjson"
		check := func(result quickstartResult, wantLogs int) {
			t.Helper()
			requireQuickstartExit(t, result, "rawjson build")
			if result.stderr != "" || strings.Contains(result.stdout, "\x1b") ||
				strings.Contains(result.stdout, "using ") || strings.Contains(result.stdout, "built ") {
				t.Fatalf("rawjson output contains human text: %q", result.stdout)
			}
			requireBuildOutputSecretRedacted(t, "rawjson stdout", result.stdout)
			records := decodeBuildProgressOutput(t, result.stdout)
			logs := make([]buildProgressRecord, 0)
			image := buildOutputImage(t, op, tag)
			for _, record := range records {
				if record.Type == "log" {
					logs = append(logs, record)
				}
				if record.Type == "result" && record.Identity != image.Identity {
					t.Fatalf("rawjson result = %+v, want %s", record, image.Identity)
				}
			}
			if len(logs) != wantLogs ||
				strings.Count(result.stdout, `"type":"log"`) != wantLogs ||
				strings.Count(result.stdout, `"truncated":`) != wantLogs {
				t.Fatalf("rawjson log count = %d, want %d:\n%s", len(logs), wantLogs, result.stdout)
			}
			stdoutLines := make([]string, 0)
			stderrLines := make([]string, 0)
			longTruncated := false
			for _, record := range logs {
				if record.Step != 3 || record.Total != 3 || record.Data == "" ||
					len(record.Data) > 4096 || !utf8.ValidString(record.Data) {
					t.Fatalf("invalid rawjson log record = %+v", record)
				}
				if strings.ContainsAny(record.Data, "\x1b\r\x07") {
					t.Fatalf("rawjson log record was not sanitised: %+v", record)
				}
				if strings.HasPrefix(record.Data, "long-start-") && record.Truncated {
					longTruncated = true
				}
				switch record.Stream {
				case "stdout":
					stdoutLines = append(stdoutLines, record.Data)
				case "stderr":
					stderrLines = append(stderrLines, record.Data)
				default:
					t.Fatalf("rawjson log stream = %q", record.Stream)
				}
			}
			if wantLogs == 0 {
				return
			}
			wantStdout := []string{
				"split-before-***",
				"ansi- red -bell- -end CRLF",
				"binary-\ufffd\ufffd-nul- -end",
			}
			if len(stdoutLines) != 5 || len(stderrLines) != 1 ||
				strings.Join(stdoutLines[:3], "|") != strings.Join(wantStdout, "|") ||
				stderrLines[0] != "secret-stderr-***" ||
				!strings.HasPrefix(stdoutLines[3], "long-start-") ||
				len(stdoutLines[3]) != 4096 || !strings.HasSuffix(stdoutLines[3], "...") ||
				stdoutLines[4] != "unterminated-tail" {
				t.Fatalf("rawjson complex lines stdout=%q stderr=%q", stdoutLines, stderrLines)
			}
			if !longTruncated {
				t.Fatalf("rawjson long line was not marked truncated: %+v", logs)
			}
		}
		check(op.run("build", "-t", tag, "--progress", "rawjson", dir), 6)
		check(op.run("build", "-t", tag, "--progress", "rawjson",
			"--keep-run-output", dir), 0)
		check(op.run("build", "-t", tag, "--progress", "rawjson", "--no-cache", dir), 6)
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("quiet precedence success and failure", func(t *testing.T) {
		successDir := buildOutputRunContext(t, h, op, "basic", "s03")
		quiet := op.run("build", "-t", "output:quiet", "--quiet",
			"--progress", "rawjson", "--keep-run-output", successDir)
		requireQuickstartExit(t, quiet, "quiet build")
		image := buildOutputImage(t, op, "output:quiet")
		if quiet.stdout != "built "+image.Identity+"\n" || quiet.stderr != "" {
			t.Fatalf("quiet stdout=%q stderr=%q", quiet.stdout, quiet.stderr)
		}
		requireBuildOutputSecretRedacted(t, "quiet stdout", quiet.stdout)

		failureDir := buildOutputRunContext(t, h, op, "failure", "s04")
		raw := op.run("build", "-t", "output:fail-json", "--progress", "rawjson", failureDir)
		if raw.exit == 0 {
			t.Fatal("rawjson failing build succeeded")
		}
		requireBuildOutputSecretRedacted(t, "rawjson failure", raw.stdout+raw.stderr)
		records := decodeBuildProgressOutput(t, raw.stdout)
		logs := make([]buildProgressRecord, 0)
		for _, record := range records {
			if record.Type == "log" {
				logs = append(logs, record)
			}
			if record.Type == "result" {
				t.Fatalf("rawjson failure emitted result: %+v", record)
			}
		}
		if len(logs) != 4 {
			t.Fatalf("rawjson failure logs = %+v", logs)
		}
		stderrLogs := make([]string, 0)
		for _, record := range logs {
			if record.Step != 3 || record.Total != 3 || record.Data == "" ||
				strings.ContainsAny(record.Data, "\x1b\r\x07") {
				t.Fatalf("rawjson failure log = %+v", record)
			}
			if record.Stream == "stderr" {
				stderrLogs = append(stderrLogs, record.Data)
			}
		}
		if len(stderrLogs) != 3 || !strings.HasPrefix(stderrLogs[0], "fail-stderr-***") ||
			!strings.Contains(stderrLogs[1], "fail-ansi-red") ||
			!strings.HasPrefix(stderrLogs[2], "fail-long-") ||
			len(stderrLogs[2]) != 4096 {
			t.Fatalf("rawjson failure stderr lines = %q", stderrLogs)
		}
		if !strings.Contains(raw.stderr, "exited with status 7") ||
			!strings.Contains(raw.stderr, "fail-stderr-***") ||
			strings.Contains(raw.stderr, "\x1b") || len(raw.stderr) > 4500 {
			t.Fatalf("rawjson failure stderr = %q", raw.stderr)
		}
		requireNoBuildOutputImage(t, op, "output:fail-json")

		quietFail := op.run("build", "-t", "output:quiet-fail", "--quiet",
			"--progress", "rawjson", "--keep-run-output", failureDir)
		if quietFail.exit == 0 || quietFail.stdout != "" {
			t.Fatalf("quiet failure exit=%d stdout=%q", quietFail.exit, quietFail.stdout)
		}
		if !strings.Contains(quietFail.stderr, "exited with status 7") ||
			!strings.Contains(quietFail.stderr, "fail-stderr-***") ||
			!strings.Contains(quietFail.stderr, "fail-ansi-red") ||
			strings.Contains(quietFail.stderr, "\x1b") ||
			strings.ContainsAny(quietFail.stderr, "\x07") ||
			len(quietFail.stderr) > 4500 {
			t.Fatalf("quiet failure stderr = %q", quietFail.stderr)
		}
		requireBuildOutputSecretRedacted(t, "quiet failure", quietFail.stderr)
		requireNoBuildOutputImage(t, op, "output:quiet-fail")
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("tty auto clears and tty failure retains bounded tail", func(t *testing.T) {
		autoDir := buildOutputRunContext(t, h, op, "tail", "s05")
		tag := "output:auto"
		live := startBuildOutputTTYProcess(ctx, t, op, "build", "-t", tag, autoDir)
		live.waitForOutput(t, "tail-line-12", 30*time.Second)
		select {
		case <-live.done:
			t.Fatal("auto build exited before the terminal tail could be observed live")
		default:
		}
		if !strings.Contains(live.stdout.String(), "\x1b[") ||
			!strings.Contains(live.stdout.String(), "\x1b[J") {
			t.Fatalf("auto terminal output has no dynamic clearing:\n%q", live.stdout.String())
		}
		result := live.wait(t, 2*time.Minute)
		requireQuickstartExit(t, result, "auto tty build")
		image := buildOutputImage(t, op, tag)
		requireTTYSuccess(t, result.stdout, "tail", image.Identity)
		requireNoBuildOutputResidue(ctx, t, h, env, op)

		failDir := buildOutputRunContext(t, h, op, "tailfail", "s06")
		process := startBuildOutputTTYProcess(ctx, t, op, "build", "-t", "output:tty-fail",
			"--progress", "tty", failDir)
		failed := process.wait(t, 2*time.Minute)
		if failed.exit == 0 {
			t.Fatal("tty failing build succeeded")
		}
		requireTTYFailure(t, failed.stdout, "tailfail")
		requireBuildOutputSecretRedacted(t, "tty failure", failed.stdout)
		requireNoBuildOutputImage(t, op, "output:tty-fail")
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("tty keep-run-output retains scrollback without persistence", func(t *testing.T) {
		dir := buildOutputRunContext(t, h, op, "tail", "s07")
		tag := "output:keep"
		process := startBuildOutputTTYProcess(ctx, t, op, "build", "-t", tag,
			"--progress", "tty", "--keep-run-output", dir)
		result := process.wait(t, 2*time.Minute)
		requireQuickstartExit(t, result, "tty keep build")
		if strings.Contains(result.stdout, "\x1b[J") ||
			!strings.Contains(result.stdout, "entrypoint.sh tail (success)") {
			t.Fatalf("keep output cleared scrollback:\n%q", result.stdout)
		}
		for line := 1; line <= 12; line++ {
			if !strings.Contains(result.stdout, fmt.Sprintf("tail-line-%d\r\n", line)) {
				t.Fatalf("keep output missing scrollback line %d:\n%s", line, result.stdout)
			}
		}
		image := buildOutputImage(t, op, tag)
		if !strings.Contains(result.stdout, "built "+image.Identity) {
			t.Fatalf("keep output missing built identity:\n%s", result.stdout)
		}

		failDir := buildOutputRunContext(t, h, op, "tailfail", "s08")
		failProcess := startBuildOutputTTYProcess(ctx, t, op, "build", "-t", "output:keep-fail",
			"--progress", "tty", "--keep-run-output", failDir)
		failed := failProcess.wait(t, 2*time.Minute)
		if failed.exit == 0 || strings.Contains(failed.stdout, "\x1b[J") {
			t.Fatalf("keep failure exit=%d output:\n%q", failed.exit, failed.stdout)
		}
		for line := 1; line <= 10; line++ {
			if !strings.Contains(failed.stdout, fmt.Sprintf("tail-line-%d\r\n", line)) {
				t.Fatalf("keep failure missing scrollback line %d:\n%s", line, failed.stdout)
			}
		}
		if !strings.Contains(failed.stdout, "tail-failure-detail-***") {
			t.Fatalf("keep failure missing redacted detail:\n%s", failed.stdout)
		}
		requireBuildOutputSecretRedacted(t, "keep failure", failed.stdout)
		requireNoBuildOutputImage(t, op, "output:keep-fail")
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("cancellation and closed stdout clean up", func(t *testing.T) {
		dir := buildOutputRunContext(t, h, op, "chatter", "s09")
		tag := "output:interrupt"
		process := startBuildOutputProcess(ctx, t, op, "build", "-t", tag,
			"--progress", "plain", dir)
		process.waitForOutput(t, "live-ready", 30*time.Second)
		mustOK(t, process.command.Process.Signal(os.Interrupt), "interrupting build")
		cancelled := process.wait(t, 30*time.Second)
		if cancelled.exit == 0 || !strings.Contains(cancelled.stdout, "live-ready") ||
			!strings.Contains(cancelled.stderr, "canceled") {
			t.Fatalf("cancelled exit=%d stdout=%q stderr=%q",
				cancelled.exit, cancelled.stdout, cancelled.stderr)
		}
		requireNoBuildOutputImage(t, op, tag)
		requireNoBuildOutputResidue(ctx, t, h, env, op)

		closedTag := "output:closed-stdout"
		closed, closeStdout := startBuildOutputClosedStdout(ctx, t, op, "build", "-t", closedTag,
			"--progress", "plain", dir)
		closed.waitForOutput(t, "live-ready", 30*time.Second)
		closeStdout()
		closedResult := closed.wait(t, 30*time.Second)
		if closedResult.exit == 0 ||
			!strings.Contains(closedResult.stderr, "writing build progress") ||
			!strings.Contains(strings.ToLower(closedResult.stderr), "broken pipe") {
			t.Fatalf("closed stdout exit=%d stderr=%q",
				closedResult.exit, closedResult.stderr)
		}
		requireNoBuildOutputImage(t, op, closedTag)
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("helper disconnect reports error and reconciles residue", func(t *testing.T) {
		dir := buildOutputRunContext(t, h, op, "chatter", "s09")
		leasesBefore, membershipsBefore, _ := helperMembershipTotals(t)
		tag := "output:disconnect"
		process := startBuildOutputProcess(ctx, t, op, "build", "-t", tag,
			"--progress", "plain", dir)
		process.waitForOutput(t, "live-ready", 30*time.Second)
		builds := decodeCapabilityState[state.BuildsFile](t,
			filepath.Join(op.dataDir, state.BuildsName))
		if len(builds.Builds) != 1 {
			t.Fatalf("active operator build = %+v", builds.Builds)
		}
		record := builds.Builds[0]
		stopHelperForDisconnect(t, h)
		result := process.wait(t, 30*time.Second)
		if result.exit == 0 || !strings.Contains(result.stdout, "live-ready") ||
			!strings.Contains(result.stderr, "helper is unavailable") {
			t.Fatalf("disconnect exit=%d stdout=%q stderr=%q",
				result.exit, result.stdout, result.stderr)
		}
		mustOK(t, h.startHelper(), "restarting helper after disconnect")
		leasesAfter, membershipsAfter, membershipNames := helperMembershipTotals(t)
		if leasesAfter != leasesBefore || membershipsAfter != membershipsBefore {
			t.Fatalf("helper disconnect residue leases %d->%d memberships %d->%d",
				leasesBefore, leasesAfter, membershipsBefore, membershipsAfter)
		}
		for _, entry := range membershipNames {
			if strings.HasSuffix(entry, "="+record.ID) {
				t.Fatalf("helper disconnect retained membership %s", entry)
			}
		}
		ownership, err := helperState(t).LoadOwnership()
		mustOK(t, err, "loading helper ownership after disconnect")
		for _, owned := range ownership.Records {
			if owned.Kind == "membership" &&
				strings.HasSuffix(owned.Name, "/"+record.JailName) {
				t.Fatalf("helper disconnect retained membership ownership %+v", owned)
			}
		}
		ps := op.run("ps", "-a")
		requireQuickstartExit(t, ps, "reconciling after helper disconnect")
		if strings.Contains(ps.stdout, "hp-build-") {
			t.Fatalf("helper disconnect left build jail in ps:\n%s", ps.stdout)
		}
		requireNoBuildOutputImage(t, op, tag)
		requireNoBuildOutputResidue(ctx, t, h, env, op)
	})

	t.Run("no persisted output or residue", func(t *testing.T) {
		requireNoBuildOutputResidue(ctx, t, h, env, op)
		requireNoBuildOutputPersistence(t, op.dataDir, buildOutputPersistenceMarkers)
		helperMarkers := append(append([]string(nil), buildOutputPersistenceMarkers...),
			buildOutputSecret)
		requireNoBuildOutputPersistence(t, helperStateDir, helperMarkers)
		entries, err := os.ReadDir(filepath.Join(op.dataDir, "logs"))
		if err == nil && len(entries) != 0 {
			t.Fatalf("build left log files: %v", entries)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading operator log directory: %v", err)
		}
		audit := loadAuditRecords(t, filepath.Join(helperStateDir, helper.DefaultAuditLogName))
		requireHelperAudit(t, audit, "build.run", op.uid)
		network := requireNetworkStateRecord(t, "harry")
		if len(network.Memberships) != 0 {
			t.Fatalf("default build network retains memberships: %+v", network.Memberships)
		}
		if count := networkLeaseCount(t, network.ID, ""); count != 0 {
			t.Fatalf("default build network retains %d leases", count)
		}
		requireNoNetworkJournalOrTempResidue(t)
		if resolverErr == nil {
			resolverAfter, err := os.ReadFile("/etc/resolv.conf")
			if err != nil || string(resolverAfter) != string(resolverBefore) {
				t.Fatalf("host resolver changed after builds (err=%v)", err)
			}
		}
	})
}
