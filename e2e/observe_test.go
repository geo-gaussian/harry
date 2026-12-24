//go:build freebsd

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/observe"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type observeProcess struct {
	command *exec.Cmd
	stdout  *lockedBuffer
	stderr  *lockedBuffer
	done    chan struct{}
	result  quickstartResult
	waitErr error
}

func startObserveCLI(ctx context.Context, t *testing.T, cli, config string, args ...string) *observeProcess {
	t.Helper()
	full := append([]string{"--config", config}, args...)
	process := &observeProcess{
		command: exec.CommandContext(ctx, cli, full...),
		stdout:  &lockedBuffer{},
		stderr:  &lockedBuffer{},
		done:    make(chan struct{}),
	}
	process.command.Stdout = process.stdout
	process.command.Stderr = process.stderr
	if err := process.command.Start(); err != nil {
		t.Fatalf("starting %s %v: %v", cli, full, err)
	}
	go func() {
		err := process.command.Wait()
		process.result = quickstartResult{
			stdout: process.stdout.String(),
			stderr: process.stderr.String(),
		}
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				process.result.exit = exitErr.ExitCode()
			} else {
				process.waitErr = err
			}
		}
		close(process.done)
	}()
	t.Cleanup(func() {
		select {
		case <-process.done:
		default:
			_ = process.command.Process.Kill()
			<-process.done
		}
	})
	return process
}

func (p *observeProcess) waitForOutput(t *testing.T, needle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strings.Contains(p.stdout.String(), needle) {
			return
		}
		select {
		case <-p.done:
			if p.waitErr != nil {
				t.Fatalf("waiting for %q: %v", needle, p.waitErr)
			}
			t.Fatalf("process exited before output %q\nstdout:\n%s\nstderr:\n%s",
				needle, p.result.stdout, p.result.stderr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("output %q did not appear\nstdout:\n%s\nstderr:\n%s",
				needle, p.stdout.String(), p.stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (p *observeProcess) wait(t *testing.T, timeout time.Duration) quickstartResult {
	t.Helper()
	select {
	case <-p.done:
		if p.waitErr != nil {
			t.Fatalf("waiting for command: %v", p.waitErr)
		}
		return p.result
	case <-time.After(timeout):
		_ = p.command.Process.Kill()
		t.Fatalf("command did not exit within %s\nstdout:\n%s\nstderr:\n%s",
			timeout, p.stdout.String(), p.stderr.String())
		return quickstartResult{}
	}
}

func requireObserveOrder(t *testing.T, output string, parts ...string) {
	t.Helper()
	previous := -1
	for _, part := range parts {
		index := strings.Index(output, part)
		if index < 0 {
			t.Fatalf("output missing %q:\n%s", part, output)
		}
		if index < previous {
			t.Fatalf("output has %q out of order:\n%s", part, output)
		}
		previous = index
	}
}

func waitForObserveFile(t *testing.T, path, needle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not contain %q: %v", path, needle, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func observeJailRecord(id, name, logPath string) jail.Jail {
	return jail.Jail{
		ID: id, Name: name, State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo, LogPath: logPath,
	}
}

func encodeObserveEvents(t *testing.T, events ...state.Event) []byte {
	t.Helper()
	var output bytes.Buffer
	for _, event := range events {
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("encoding event: %v", err)
		}
		output.Write(data)
		output.WriteByte('\n')
	}
	return output.Bytes()
}

// TestObservabilityLiveFlow runs a real jail writing stdout and stderr, then
// exercises logs, stats, events, system df and system info through the CLI.
func TestObservabilityLiveFlow(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 29, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	info := runQuickstartCLI(ctx, t, cli, env.config, "system", "info", "--format", "json")
	requireQuickstartExit(t, info, "system info")
	var hostInfo observe.HostInfo
	if err := json.Unmarshal([]byte(info.stdout), &hostInfo); err != nil {
		t.Fatalf("decoding system info JSON: %v\n%s", err, info.stdout)
	}
	if hostInfo.Release.Status != observe.StatusAvailable || hostInfo.Architecture.Status != observe.StatusAvailable ||
		hostInfo.MemoryTotal.Status != observe.StatusAvailable || hostInfo.ZFS.Status != observe.StatusAvailable ||
		hostInfo.Jails.Status != observe.StatusAvailable || hostInfo.Runtime.Value != "direct CLI (no daemon)" {
		t.Fatalf("system info = %+v", hostInfo)
	}
	for name, value := range map[string]observe.InfoValue{
		"cpu_model": hostInfo.CPUModel, "cpu_count": hostInfo.CPUCount, "pf": hostInfo.PF, "rctl": hostInfo.RCTL,
	} {
		if value.Status != observe.StatusAvailable && (value.Status != observe.StatusUnavailable || value.Value != observe.Unavailable) {
			t.Errorf("optional info %s = %+v", name, value)
		}
	}
	infoAlias := runQuickstartCLI(ctx, t, cli, env.config, "info")
	requireQuickstartExit(t, infoAlias, "info shorthand")
	requireQuickstartOutput(t, infoAlias.stdout, "direct CLI (no daemon)", "memory_total")

	script := `echo out-1; sleep 1; echo err-1 >&2; while [ ! -f /release ]; do sleep 1; done; echo live-out; sleep 1; echo live-in >&2; sleep 300`
	run := runQuickstartCLI(ctx, t, cli, env.config, "run", "-d", "--name", "obs-jail",
		"freebsd:14.5-RELEASE", "/bin/sh", "-c", script)
	requireQuickstartExit(t, run, "run observable jail")
	id := strings.TrimSpace(run.stdout)
	if !quickstartJailID.MatchString(id) {
		t.Fatalf("run printed %q, want a jail id", run.stdout)
	}
	waitForJail(ctx, t, jail.New(h.host), "obs-jail")
	record := lifecycleRecord(t, ctx, env, id)
	if record.LogPath == "" {
		t.Fatal("run did not record a jail log path")
	}
	waitForObserveFile(t, record.LogPath, "err-1", 15*time.Second)

	logs := runQuickstartCLI(ctx, t, cli, env.config, "logs", "obs-jail")
	requireQuickstartExit(t, logs, "logs")
	requireObserveOrder(t, logs.stdout, "out-1", "err-1")

	tail := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--tail", "1", "obs-jail")
	requireQuickstartExit(t, tail, "logs --tail")
	if tail.stdout != "err-1\n" {
		t.Fatalf("logs --tail 1 = %q", tail.stdout)
	}
	stamped := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--timestamps", "--details", "obs-jail")
	requireQuickstartExit(t, stamped, "logs --timestamps --details")
	requireQuickstartOutput(t, stamped.stdout, "[combined] out-1", "[combined] err-1")
	firstLine := strings.SplitN(stamped.stdout, "\n", 2)[0]
	firstField := strings.Fields(firstLine)[0]
	if _, err := time.Parse(time.RFC3339Nano, firstField); err != nil {
		t.Fatalf("log timestamp %q is not RFC3339: %v", firstField, err)
	}
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if filtered := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--since", future, "obs-jail"); filtered.exit != 0 || filtered.stdout != "" {
		t.Fatalf("logs --since future exit=%d stdout=%q stderr=%q", filtered.exit, filtered.stdout, filtered.stderr)
	}
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if filtered := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--until", past, "obs-jail"); filtered.exit != 0 || filtered.stdout != "" {
		t.Fatalf("logs --until past exit=%d stdout=%q stderr=%q", filtered.exit, filtered.stdout, filtered.stderr)
	}

	follow := startObserveCLI(ctx, t, cli, env.config, "logs", "--follow", "--timestamps", "--details", "obs-jail")
	follow.waitForOutput(t, "[combined] err-1", 10*time.Second)
	release := runQuickstartCLI(ctx, t, cli, env.config, "exec", "obs-jail", "/bin/sh", "-c", "touch /release")
	requireQuickstartExit(t, release, "release jail log script")
	follow.waitForOutput(t, "[combined] live-in", 15*time.Second)

	stream := startObserveCLI(ctx, t, cli, env.config, "stats", "--no-stream", "--format", "json")
	noStream := stream.wait(t, 30*time.Second)
	requireQuickstartExit(t, noStream, "stats --no-stream")
	var records []observe.StatsRecord
	if err := json.Unmarshal([]byte(noStream.stdout), &records); err != nil {
		t.Fatalf("decoding stats JSON: %v\n%s", err, noStream.stdout)
	}
	if len(records) != 1 || records[0].ID != id || records[0].Name != "obs-jail" || records[0].State != "running" {
		t.Fatalf("running stats = %+v", records)
	}
	if records[0].CPU.Usage == observe.Unavailable || records[0].Memory.Usage == observe.Unavailable ||
		records[0].Processes.Usage == observe.Unavailable {
		t.Errorf("running stats usage = %+v", records[0])
	}
	tableStats := runQuickstartCLI(ctx, t, cli, env.config, "stats", "--no-stream", "obs-jail")
	requireQuickstartExit(t, tableStats, "stats table")
	requireQuickstartOutput(t, tableStats.stdout, "ID", "obs-jail", "running")

	df := runQuickstartCLI(ctx, t, cli, env.config, "system", "df", "--verbose")
	requireQuickstartExit(t, df, "system df --verbose")
	requireQuickstartOutput(t, df.stdout, "SECTION", "freebsd:14.5-RELEASE", "obs-jail", "available")
	dfJSON := runQuickstartCLI(ctx, t, cli, env.config, "system", "df", "--format", "json")
	requireQuickstartExit(t, dfJSON, "system df JSON")
	var usage observe.DiskUsage
	if err := json.Unmarshal([]byte(dfJSON.stdout), &usage); err != nil {
		t.Fatalf("decoding system df JSON: %v\n%s", err, dfJSON.stdout)
	}
	if usage.Images.Status != observe.StatusAvailable || len(usage.Images.Items) == 0 ||
		usage.Jails.Status != observe.StatusAvailable || len(usage.Jails.Items) != 1 ||
		usage.Jails.Items[0].Name != "obs-jail" || usage.Jails.Items[0].Status != observe.StatusAvailable {
		t.Fatalf("system df = %+v", usage)
	}

	liveStats := startObserveCLI(ctx, t, cli, env.config, "stats", "obs-jail")
	liveStats.waitForOutput(t, "obs-jail", 10*time.Second)
	if err := liveStats.command.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupting live stats: %v", err)
	}
	interrupted := liveStats.wait(t, 10*time.Second)
	if interrupted.exit != 0 {
		t.Fatalf("interrupted stats exit=%d stderr=%q", interrupted.exit, interrupted.stderr)
	}

	stop := runQuickstartCLI(ctx, t, cli, env.config, "stop", "obs-jail")
	requireQuickstartExit(t, stop, "stop observable jail")
	afterStop := runQuickstartCLI(ctx, t, cli, env.config, "logs", "obs-jail")
	requireQuickstartExit(t, afterStop, "logs after stop")
	requireObserveOrder(t, afterStop.stdout, "out-1", "err-1", "live-out", "live-in")
	stoppedStats := runQuickstartCLI(ctx, t, cli, env.config, "stats", "--no-stream", "--all", "--format", "json")
	requireQuickstartExit(t, stoppedStats, "stats --all after stop")
	records = nil
	if err := json.Unmarshal([]byte(stoppedStats.stdout), &records); err != nil {
		t.Fatalf("decoding stopped stats JSON: %v\n%s", err, stoppedStats.stdout)
	}
	if len(records) != 1 || records[0].State != "stopped" || records[0].CPU.Usage != observe.Unavailable ||
		records[0].Memory.Usage != observe.Unavailable || records[0].Processes.Usage != observe.Unavailable {
		t.Fatalf("stopped stats = %+v", records)
	}
	select {
	case <-follow.done:
		t.Fatal("logs --follow exited before jail removal")
	default:
	}

	rm := runQuickstartCLI(ctx, t, cli, env.config, "rm", "obs-jail")
	requireQuickstartExit(t, rm, "rm observable jail")
	followResult := follow.wait(t, 10*time.Second)
	if followResult.exit != 0 {
		t.Fatalf("logs --follow exit=%d stderr=%q", followResult.exit, followResult.stderr)
	}
	requireObserveOrder(t, followResult.stdout, "[combined] out-1", "[combined] err-1",
		"[combined] live-out", "[combined] live-in")
	if _, err := os.Stat(record.LogPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("log file %s remains after rm (err=%v)", record.LogPath, err)
	}
	missingLogs := runQuickstartCLI(ctx, t, cli, env.config, "logs", "obs-jail")
	if missingLogs.exit == 0 || !strings.Contains(missingLogs.stderr, "jail not found") {
		t.Fatalf("logs after rm exit=%d stderr=%q", missingLogs.exit, missingLogs.stderr)
	}

	events := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--filter", "subject="+id, "--format", "json")
	requireQuickstartExit(t, events, "system events")
	var observed []state.Event
	if err := json.Unmarshal([]byte(events.stdout), &observed); err != nil {
		t.Fatalf("decoding events JSON: %v\n%s", err, events.stdout)
	}
	expected := make([]string, 0)
	for _, event := range loadFailureEvents(t, env.dataDir) {
		if event.Subject == id {
			expected = append(expected, event.Action)
		}
	}
	actual := make([]string, 0, len(observed))
	for _, event := range observed {
		actual = append(actual, event.Action)
	}
	if strings.Join(actual, ",") != strings.Join(expected, ",") || len(actual) == 0 {
		t.Fatalf("filtered events = %v, want %v", actual, expected)
	}
	eventsAlias := runQuickstartCLI(ctx, t, cli, env.config, "events", "--filter", "action=jail.rm,subject="+id)
	requireQuickstartExit(t, eventsAlias, "events shorthand")
	requireQuickstartOutput(t, eventsAlias.stdout, "jail.rm", id)
	if strings.Contains(eventsAlias.stdout, "jail.start") {
		t.Fatalf("events filter returned unrelated action:\n%s", eventsAlias.stdout)
	}
	processes := runHostCommand(ctx, t, h, "/bin/ps", "-ax", "-o", "pid=,command=")
	for _, line := range strings.Split(processes, "\n") {
		if strings.Contains(line, "harry-potter") && (strings.Contains(line, " logs") || strings.Contains(line, " stats")) {
			t.Fatalf("observability process remained after exit: %s", line)
		}
	}
}

// TestObservabilityFilteredDataAndErrors covers timestamped log filters,
// missing/truncated/malformed data and deterministic event filters.
func TestObservabilityFilteredDataAndErrors(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 30, false, false, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	logDir := filepath.Join(env.dataDir, "logs")
	store := state.New(env.dataDir)

	logPaths := map[string]string{}
	records := make([]jail.Jail, 0, 4)
	for index, name := range []string{"logs-empty", "logs-bad", "logs-trunc", "logs-filter"} {
		id := fmt.Sprintf("a00000000%d", index+1)
		path, err := state.LogPath(logDir, id)
		if err != nil {
			t.Fatalf("building log path: %v", err)
		}
		logPaths[name] = path
		records = append(records, observeJailRecord(id, name, path))
	}
	if err := store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: records}); err != nil {
		t.Fatalf("saving observability jails: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPaths["logs-bad"]), 0o700); err != nil {
		t.Fatalf("creating log directory: %v", err)
	}
	if err := os.WriteFile(logPaths["logs-bad"], []byte("2026-01-02T03:04:05Z\tbogus\tmessage\n"), 0o600); err != nil {
		t.Fatalf("writing malformed log: %v", err)
	}
	if err := os.WriteFile(logPaths["logs-trunc"], []byte("partial line"), 0o600); err != nil {
		t.Fatalf("writing truncated log: %v", err)
	}
	early := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	late := early.Add(time.Minute)
	filteredLog := jail.FormatLogLine(early, "stdout", "early-out") + "\n" +
		jail.FormatLogLine(late, "stderr", "late-err") + "\n"
	if err := os.WriteFile(logPaths["logs-filter"], []byte(filteredLog), 0o600); err != nil {
		t.Fatalf("writing timestamped log: %v", err)
	}

	empty := runQuickstartCLI(ctx, t, cli, env.config, "logs", "logs-empty")
	if empty.exit != 0 || empty.stdout != "" {
		t.Fatalf("empty logs exit=%d stdout=%q stderr=%q", empty.exit, empty.stdout, empty.stderr)
	}
	missing := runQuickstartCLI(ctx, t, cli, env.config, "logs", "missing")
	if missing.exit == 0 || !strings.Contains(missing.stderr, "jail not found") {
		t.Fatalf("missing logs exit=%d stderr=%q", missing.exit, missing.stderr)
	}
	bad := runQuickstartCLI(ctx, t, cli, env.config, "logs", "logs-bad")
	if bad.exit == 0 || !strings.Contains(bad.stderr, "malformed log") {
		t.Fatalf("malformed logs exit=%d stderr=%q", bad.exit, bad.stderr)
	}
	truncatedLog := runQuickstartCLI(ctx, t, cli, env.config, "logs", "logs-trunc")
	if truncatedLog.exit == 0 || !strings.Contains(truncatedLog.stderr, "truncated") {
		t.Fatalf("truncated logs exit=%d stderr=%q", truncatedLog.exit, truncatedLog.stderr)
	}
	details := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--details", "logs-filter")
	requireQuickstartExit(t, details, "logs --details")
	requireQuickstartOutput(t, details.stdout, "[stdout] early-out", "[stderr] late-err")
	since := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--since", "2026-01-02T03:05:00Z", "logs-filter")
	requireQuickstartExit(t, since, "logs --since")
	if since.stdout != "late-err\n" {
		t.Fatalf("logs --since = %q", since.stdout)
	}
	until := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--until", "2026-01-02T03:04:30Z", "logs-filter")
	requireQuickstartExit(t, until, "logs --until")
	if until.stdout != "early-out\n" {
		t.Fatalf("logs --until = %q", until.stdout)
	}
	invalidTail := runQuickstartCLI(ctx, t, cli, env.config, "logs", "--tail=-1", "logs-filter")
	if invalidTail.exit == 0 || !strings.Contains(invalidTail.stderr, "invalid tail") {
		t.Fatalf("invalid tail exit=%d stderr=%q", invalidTail.exit, invalidTail.stderr)
	}
	reversed := runQuickstartCLI(ctx, t, cli, env.config, "logs",
		"--since", "2026-01-02T03:06:00Z", "--until", "2026-01-02T03:00:00Z", "logs-filter")
	if reversed.exit == 0 {
		t.Fatal("reversed log bounds succeeded")
	}

	missingStats := runQuickstartCLI(ctx, t, cli, env.config, "stats", "--no-stream", "missing")
	if missingStats.exit == 0 || !strings.Contains(missingStats.stderr, "jail not found") {
		t.Fatalf("missing stats exit=%d stderr=%q", missingStats.exit, missingStats.stderr)
	}

	events := []state.Event{
		{SchemaVersion: state.SchemaVersion, Timestamp: early, Action: "first.action", Subject: "one",
			Outcome: state.OutcomeSuccess, Detail: map[string]any{"step": 1}},
		{SchemaVersion: state.SchemaVersion, Timestamp: late, Action: "second.action", Subject: "two",
			Outcome: state.OutcomeWarning, Detail: map[string]any{"step": 2}},
	}
	eventsPath := filepath.Join(env.dataDir, state.EventsName)
	if err := os.WriteFile(eventsPath, encodeObserveEvents(t, events...), 0o600); err != nil {
		t.Fatalf("writing events: %v", err)
	}
	all := runQuickstartCLI(ctx, t, cli, env.config, "system", "events")
	requireQuickstartExit(t, all, "system events")
	requireObserveOrder(t, all.stdout, "first.action", "second.action")
	allJSON := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--format", "json")
	requireQuickstartExit(t, allJSON, "system events JSON")
	var decoded []state.Event
	if err := json.Unmarshal([]byte(allJSON.stdout), &decoded); err != nil {
		t.Fatalf("decoding events JSON: %v\n%s", err, allJSON.stdout)
	}
	if len(decoded) != 2 || decoded[0].Action != "first.action" || decoded[1].Action != "second.action" {
		t.Fatalf("events JSON = %+v", decoded)
	}
	template := runQuickstartCLI(ctx, t, cli, env.config, "events", "--format", "{{.action}}")
	requireQuickstartExit(t, template, "events template")
	if template.stdout != "first.action\nsecond.action\n" {
		t.Fatalf("events template = %q", template.stdout)
	}
	actionFilter := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--filter", "action=second.action")
	requireQuickstartExit(t, actionFilter, "events action filter")
	requireQuickstartOutput(t, actionFilter.stdout, "second.action", "warning")
	if strings.Contains(actionFilter.stdout, "first.action") {
		t.Fatalf("action filter included first event:\n%s", actionFilter.stdout)
	}
	outcomeFilter := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--filter", "outcome=success")
	requireQuickstartExit(t, outcomeFilter, "events outcome filter")
	if strings.Contains(outcomeFilter.stdout, "second.action") {
		t.Fatalf("outcome filter included second event:\n%s", outcomeFilter.stdout)
	}
	eventsSince := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--since", "2026-01-02T03:05:00Z")
	requireQuickstartExit(t, eventsSince, "events --since")
	if strings.Contains(eventsSince.stdout, "first.action") || !strings.Contains(eventsSince.stdout, "second.action") {
		t.Fatalf("events --since = %q", eventsSince.stdout)
	}
	eventsUntil := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--until", "2026-01-02T03:04:30Z")
	requireQuickstartExit(t, eventsUntil, "events --until")
	if strings.Contains(eventsUntil.stdout, "second.action") || !strings.Contains(eventsUntil.stdout, "first.action") {
		t.Fatalf("events --until = %q", eventsUntil.stdout)
	}
	if invalid := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--filter", "nope=1"); invalid.exit == 0 ||
		!strings.Contains(invalid.stderr, "unsupported event filter") {
		t.Fatalf("invalid event filter exit=%d stderr=%q", invalid.exit, invalid.stderr)
	}
	if invalid := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--since", "bad"); invalid.exit == 0 ||
		!strings.Contains(invalid.stderr, "invalid time bound") {
		t.Fatalf("invalid event bound exit=%d stderr=%q", invalid.exit, invalid.stderr)
	}

	malformed := append(encodeObserveEvents(t, events...), []byte("not-json\n")...)
	if err := os.WriteFile(eventsPath, malformed, 0o600); err != nil {
		t.Fatalf("writing malformed events: %v", err)
	}
	malformedResult := runQuickstartCLI(ctx, t, cli, env.config, "system", "events")
	if malformedResult.exit == 0 || !strings.Contains(malformedResult.stderr, "malformed event log") {
		t.Fatalf("malformed events exit=%d stderr=%q", malformedResult.exit, malformedResult.stderr)
	}
	requireObserveOrder(t, malformedResult.stdout, "first.action", "second.action")

	partial := append(encodeObserveEvents(t, events...), []byte(`{"schema_version":1,"timestamp":`)...)
	if err := os.WriteFile(eventsPath, partial, 0o600); err != nil {
		t.Fatalf("writing truncated events: %v", err)
	}
	partialResult := runQuickstartCLI(ctx, t, cli, env.config, "system", "events")
	if partialResult.exit == 0 || !strings.Contains(partialResult.stderr, "truncated trailing record") {
		t.Fatalf("truncated events exit=%d stderr=%q", partialResult.exit, partialResult.stderr)
	}
	requireObserveOrder(t, partialResult.stdout, "first.action", "second.action")

	if err := os.Remove(eventsPath); err != nil {
		t.Fatalf("removing events for empty read: %v", err)
	}
	noEvents := runQuickstartCLI(ctx, t, cli, env.config, "events")
	if noEvents.exit != 0 || strings.Contains(noEvents.stdout, "first.action") {
		t.Fatalf("missing events exit=%d stdout=%q stderr=%q", noEvents.exit, noEvents.stdout, noEvents.stderr)
	}
}

// TestObservabilityHostQueryFailures runs the CLI inside a chroot without host
// tools or datasets so unavailable markers and non-zero primary-query failures
// are verified end to end.
func TestObservabilityHostQueryFailures(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := testContext(t)
	defer cancel()
	cli := quickstartCLIPath(t)
	root := t.TempDir()
	if err := copyFile(cli, filepath.Join(root, "hp")); err != nil {
		t.Fatalf("copying CLI into chroot: %v", err)
	}
	config := "data_dir: /data\nlog_dir: /logs\nzfs:\n  enabled: true\n  pool: hp-missing\n  dataset: hp-missing/azkaban\n"
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatalf("writing chroot config: %v", err)
	}
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("creating chroot state directory: %v", err)
	}
	store := state.New(dataDir)
	ghost := jail.Jail{
		ID: "bbbbbbbbbb", Name: "ghost", State: jail.StateRunning, JID: 42,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo, Dataset: "hp-missing/jails/bbbbbbbbbb",
	}
	if err := store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{ghost}}); err != nil {
		t.Fatalf("saving chroot jail state: %v", err)
	}
	volume := jail.Volume{
		ID: "aaaaaaaaa1", Name: "ghostvol", Driver: "local", Scope: "local",
		Dataset: "hp-missing/volumes/aaaaaaaaa1", Mountpoint: "/hp-missing/volumes/aaaaaaaaa1",
	}
	if err := store.SaveVolumes(ctx, state.VolumesFile{SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{volume}}); err != nil {
		t.Fatalf("saving chroot volume state: %v", err)
	}
	runChroot := func(args ...string) quickstartResult {
		t.Helper()
		full := append([]string{root, "/hp", "--config", "/config.yaml"}, args...)
		result, err := h.host.Run(ctx, "/usr/sbin/chroot", full...)
		if err != nil {
			t.Fatalf("chroot %v: %v", args, err)
		}
		return quickstartResult{stdout: string(result.Stdout), stderr: string(result.Stderr), exit: result.ExitCode}
	}

	info := runChroot("system", "info", "--format", "json")
	if info.exit == 0 || !strings.Contains(info.stderr, "host information unavailable") {
		t.Fatalf("chroot system info exit=%d stderr=%q", info.exit, info.stderr)
	}
	var hostInfo observe.HostInfo
	if err := json.Unmarshal([]byte(info.stdout), &hostInfo); err != nil {
		t.Fatalf("decoding failed system info JSON: %v\n%s", err, info.stdout)
	}
	for name, value := range map[string]observe.InfoValue{
		"release": hostInfo.Release, "architecture": hostInfo.Architecture,
		"cpu_model": hostInfo.CPUModel, "cpu_count": hostInfo.CPUCount, "memory_total": hostInfo.MemoryTotal,
		"zfs": hostInfo.ZFS, "jails": hostInfo.Jails, "pf": hostInfo.PF, "rctl": hostInfo.RCTL,
	} {
		if value.Status != observe.StatusUnavailable || value.Value != observe.Unavailable {
			t.Errorf("chroot system info %s = %+v", name, value)
		}
	}
	if hostInfo.Runtime.Status != observe.StatusAvailable || hostInfo.Version.Status != observe.StatusAvailable {
		t.Errorf("chroot system info runtime/version = %+v/%+v", hostInfo.Runtime, hostInfo.Version)
	}

	df := runChroot("system", "df", "--format", "json")
	if df.exit == 0 || df.stderr == "" {
		t.Fatalf("chroot system df exit=%d stderr=%q", df.exit, df.stderr)
	}
	var usage observe.DiskUsage
	if err := json.Unmarshal([]byte(df.stdout), &usage); err != nil {
		t.Fatalf("decoding failed system df JSON: %v\n%s", err, df.stdout)
	}
	if usage.Jails.Status != observe.StatusUnavailable || len(usage.Jails.Items) != 1 ||
		usage.Jails.Items[0].Name != "ghost" || usage.Jails.Items[0].Status != observe.StatusUnavailable ||
		usage.Volumes.Status != observe.StatusUnavailable || len(usage.Volumes.Items) != 1 ||
		usage.Volumes.Items[0].Name != "ghostvol" || usage.Volumes.Items[0].Status != observe.StatusUnavailable {
		t.Fatalf("chroot system df = %+v", usage)
	}

	stats := runChroot("stats", "--no-stream", "--format", "json", "ghost")
	requireQuickstartExit(t, stats, "chroot stats")
	var records []observe.StatsRecord
	if err := json.Unmarshal([]byte(stats.stdout), &records); err != nil {
		t.Fatalf("decoding chroot stats JSON: %v\n%s", err, stats.stdout)
	}
	if len(records) != 1 || records[0].ID != ghost.ID || records[0].Name != ghost.Name ||
		records[0].State != "running" || records[0].CPU.Usage != observe.Unavailable ||
		records[0].Memory.Usage != observe.Unavailable || records[0].Processes.Usage != observe.Unavailable {
		t.Fatalf("chroot stats = %+v", records)
	}
}
