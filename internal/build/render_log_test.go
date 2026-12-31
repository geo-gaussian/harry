// cspell:ignore mline
package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRenderLogModesAndRawJSON(t *testing.T) {
	logEvent := ProgressEvent{
		Type: ProgressTypeLog, Step: 4, Total: 5, Stream: ProgressStreamStderr,
		Data: "\x1b[31mline\nnext", Truncated: true,
	}
	plain := &bytes.Buffer{}
	if err := RenderProgress(plain, logEvent, ProgressModePlain, false, false); err != nil {
		t.Fatal(err)
	}
	if plain.String() != " line next...\n" {
		t.Errorf("plain log = %q", plain.String())
	}
	raw := &bytes.Buffer{}
	if err := RenderProgress(raw, logEvent, ProgressModeRawJSON, false, false); err != nil {
		t.Fatal(err)
	}
	var record progressLogRecord
	if err := json.Unmarshal(bytes.TrimSpace(raw.Bytes()), &record); err != nil {
		t.Fatalf("raw log decode: %v\n%s", err, raw.String())
	}
	if record.Type != ProgressTypeLog || record.Step != 4 || record.Total != 5 ||
		record.Stream != ProgressStreamStderr || record.Data != " line next..." ||
		!record.Truncated {
		t.Errorf("raw log record = %+v", record)
	}
	empty := &bytes.Buffer{}
	if err := RenderProgress(empty, ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: "other",
	}, ProgressModeRawJSON, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty.String(), `"stream":"stdout"`) ||
		!strings.Contains(empty.String(), `"data":""`) ||
		!strings.Contains(empty.String(), `"truncated":false`) {
		t.Errorf("empty raw log = %s", empty.String())
	}
	quiet := &bytes.Buffer{}
	if err := RenderProgress(quiet, logEvent, ProgressModePlain, false, true); err != nil ||
		quiet.Len() != 0 {
		t.Errorf("quiet log = %q, %v", quiet.String(), err)
	}
	// Non-log raw records keep their existing shape without log fields.
	step := &bytes.Buffer{}
	if err := RenderProgress(step, ProgressEvent{
		Type: ProgressTypeStep, Step: 1, Total: 1, Instruction: "RUN", Outcome: ProgressOutcomeSuccess,
		Stream: ProgressStreamStdout, Data: "no", Truncated: true,
	}, ProgressModeRawJSON, false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(step.String(), `"stream"`) || strings.Contains(step.String(), `"data"`) {
		t.Errorf("non-log raw record = %s", step.String())
	}
	oldMarshal := marshalProgressEvent
	marshalProgressEvent = func(any) ([]byte, error) { return nil, errors.New("marshal") }
	if err := RenderProgress(&bytes.Buffer{}, logEvent, ProgressModeRawJSON, false, false); err == nil ||
		!strings.Contains(err.Error(), "encoding build progress") {
		t.Errorf("log marshal error = %v", err)
	}
	marshalProgressEvent = oldMarshal
	for _, mode := range []ProgressMode{ProgressModePlain, ProgressModeRawJSON} {
		if err := RenderProgress(&progressFailWriter{err: errors.New("closed")}, logEvent,
			mode, false, false); err == nil || !strings.Contains(err.Error(), "writing build progress") {
			t.Errorf("mode %s log write error = %v", mode, err)
		}
	}
	var nilRenderer *progressRenderer
	if err := nilRenderer.render(logEvent); err != nil {
		t.Errorf("nil renderer error = %v", err)
	}
}

func TestRendererTTYTailClearingRetentionAndKeepOutput(t *testing.T) {
	recording := &progressProbe{}
	renderer := newProgressRenderer(Options{
		Progress: recording, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
	})
	for index := 1; index <= 9; index++ {
		if err := renderer.render(ProgressEvent{
			Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout,
			Data: "line" + string(rune('0'+index)),
		}); err != nil {
			t.Fatalf("render log %d: %v", index, err)
		}
	}
	rendered := recording.buffer.String()
	if !strings.Contains(rendered, "\x1b[1A\x1b[J") {
		t.Errorf("rolling tail did not clear/roll:\n%q", rendered)
	}
	lastClear := strings.LastIndex(rendered, "\x1b[8A\x1b[J")
	if lastClear < 0 {
		t.Errorf("missing 8-line tail clear:\n%q", rendered)
	}
	tail := rendered[lastClear+len("\x1b[8A\x1b[J"):]
	if !strings.HasPrefix(tail, "line2\nline3\n") || !strings.HasSuffix(tail, "line9\n") ||
		strings.Contains(tail, "line1\n") {
		t.Errorf("tail content = %q", tail)
	}
	beforeSuccess := recording.buffer.Len()
	if err := renderer.render(ProgressEvent{
		Type: ProgressTypeStep, Step: 1, Total: 1, Instruction: "RUN", Outcome: ProgressOutcomeSuccess,
	}); err != nil {
		t.Fatalf("success step: %v", err)
	}
	successOutput := recording.buffer.String()[beforeSuccess:]
	if !strings.HasPrefix(successOutput, "\x1b[8A\x1b[J") ||
		!strings.Contains(successOutput, "RUN (success)") ||
		strings.Contains(successOutput, "line9") {
		t.Errorf("success clear output = %q", successOutput)
	}

	failureOutput := &bytes.Buffer{}
	failure := newProgressRenderer(Options{
		Progress: failureOutput, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
	})
	for _, line := range []string{"first", "second"} {
		if err := failure.render(ProgressEvent{
			Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: line,
		}); err != nil {
			t.Fatal(err)
		}
	}
	afterLogs := failureOutput.Len()
	if err := failure.render(ProgressEvent{
		Type: ProgressTypeStep, Step: 1, Total: 1, Instruction: "RUN", Outcome: ProgressOutcomeFailure,
	}); err != nil {
		t.Fatal(err)
	}
	retained := failureOutput.String()[afterLogs:]
	if strings.Contains(retained, "line") || strings.Contains(retained, "second") ||
		!strings.Contains(retained, "RUN (failure)") {
		t.Errorf("failure retention output = %q", retained)
	}
	if !strings.Contains(failureOutput.String(), "second") {
		t.Errorf("failure tail was not retained:\n%s", failureOutput.String())
	}
	if failure.rendered != 0 || len(failure.tail) != 0 {
		t.Errorf("failure state = rendered %d tail %v", failure.rendered, failure.tail)
	}

	keepOutput := &bytes.Buffer{}
	keep := newProgressRenderer(Options{
		Progress: keepOutput, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
		KeepRunOutput: true,
	})
	if err := keep.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "kept",
	}); err != nil {
		t.Fatal(err)
	}
	if keepOutput.String() != "kept\n" || keep.rendered != 0 {
		t.Errorf("keep output = %q rendered=%d", keepOutput.String(), keep.rendered)
	}
}

func TestRendererTTYTailWriteErrors(t *testing.T) {
	clearErr := newProgressRenderer(Options{
		Progress: &progressFailWriter{remaining: 1}, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
	})
	if err := clearErr.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "one",
	}); err != nil {
		t.Fatal(err)
	}
	if err := clearErr.render(ProgressEvent{
		Type: ProgressTypeStep, Step: 1, Total: 1, Instruction: "RUN", Outcome: ProgressOutcomeSuccess,
	}); err == nil || !strings.Contains(err.Error(), "writing build progress") {
		t.Errorf("clear tail error = %v", err)
	}

	logClear := newProgressRenderer(Options{
		Progress: &progressFailWriter{remaining: 1}, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
	})
	if err := logClear.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "one",
	}); err != nil {
		t.Fatal(err)
	}
	if err := logClear.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "two",
	}); err == nil || !strings.Contains(err.Error(), "writing build progress") {
		t.Errorf("log clear tail error = %v", err)
	}

	redraw := newProgressRenderer(Options{
		Progress: &progressFailWriter{remaining: 2}, ProgressMode: ProgressModeTTY, ProgressTerminal: true,
	})
	if err := redraw.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "one",
	}); err != nil {
		t.Fatal(err)
	}
	if err := redraw.render(ProgressEvent{
		Type: ProgressTypeLog, Step: 1, Total: 1, Stream: ProgressStreamStdout, Data: "two",
	}); err == nil || !strings.Contains(err.Error(), "writing build progress") {
		t.Errorf("redraw write error = %v", err)
	}
}
