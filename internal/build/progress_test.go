package build

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/state"
)

type progressFailWriter struct {
	remaining int
	err       error
}

func (w *progressFailWriter) Write(data []byte) (int, error) {
	if w.remaining <= 0 {
		if w.err == nil {
			return 0, errors.New("closed output")
		}
		return 0, w.err
	}
	w.remaining--
	return len(data), nil
}

type progressShortWriter struct{}

func (progressShortWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

type progressProbe struct {
	buffer bytes.Buffer
	lines  []string
	onLine func(string)
}

func (p *progressProbe) Write(data []byte) (int, error) {
	written, err := p.buffer.Write(data)
	line := string(data)
	p.lines = append(p.lines, line)
	if p.onLine != nil {
		p.onLine(line)
	}
	return written, err
}

func TestProgressFormattingSanitizationAndWriter(t *testing.T) {
	cases := []struct {
		name  string
		event ProgressEvent
		want  string
	}{
		{name: "plan", event: ProgressEvent{Type: ProgressTypePlan, Mode: "docker", Source: "ctx/Jailfile"},
			want: "using ctx/Jailfile (docker mode)\n"},
		{name: "cache", event: ProgressEvent{Type: ProgressTypeCache, Step: 2, Total: 4,
			Instruction: "COPY app.conf", Cache: ProgressCacheMiss},
			want: "[2/4] COPY app.conf (cache miss)\n"},
		{name: "step", event: ProgressEvent{Type: ProgressTypeStep, Step: 3, Total: 4,
			Instruction: "RUN echo hi", Outcome: ProgressOutcomeSuccess},
			want: "[3/4] RUN echo hi (success)\n"},
		{name: "deferred warning", event: ProgressEvent{Type: ProgressTypeWarning, Line: 4,
			Directive: "ARG", Phase: 6, Message: "ignored"},
			want: "warning: line 4: ARG is deferred to Phase 6 and was skipped\n"},
		{name: "line warning", event: ProgressEvent{Type: ProgressTypeWarning, Line: 5,
			Directive: "ADD", Message: "BSD mode stripped implicit setuid/setgid bits"},
			want: "warning: line 5: BSD mode stripped implicit setuid/setgid bits\n"},
		{name: "message warning", event: ProgressEvent{Type: ProgressTypeWarning,
			Message: "multiple case variants found"},
			want: "warning: multiple case variants found\n"},
		{name: "result identity", event: ProgressEvent{Type: ProgressTypeResult,
			Identity: "demo:latest@sha256:abc", Digest: "sha256:abc"},
			want: "built demo:latest@sha256:abc\n"},
		{name: "result digest", event: ProgressEvent{Type: ProgressTypeResult, Digest: "sha256:def"},
			want: "built sha256:def\n"},
		{name: "sanitized", event: ProgressEvent{Type: ProgressTypeWarning,
			Message: "  bad\nmessage\x7f  "},
			want: "warning: bad message\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output bytes.Buffer
			if err := writeProgress(&output, testCase.event); err != nil {
				t.Fatalf("writeProgress error: %v", err)
			}
			if output.String() != testCase.want {
				t.Errorf("output = %q, want %q", output.String(), testCase.want)
			}
		})
	}
	var ignored bytes.Buffer
	if err := writeProgress(&ignored, ProgressEvent{Type: "unknown"}); err != nil || ignored.Len() != 0 {
		t.Errorf("unknown progress = %q, %v", ignored.String(), err)
	}
	if err := writeProgress(nil, ProgressEvent{Type: ProgressTypePlan}); err != nil {
		t.Errorf("nil writer error: %v", err)
	}
	boom := errors.New("closed")
	if err := writeProgress(&progressFailWriter{err: boom}, ProgressEvent{Type: ProgressTypePlan}); !errors.Is(
		err,
		boom,
	) ||
		!strings.Contains(err.Error(), "writing build progress") {
		t.Errorf("writer error = %v", err)
	}
	if err := writeProgress(progressShortWriter{}, ProgressEvent{Type: ProgressTypePlan}); !errors.Is(
		err,
		io.ErrShortWrite,
	) {
		t.Errorf("short write error = %v", err)
	}
	long := strings.Repeat("x", maxProgressText+5)
	if got := progressText(" \t" + long + "\n"); got != strings.Repeat("x", maxProgressText)+"..." {
		t.Errorf("progressText long = len %d, want bounded text", len(got))
	}
	if got := progressLine(ProgressEvent{Type: ProgressTypeResult, Identity: "demo"}); got != "built demo" {
		t.Errorf("result progress line = %q", got)
	}
	for action, want := range map[CacheAction]string{
		CacheReuse: ProgressCacheHit, CacheExecute: ProgressCacheMiss,
		CacheRebuild: ProgressCacheRebuild, CacheAction("other"): ProgressCacheMiss,
	} {
		if got := progressCacheLabel(action); got != want {
			t.Errorf("progressCacheLabel(%q) = %q, want %q", action, got, want)
		}
	}
}

func TestBuildProgressStreamsPlanCacheAndStepsLive(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-run-volume.jailfile")
	probe := &progressProbe{}
	runCacheCalls, runSuccessCalls := -1, -1
	probe.onLine = func(line string) {
		if strings.Contains(line, "RUN echo hi (cache miss)") {
			runCacheCalls = h.jails.runCalls
		}
		if strings.Contains(line, "RUN echo hi (success)") {
			runSuccessCalls = h.jails.runCalls
		}
	}
	options := h.options("demo:latest")
	options.Progress = probe
	result, err := h.engine.Build(context.Background(), options)
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	plan := "using " + filepath.Join(h.contextDir, "Jailfile") + " (bsd mode)\n"
	want := plan +
		"[1/5] COPY app.txt /app.txt (cache miss)\n" +
		"[1/5] COPY app.txt /app.txt (success)\n" +
		"[2/5] ENV <redacted> (cache miss)\n" +
		"[2/5] ENV <redacted> (success)\n" +
		"[3/5] WORKDIR /work (cache miss)\n" +
		"[3/5] WORKDIR /work (success)\n" +
		"[4/5] RUN echo hi (cache miss)\n" +
		"[4/5] RUN echo hi (success)\n" +
		"[5/5] VOLUME /data (cache miss)\n" +
		"[5/5] VOLUME /data (success)\n" +
		"built " + result.Identity + "\n"
	if probe.buffer.String() != want {
		t.Errorf("progress =\n%s\nwant\n%s", probe.buffer.String(), want)
	}
	if strings.Contains(probe.buffer.String(), "hidden") {
		t.Errorf("progress leaked ENV value:\n%s", probe.buffer.String())
	}
	if runCacheCalls != 0 || runSuccessCalls != 1 {
		t.Errorf("RUN progress was not streamed around execution: cache=%d success=%d",
			runCacheCalls, runSuccessCalls)
	}
	if !result.ProgressStreamed {
		t.Error("Result.ProgressStreamed = false with progress writer")
	}

	hitProbe := &progressProbe{}
	options.Progress = hitProbe
	if _, err := h.engine.Build(context.Background(), options); err != nil {
		t.Fatalf("cache hit Build error: %v", err)
	}
	if !strings.HasPrefix(hitProbe.buffer.String(), plan) ||
		strings.Contains(hitProbe.buffer.String(), "cache miss") ||
		strings.Count(hitProbe.buffer.String(), "(cache hit)") != 5 {
		t.Errorf("cache hit progress =\n%s", hitProbe.buffer.String())
	}

	rebuild := newEngineHarness(t)
	rebuild.useFixture(t, "basic.jailfile")
	if _, err := rebuild.engine.Build(context.Background(), rebuild.options("demo:latest")); err != nil {
		t.Fatal(err)
	}
	rebuildProbe := &progressProbe{}
	rebuildOptions := rebuild.options("demo:latest")
	rebuildOptions.NoCache = true
	rebuildOptions.Progress = rebuildProbe
	if _, err := rebuild.engine.Build(context.Background(), rebuildOptions); err != nil {
		t.Fatalf("no-cache Build error: %v", err)
	}
	requireProgressOutput(t, rebuildProbe.buffer.String(),
		"[1/1] ENV <redacted> (cache rebuild)", "[1/1] ENV <redacted> (success)")
}

func requireProgressOutput(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("progress missing %q:\n%s", want, output)
		}
	}
}

func TestBuildProgressWarningsAndSkippedOutcome(t *testing.T) {
	warning := newEngineHarness(t)
	session := warning.directSession(plannedBuild{selection: jailfile.Selection{
		Path: "ctx/Jailfile", Mode: jailfile.ModeBSD,
	}})
	warningProbe := &progressProbe{}
	session.options.Progress = warningProbe
	session.warnings = []jailfile.Warning{{
		Directive: "Jailfile",
		Message:   "multiple case variants found: Jailfile, jailfile; using Jailfile",
	}}
	if err := session.start(); err != nil {
		t.Fatalf("warning session start error: %v", err)
	}
	output := warningProbe.buffer.String()
	requireProgressOutput(t, output,
		"using ctx/Jailfile (bsd mode)",
		"warning: multiple case variants found: Jailfile, jailfile; using Jailfile")
	if strings.Index(output, "using ") > strings.Index(output, "warning: multiple") {
		t.Errorf("plan warning was not emitted after plan:\n%s", output)
	}

	add := newEngineHarness(t)
	tarData := makeTar(t, tarSpec{name: "script", body: "x", mode: 0o4755})
	if err := os.WriteFile(filepath.Join(add.contextDir, "archive.tar"), tarData, 0o600); err != nil {
		t.Fatal(err)
	}
	add.useFixture(t, "add-archive.jailfile")
	addProbe := &progressProbe{}
	addOptions := add.options("demo:latest")
	addOptions.Progress = addProbe
	if _, err := add.engine.Build(context.Background(), addOptions); err != nil {
		t.Fatalf("ADD warning Build error: %v", err)
	}
	addOutput := addProbe.buffer.String()
	requireProgressOutput(t, addOutput,
		"[1/1] ADD archive.tar /out (cache miss)",
		"warning: line 2: BSD mode stripped implicit setuid/setgid bits",
		"[1/1] ADD archive.tar /out (success)")
	if strings.Index(addOutput, "warning: line 2:") > strings.Index(addOutput, "(success)") {
		t.Errorf("modifier warning was not emitted before completion:\n%s", addOutput)
	}

	skipped := newEngineHarness(t)
	skipped.useFixture(t, "basic.jailfile")
	oldPlanLayers := planLayers
	t.Cleanup(func() { planLayers = oldPlanLayers })
	planLayers = func(parent string, mode jailfile.Mode, steps []StepInput) ([]PlannedLayer, error) {
		planned, err := PlanLayers(parent, mode, steps)
		if err != nil {
			return nil, err
		}
		planned[0].Skipped = true
		planned[0].SkipPhase = "6"
		return planned, nil
	}
	skipProbe := &progressProbe{}
	skipOptions := skipped.options("demo:latest")
	skipOptions.Progress = skipProbe
	if _, err := skipped.engine.Build(context.Background(), skipOptions); err != nil {
		t.Fatalf("skipped Build error: %v", err)
	}
	planLayers = oldPlanLayers
	requireProgressOutput(t, skipProbe.buffer.String(), "[1/1] ENV <redacted> (skipped)")
}

func TestBuildProgressFailureAndWriteErrors(t *testing.T) {
	failed := newEngineHarness(t)
	failed.useFixture(t, "run-echo.jailfile")
	failed.engine.buildJail = nil
	failProbe := &progressProbe{}
	options := failed.options("demo:latest")
	options.Progress = failProbe
	if _, err := failed.engine.Build(context.Background(), options); err == nil ||
		!strings.Contains(err.Error(), "RUN requires a build jail adapter") {
		t.Fatalf("failed Build error = %v", err)
	}
	requireProgressOutput(t, failProbe.buffer.String(),
		"[1/1] RUN echo (cache miss)", "[1/1] RUN echo (failure)")

	for _, remaining := range []int{0, 1, 2} {
		t.Run("write failure", func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, "basic.jailfile")
			writer := &progressFailWriter{remaining: remaining}
			options := h.options("demo:latest")
			options.Progress = writer
			if _, err := h.engine.Build(context.Background(), options); err == nil ||
				!strings.Contains(err.Error(), "writing build progress") {
				t.Fatalf("remaining=%d Build error = %v", remaining, err)
			}
			if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
				t.Errorf("remaining=%d builds after cleanup = %+v", remaining, builds.Builds)
			}
			if images := h.loadsImages(t); len(images.Images) != 1 {
				t.Errorf("remaining=%d registered images = %+v", remaining, images.Images)
			}
			if len(h.leases.released) != 1 || h.leases.acquired[0] != "a1b2c3d4e5" {
				t.Errorf("remaining=%d lease cleanup acquired=%v released=%v",
					remaining, h.leases.acquired, h.leases.released)
			}
			events := h.events()
			if !hasEventAction(events, state.ActionBuildFail) {
				t.Errorf("remaining=%d events = %v", remaining, eventActions(events))
			}
		})
	}

	warningFailure := newEngineHarness(t)
	tarData := makeTar(t, tarSpec{name: "script", body: "x", mode: 0o4755})
	if err := os.WriteFile(filepath.Join(warningFailure.contextDir, "archive.tar"), tarData, 0o600); err != nil {
		t.Fatal(err)
	}
	warningFailure.useFixture(t, "add-archive.jailfile")
	options = warningFailure.options("demo:latest")
	options.Progress = &progressFailWriter{remaining: 2}
	if _, err := warningFailure.engine.Build(context.Background(), options); err == nil ||
		!strings.Contains(err.Error(), "writing build progress") {
		t.Fatalf("warning progress error = %v", err)
	}
	if builds := warningFailure.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("warning progress failure left builds: %+v", builds.Builds)
	}

	cacheFailure := newEngineHarness(t)
	cacheFailure.useFixture(t, "basic.jailfile")
	loadCalls := 0
	cacheFailure.store.onLoadImages = func() error {
		loadCalls++
		if loadCalls == 2 {
			return errors.New("cache load")
		}
		return nil
	}
	options = cacheFailure.options("demo:latest")
	options.Progress = &progressFailWriter{remaining: 1}
	if _, err := cacheFailure.engine.Build(context.Background(), options); err == nil ||
		!strings.Contains(err.Error(), "checking cache for step 1") ||
		!strings.Contains(err.Error(), "writing build progress") {
		t.Fatalf("cache failure progress error = %v", err)
	}
	if builds := cacheFailure.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("cache failure progress left builds: %+v", builds.Builds)
	}

	joinFailure := newEngineHarness(t)
	joinFailure.useFixture(t, "run-echo.jailfile")
	joinFailure.engine.buildJail = nil
	options = joinFailure.options("demo:latest")
	options.Progress = &progressFailWriter{remaining: 2}
	_, err := joinFailure.engine.Build(context.Background(), options)
	if err == nil || !strings.Contains(err.Error(), "RUN requires a build jail adapter") ||
		!strings.Contains(err.Error(), "writing build progress") {
		t.Fatalf("joined failure progress error = %v", err)
	}
	if builds := joinFailure.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("joined progress failure left builds: %+v", builds.Builds)
	}
}
