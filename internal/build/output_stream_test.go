// cspell:ignore zqwxyz topsecret mfailed
package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

func TestRunOutputStreamsSanitizedBoundedLines(t *testing.T) {
	var emitted []ProgressEvent
	output := newRunOutput(2, 4, map[string]string{"SECRET": "s3cr3t", "SHORT": "zz", "EMPTY": ""},
		func(event ProgressEvent) error {
			emitted = append(emitted, event)
			return nil
		})
	stdout, stderr := output.stdoutWriter(), output.stderrWriter()
	for _, chunk := range []string{"line \x1b[31ms3c", "r3t\x07\r\nnext\t"} {
		if n, err := stdout.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("stdout write = %d, %v", n, err)
		}
	}
	long := strings.Repeat("a", 4092) + "é" + "zqwxyz"
	if _, err := stderr.Write([]byte(long + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := stderr.Write([]byte("tail")); err != nil {
		t.Fatal(err)
	}
	if err := output.finish(); err != nil {
		t.Fatal(err)
	}
	if err := output.finish(); err != nil {
		t.Fatalf("second finish = %v", err)
	}
	if len(emitted) != 4 {
		t.Fatalf("emitted %d events: %+v", len(emitted), emitted)
	}
	first := emitted[0]
	if first.Type != ProgressTypeLog || first.Step != 2 || first.Total != 4 ||
		first.Stream != ProgressStreamStdout || first.Data != "line  *** " || first.Truncated {
		t.Errorf("first event = %+v", first)
	}
	if emitted[2].Data != "next " || emitted[2].Stream != ProgressStreamStdout {
		t.Errorf("second stdout event = %+v", emitted[2])
	}
	truncated := emitted[1]
	if truncated.Stream != ProgressStreamStderr || !truncated.Truncated ||
		len(truncated.Data) > maxRunLineBytes || !utf8.ValidString(truncated.Data) ||
		!strings.HasSuffix(truncated.Data, "...") {
		t.Errorf("truncated event = len %d %+v", len(truncated.Data), truncated)
	}
	if emitted[3].Data != "tail" || emitted[3].Stream != ProgressStreamStderr {
		t.Errorf("tail event = %+v", emitted[3])
	}
	detail := output.stderrDetail()
	if strings.Contains(detail, "tail") || len(detail) > maxBoundedOutput ||
		strings.ContainsAny(detail, "\x1b\x07") {
		t.Errorf("stderr detail = %q", detail)
	}
	if got := output.stderrDetail(); got != detail {
		t.Errorf("stderr detail changed: %q vs %q", got, detail)
	}
}

func TestRunOutputErrorAndDetailBranches(t *testing.T) {
	boom := errors.New("emit")
	output := newRunOutput(1, 1, nil, func(ProgressEvent) error { return boom })
	stdout := output.stdoutWriter()
	if n, err := stdout.Write([]byte("one\n")); n != 0 || !errors.Is(err, boom) {
		t.Fatalf("write error = %d, %v", n, err)
	}
	if n, err := stdout.Write([]byte("again\n")); n != 0 || !errors.Is(err, boom) {
		t.Fatalf("repeat error = %d, %v", n, err)
	}
	if err := output.finish(); !errors.Is(err, boom) {
		t.Fatalf("finish after error = %v", err)
	}

	flush := newRunOutput(1, 1, nil, func(ProgressEvent) error { return boom })
	if _, err := flush.stderrWriter().Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := flush.finish(); !errors.Is(err, boom) {
		t.Fatalf("finish flush error = %v", err)
	}

	detail := newRunOutput(1, 1, nil, func(ProgressEvent) error { return nil })
	detail.captureStderr(strings.Repeat("y", maxBoundedOutput+10))
	detail.captureStderr("ignored")
	if got := detail.stderrDetail(); len(got) != maxBoundedOutput {
		t.Errorf("bounded detail length = %d", len(got))
	}
	blank := newRunOutput(1, 1, nil, func(ProgressEvent) error { return nil })
	blank.captureStderr("")
	if got := blank.stderrDetail(); got != "" {
		t.Errorf("blank detail = %q", got)
	}
}

func TestBuildStreamsLiveRunOutputModesAndFailure(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "env-secret-run.jailfile")
	h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
		_, _ = spec.Stdout.Write([]byte("hello top"))
		_, _ = spec.Stdout.Write([]byte("secret\n"))
		_, _ = spec.Stderr.Write([]byte("warn\r\n"))
		return BuildJailResult{ExitCode: 0}, nil
	}
	raw := &bytes.Buffer{}
	options := h.options("demo:latest")
	options.Progress = raw
	options.ProgressMode = ProgressModeRawJSON
	result, err := h.engine.Build(context.Background(), options)
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if strings.Contains(raw.String(), "topsecret") {
		t.Errorf("raw progress leaked secret:\n%s", raw.String())
	}
	lines := strings.Split(strings.TrimSpace(raw.String()), "\n")
	var logs []ProgressEvent
	for _, line := range lines {
		var event ProgressEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("raw line %q: %v", line, err)
		}
		if event.Type == ProgressTypeLog {
			logs = append(logs, event)
		}
	}
	if len(logs) != 2 || logs[0].Data != "hello ***" || logs[0].Step != 3 ||
		logs[0].Total != 3 || logs[1].Data != "warn" ||
		logs[1].Stream != ProgressStreamStderr {
		t.Errorf("log records = %+v", logs)
	}
	if result.Identity == "" {
		t.Error("Build returned empty identity")
	}
	for _, event := range h.events() {
		detail, _ := json.Marshal(event)
		if strings.Contains(string(detail), "hello") || strings.Contains(string(detail), "topsecret") {
			t.Errorf("event persisted output: %s", detail)
		}
	}
	for _, file := range []string{"jails.json", "images.json", "builds.json", "events.jsonl"} {
		data, readErr := os.ReadFile(filepath.Join(h.dataDir, file))
		if readErr == nil && (strings.Contains(string(data), "hello") ||
			strings.Contains(string(data), "warn")) {
			t.Errorf("%s persisted build output: %s", file, data)
		}
	}
}

func TestBuildRunFailureRetainsBoundedStderrDetail(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "env-secret-run.jailfile")
	h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
		_, _ = spec.Stderr.Write([]byte("\x1b[31mfailed top"))
		_, _ = spec.Stderr.Write([]byte("secret\x07\n"))
		return BuildJailResult{ExitCode: 7}, nil
	}
	raw := &bytes.Buffer{}
	options := h.options("demo:latest")
	options.Progress = raw
	options.ProgressMode = ProgressModeRawJSON
	_, err := h.engine.Build(context.Background(), options)
	if err == nil || !strings.Contains(err.Error(), "exited with status 7: failed ***") ||
		strings.Contains(err.Error(), "topsecret") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("failure error = %v", err)
	}
	if !strings.Contains(raw.String(), `"stream":"stderr"`) || !strings.Contains(raw.String(), `"outcome":"failure"`) {
		t.Errorf("failure progress = %s", raw.String())
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("builds left after failure: %+v", builds.Builds)
	}
	if len(h.leases.released) != 1 || h.jails.removeCalls != 1 {
		t.Errorf("cleanup leases=%v removals=%d", h.leases.released, h.jails.removeCalls)
	}
}

func TestBuildRunOutputFinishAndWriteFailuresCleanup(t *testing.T) {
	t.Run("finish failure after successful run", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
			_, _ = spec.Stdout.Write([]byte("partial"))
			return BuildJailResult{}, nil
		}
		options := h.options("demo:latest")
		options.Progress = &progressFailWriter{remaining: 2}
		_, err := h.engine.Build(context.Background(), options)
		if err == nil || !strings.Contains(err.Error(), "writing build progress") {
			t.Fatalf("Build error = %v", err)
		}
		if len(h.loadsBuilds(t).Builds) != 0 || len(h.leases.released) != 1 {
			t.Errorf("cleanup builds=%+v leases=%v", h.loadsBuilds(t).Builds, h.leases.released)
		}
	})
	t.Run("finish failure joined with run error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		boom := errors.New("run")
		h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
			_, _ = spec.Stdout.Write([]byte("partial"))
			return BuildJailResult{}, boom
		}
		options := h.options("demo:latest")
		options.Progress = &progressFailWriter{remaining: 2}
		_, err := h.engine.Build(context.Background(), options)
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "writing build progress") {
			t.Fatalf("Build error = %v", err)
		}
	})
	t.Run("same write error during run and finish", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
			_, err := spec.Stdout.Write([]byte("line\n"))
			return BuildJailResult{}, err
		}
		options := h.options("demo:latest")
		options.Progress = &progressFailWriter{remaining: 2}
		_, err := h.engine.Build(context.Background(), options)
		if err == nil || !strings.Contains(err.Error(), "writing build progress") {
			t.Fatalf("Build error = %v", err)
		}
		if len(h.loadsBuilds(t).Builds) != 0 {
			t.Errorf("builds left after write failure: %+v", h.loadsBuilds(t).Builds)
		}
	})
	t.Run("direct apply defaults step numbers", func(t *testing.T) {
		h := newEngineHarness(t)
		session := h.directSession(plannedBuild{})
		probe := &progressProbe{}
		session.options.Progress = probe
		session.options.ProgressMode = ProgressModePlain
		h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
			_, _ = spec.Stdout.Write([]byte("direct\n"))
			return BuildJailResult{}, nil
		}
		instruction := jailfile.Instruction{
			Kind: "RUN", Line: 2, Form: jailfile.CommandShell, Command: "echo hi",
		}
		if err := session.applyInstruction(instruction, jail.ImageConfig{}, t.TempDir()); err != nil {
			t.Fatalf("applyInstruction error: %v", err)
		}
		if !strings.Contains(probe.buffer.String(), "direct") {
			t.Errorf("direct run output = %q", probe.buffer.String())
		}
	})
}

func TestBuildQuietRunFailureRedactsSanitizesAndStaysBounded(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "env-secret-run.jailfile")
	h.jails.onRun = func(_ context.Context, spec BuildJailSpec) (BuildJailResult, error) {
		_, _ = spec.Stderr.Write([]byte("\x1b[31mfailed top"))
		_, _ = spec.Stderr.Write([]byte("secret\x07\n"))
		return BuildJailResult{ExitCode: 7}, nil
	}
	var output bytes.Buffer
	options := h.options("demo:latest")
	options.Progress, options.ProgressMode, options.Quiet = &output, ProgressModeRawJSON, true
	_, err := h.engine.Build(context.Background(), options)
	if err == nil || !strings.Contains(err.Error(), "exited with status 7: failed ***") ||
		strings.Contains(err.Error(), "topsecret") || strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Fatalf("quiet failure error = %v", err)
	}
	if output.Len() != 0 {
		t.Errorf("quiet failure wrote progress output: %q", output.String())
	}
}
