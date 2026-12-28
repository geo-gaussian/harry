package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestParseAndResolveProgressModes(t *testing.T) {
	for _, mode := range []ProgressMode{ProgressModeAuto, ProgressModePlain, ProgressModeTTY, ProgressModeRawJSON} {
		got, err := ParseProgressMode(string(mode))
		if err != nil || got != mode || validateProgressMode(mode) != nil {
			t.Errorf("mode %q parse=%q err=%v validate=%v", mode, got, err, validateProgressMode(mode))
		}
	}
	for _, value := range []string{"", "bogus"} {
		if _, err := ParseProgressMode(value); err == nil || !strings.Contains(err.Error(), "unsupported progress mode") {
			t.Errorf("ParseProgressMode(%q) error = %v", value, err)
		}
	}
	if err := validateProgressMode("bogus"); err == nil {
		t.Error("validateProgressMode bogus succeeded")
	}
	if normalizeProgressMode("") != ProgressModeAuto || normalizeProgressMode(ProgressModeTTY) != ProgressModeTTY {
		t.Error("normalizeProgressMode did not default or preserve the mode")
	}
	cases := []struct {
		mode ProgressMode
		tty  bool
		want ProgressMode
	}{
		{"", false, ProgressModePlain}, {ProgressModeAuto, false, ProgressModePlain},
		{ProgressModeAuto, true, ProgressModeTTY}, {ProgressModePlain, true, ProgressModePlain},
		{ProgressModeTTY, false, ProgressModePlain}, {ProgressModeTTY, true, ProgressModeTTY},
		{ProgressModeRawJSON, true, ProgressModeRawJSON}, {ProgressMode("other"), false, ProgressModePlain},
	}
	for _, testCase := range cases {
		if got := effectiveProgressMode(testCase.mode, testCase.tty); got != testCase.want {
			t.Errorf("effectiveProgressMode(%q, %v) = %q, want %q", testCase.mode, testCase.tty, got, testCase.want)
		}
	}
}

func TestRenderProgressModesAndErrors(t *testing.T) {
	plan := ProgressEvent{Type: ProgressTypePlan, Mode: "docker", Source: "Jailfile"}
	stepSuccess := ProgressEvent{
		Type:        ProgressTypeStep,
		Step:        1,
		Total:       2,
		Instruction: "COPY app",
		Outcome:     ProgressOutcomeSuccess,
	}
	stepFailure := ProgressEvent{
		Type:        ProgressTypeStep,
		Step:        2,
		Total:       2,
		Instruction: "RUN false",
		Outcome:     ProgressOutcomeFailure,
	}
	stepSkipped := ProgressEvent{
		Type:        ProgressTypeStep,
		Step:        2,
		Total:       2,
		Instruction: "ARG",
		Outcome:     ProgressOutcomeSkipped,
	}
	warning := ProgressEvent{Type: ProgressTypeWarning, Message: "careful"}
	result := ProgressEvent{Type: ProgressTypeResult, Identity: "demo:latest@sha256:abc", Digest: "sha256:abc"}

	plain := &bytes.Buffer{}
	for _, event := range []ProgressEvent{plan, stepSuccess, warning, result} {
		if err := RenderProgress(plain, event, ProgressModePlain, true, false); err != nil {
			t.Fatalf("plain RenderProgress error: %v", err)
		}
	}
	if strings.Contains(plain.String(), "\x1b[") ||
		plain.String() != "using Jailfile (docker mode)\n[1/2] COPY app (success)\nwarning: careful\n"+
			"built demo:latest@sha256:abc\n" {
		t.Errorf("plain progress = %q", plain.String())
	}

	tty := &bytes.Buffer{}
	for _, event := range []ProgressEvent{plan, stepSuccess, stepFailure, stepSkipped, warning, result} {
		if err := RenderProgress(tty, event, ProgressModeTTY, true, false); err != nil {
			t.Fatalf("tty RenderProgress error: %v", err)
		}
	}
	for _, want := range []struct{ code, line string }{
		{"36", "using Jailfile (docker mode)"}, {"32", "[1/2] COPY app (success)"},
		{"31", "[2/2] RUN false (failure)"}, {"33", "[2/2] ARG (skipped)"},
		{"33", "warning: careful"}, {"1;32", "built demo:latest@sha256:abc"},
	} {
		wantLine := "\x1b[" + want.code + "m" + want.line + "\x1b[0m\n"
		if !strings.Contains(tty.String(), wantLine) {
			t.Errorf("tty progress missing %q:\n%q", wantLine, tty.String())
		}
	}
	fallback := &bytes.Buffer{}
	if err := RenderProgress(fallback, plan, ProgressModeTTY, false, false); err != nil {
		t.Fatal(err)
	}
	if fallback.String() != "using Jailfile (docker mode)\n" {
		t.Errorf("tty fallback = %q", fallback.String())
	}
	invalid := &bytes.Buffer{}
	if err := RenderProgress(invalid, plan, ProgressMode("other"), true, false); err != nil ||
		invalid.String() != fallback.String() {
		t.Errorf("invalid mode fallback = %q, %v", invalid.String(), err)
	}

	raw := &bytes.Buffer{}
	if err := RenderProgress(raw, result, ProgressModeRawJSON, false, false); err != nil {
		t.Fatal(err)
	}
	var decoded ProgressEvent
	if err := json.Unmarshal(bytes.TrimSpace(raw.Bytes()), &decoded); err != nil {
		t.Fatalf("rawjson decode error: %v\n%s", err, raw.String())
	}
	if decoded.Type != ProgressTypeResult || decoded.Identity != result.Identity || decoded.Digest != result.Digest {
		t.Errorf("rawjson record = %+v", decoded)
	}

	if err := RenderProgress(nil, plan, ProgressModePlain, false, false); err != nil {
		t.Errorf("nil writer error: %v", err)
	}
	ignored := &bytes.Buffer{}
	if err := RenderProgress(ignored, ProgressEvent{Type: "unknown"}, ProgressModeRawJSON, true, false); err != nil ||
		ignored.Len() != 0 {
		t.Errorf("unknown event = %q, %v", ignored.String(), err)
	}
	if progressLine(ProgressEvent{Type: "unknown"}) != "" || ttyProgressLine(ProgressEvent{Type: "unknown"}) != "" {
		t.Error("unknown event rendered a progress line")
	}
	if err := RenderProgress(ignored, warning, ProgressModePlain, false, true); err != nil || ignored.Len() != 0 {
		t.Errorf("quiet warning = %q, %v", ignored.String(), err)
	}
	if err := RenderProgress(ignored, result, ProgressModeRawJSON, true, true); err != nil {
		t.Fatal(err)
	}
	if got := ignored.String(); got != "built "+result.Identity+"\n" {
		t.Errorf("quiet result = %q", got)
	}

	oldMarshal := marshalProgressEvent
	marshalProgressEvent = func(any) ([]byte, error) { return nil, errors.New("marshal") }
	if err := RenderProgress(&bytes.Buffer{}, result, ProgressModeRawJSON, false, false); err == nil ||
		!strings.Contains(err.Error(), "encoding build progress") {
		t.Errorf("marshal error = %v", err)
	}
	marshalProgressEvent = oldMarshal

	for _, mode := range []ProgressMode{ProgressModePlain, ProgressModeTTY, ProgressModeRawJSON} {
		closed := errors.New("closed")
		if err := RenderProgress(&progressFailWriter{err: closed}, result, mode, true, false); !errors.Is(err, closed) ||
			!strings.Contains(err.Error(), "writing build progress") {
			t.Errorf("mode %s writer error = %v", mode, err)
		}
		if err := RenderProgress(progressShortWriter{}, result, mode, true, false); !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("mode %s short write error = %v", mode, err)
		}
	}
}

func TestRenderResultSummaryQuietJSONAndFailures(t *testing.T) {
	result := Result{
		Identity: "demo:latest@sha256:abc",
		Image:    jail.Image{Digest: "sha256:abc"},
		Warnings: []jailfile.Warning{
			{Line: 4, Directive: "ARG", Phase: 6, Message: "deferred"},
			{Line: 5, Directive: "ADD", Message: "modifier"},
			{Directive: "Jailfile", Message: "selection"},
		},
	}
	var plain bytes.Buffer
	if err := RenderResult(&plain, result, ProgressModePlain, false, false); err != nil {
		t.Fatal(err)
	}
	want := "warning: 1 deferred directive(s) were skipped; the resulting image may differ from a Docker build\n" +
		"built demo:latest@sha256:abc\n"
	if plain.String() != want {
		t.Errorf("plain result = %q, want %q", plain.String(), want)
	}
	if err := RenderResult(nil, result, ProgressModePlain, false, false); err != nil {
		t.Errorf("nil result writer error: %v", err)
	}
	quiet := &bytes.Buffer{}
	if err := RenderResult(quiet, result, ProgressModeRawJSON, true, true); err != nil {
		t.Fatal(err)
	}
	if quiet.String() != "built demo:latest@sha256:abc\n" {
		t.Errorf("quiet result = %q", quiet.String())
	}
	raw := &bytes.Buffer{}
	if err := RenderResult(raw, result, ProgressModeRawJSON, false, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(raw.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("raw result lines = %q", raw.String())
	}
	var warningRecord, resultRecord ProgressEvent
	if err := json.Unmarshal([]byte(lines[0]), &warningRecord); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &resultRecord); err != nil {
		t.Fatal(err)
	}
	if warningRecord.Type != ProgressTypeWarning || !strings.Contains(warningRecord.Message, "1 deferred") ||
		resultRecord.Type != ProgressTypeResult || resultRecord.Identity != result.Identity ||
		resultRecord.Digest != "sha256:abc" {
		t.Errorf("raw records = %+v, %+v", warningRecord, resultRecord)
	}
	digestOnly := &bytes.Buffer{}
	if err := RenderResult(digestOnly, Result{Image: jail.Image{Digest: "sha256:def"}},
		ProgressModePlain, false, false); err != nil {
		t.Fatal(err)
	}
	if digestOnly.String() != "built sha256:def\n" {
		t.Errorf("digest result = %q", digestOnly.String())
	}
	if err := RenderResult(&bytes.Buffer{}, Result{Warnings: result.Warnings},
		ProgressModePlain, false, false); err != nil {
		t.Errorf("empty identity result error = %v", err)
	}
	for _, remaining := range []int{0, 1} {
		if err := RenderResult(&progressFailWriter{remaining: remaining}, result,
			ProgressModePlain, false, false); err == nil || !strings.Contains(err.Error(), "writing build progress") {
			t.Errorf("remaining=%d write failure = %v", remaining, err)
		}
	}
}

func TestBuildProgressRawJSONQuietTTYAndInvalidMode(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "basic.jailfile")
	raw := &bytes.Buffer{}
	options := h.options("demo:latest")
	options.Progress = raw
	options.ProgressMode = ProgressModeRawJSON
	result, err := h.engine.Build(context.Background(), options)
	if err != nil {
		t.Fatalf("rawjson Build error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(raw.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("rawjson lines = %d:\n%s", len(lines), raw.String())
	}
	types := make([]string, 0, len(lines))
	for _, line := range lines {
		var event ProgressEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("rawjson line %q: %v", line, err)
		}
		types = append(types, event.Type)
		if event.Type == ProgressTypeStep && (event.Cache != ProgressCacheMiss || event.Outcome != ProgressOutcomeSuccess) {
			t.Errorf("step record = %+v", event)
		}
		if event.Type == ProgressTypeResult && (event.Identity != result.Identity || event.Digest != result.Image.Digest) {
			t.Errorf("result record = %+v", event)
		}
	}
	if strings.Join(types, ",") != "plan,cache,step,result" ||
		strings.Contains(raw.String(), "using ") || strings.Contains(raw.String(), "built ") {
		t.Errorf("rawjson types=%v output:\n%s", types, raw.String())
	}

	quiet := newEngineHarness(t)
	quiet.useFixture(t, "basic.jailfile")
	quietOut := &bytes.Buffer{}
	options = quiet.options("demo:latest")
	options.Progress, options.ProgressMode = quietOut, ProgressModeRawJSON
	options.ProgressTerminal, options.Quiet = true, true
	quietResult, err := quiet.engine.Build(context.Background(), options)
	if err != nil {
		t.Fatalf("quiet Build error: %v", err)
	}
	if quietOut.String() != "built "+quietResult.Identity+"\n" {
		t.Errorf("quiet output = %q", quietOut.String())
	}

	plainHarness := newEngineHarness(t)
	plainHarness.useFixture(t, "basic.jailfile")
	plainOut := &bytes.Buffer{}
	options = plainHarness.options("demo:latest")
	options.Progress, options.ProgressMode, options.ProgressTerminal = plainOut, ProgressModeAuto, true
	if _, err := plainHarness.engine.Build(context.Background(), options); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plainOut.String(), "\x1b[") {
		t.Errorf("auto terminal progress had no ANSI styling:\n%q", plainOut.String())
	}

	invalid := newEngineHarness(t)
	invalid.useFixture(t, "basic.jailfile")
	options = invalid.options("demo:latest")
	options.ProgressMode, options.Progress = ProgressMode("bogus"), &bytes.Buffer{}
	if _, err := invalid.engine.Build(context.Background(), options); err == nil ||
		!strings.Contains(err.Error(), "unsupported progress mode") {
		t.Fatalf("invalid mode error = %v", err)
	}
	if invalid.store.lockCalls != 0 || len(invalid.zfs.calls) != 0 {
		t.Errorf("invalid mode touched state: lock=%d zfs=%v", invalid.store.lockCalls, invalid.zfs.calls)
	}
}

func TestBuildProgressResultFailureCleanupAndNoWriter(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "basic.jailfile")
	options := h.options("demo:latest")
	options.Progress = &progressFailWriter{remaining: 3}
	if _, err := h.engine.Build(context.Background(), options); err == nil ||
		!strings.Contains(err.Error(), "writing build progress") {
		t.Fatalf("result progress error = %v", err)
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("result progress failure left builds: %+v", builds.Builds)
	}
	if images := h.loadsImages(t); len(images.Images) != 1 {
		t.Errorf("result progress failure left images: %+v", images.Images)
	}
	if len(h.leases.released) != 1 {
		t.Errorf("result progress failure leases acquired=%v released=%v", h.leases.acquired, h.leases.released)
	}
	events := h.events()
	if !hasEventAction(events, state.ActionBuildFail) || hasEventAction(events, state.ActionBuildDone) {
		t.Errorf("result progress failure events = %v", eventActions(events))
	}

	noWriter := newEngineHarness(t)
	noWriter.useFixture(t, "basic.jailfile")
	result, err := noWriter.engine.Build(context.Background(), noWriter.options("demo:latest"))
	if err != nil {
		t.Fatalf("Build without progress writer error: %v", err)
	}
	if result.ProgressStreamed {
		t.Error("Result.ProgressStreamed = true without progress writer")
	}

}

func TestBuildSessionDeferredSummaryProgressFailureCleansUp(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "basic.jailfile")
	planned, err := h.engine.plan(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("plan error: %v", err)
	}
	session := h.directSession(planned)
	session.warnings = []jailfile.Warning{{Line: 4, Directive: "ARG", Phase: 6, Message: "deferred"}}
	session.options.Progress = &progressFailWriter{remaining: 4}
	if _, err := session.run(); err == nil || !strings.Contains(err.Error(), "writing build progress") {
		t.Fatalf("session summary failure = %v", err)
	}
	if err := session.cleanupFailure(); err != nil {
		t.Fatalf("cleanupFailure error: %v", err)
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("builds after session failure = %+v", builds.Builds)
	}
	if !hasEventAction(h.events(), state.ActionBuildFail) {
		t.Errorf("events = %v", eventActions(h.events()))
	}
}
