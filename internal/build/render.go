package build

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

var marshalProgressEvent = json.Marshal

type progressLogRecord struct {
	Type      string `json:"type"`
	Step      int    `json:"step"`
	Total     int    `json:"total"`
	Stream    string `json:"stream"`
	Data      string `json:"data"`
	Truncated bool   `json:"truncated"`
}

// ParseProgressMode validates a --progress flag value.
func ParseProgressMode(value string) (ProgressMode, error) {
	mode := ProgressMode(value)
	switch mode {
	case ProgressModeAuto, ProgressModePlain, ProgressModeTTY, ProgressModeRawJSON:
		return mode, nil
	default:
		return "", fmt.Errorf("unsupported progress mode %q (expected auto, plain, tty or rawjson)", value)
	}
}

func validateProgressMode(mode ProgressMode) error {
	if mode == "" {
		return nil
	}
	_, err := ParseProgressMode(string(mode))
	return err
}

func normalizeProgressMode(mode ProgressMode) ProgressMode {
	if mode == "" {
		return ProgressModeAuto
	}
	return mode
}

func effectiveProgressMode(mode ProgressMode, terminal bool) ProgressMode {
	switch normalizeProgressMode(mode) {
	case ProgressModeRawJSON:
		return ProgressModeRawJSON
	case ProgressModeTTY:
		if !terminal {
			return ProgressModePlain
		}
		return ProgressModeTTY
	case ProgressModeAuto:
		if terminal {
			return ProgressModeTTY
		}
		return ProgressModePlain
	default:
		return ProgressModePlain
	}
}

// writeProgress renders a plain progress record for direct callers.
func writeProgress(w io.Writer, event ProgressEvent) error {
	return RenderProgress(w, event, ProgressModePlain, false, false)
}

type progressRenderer struct {
	w          io.Writer
	mode       ProgressMode
	terminal   bool
	quiet      bool
	keepOutput bool
	mu         sync.Mutex
	tail       []string
	rendered   int
}

func newProgressRenderer(options Options) *progressRenderer {
	return &progressRenderer{
		w: options.Progress, mode: options.ProgressMode,
		terminal: options.ProgressTerminal, quiet: options.Quiet,
		keepOutput: options.KeepRunOutput,
	}
}

// RenderProgress renders one typed build progress record in the selected mode.
func RenderProgress(w io.Writer, event ProgressEvent, mode ProgressMode, terminal, quiet bool) error {
	return (&progressRenderer{w: w, mode: mode, terminal: terminal, quiet: quiet}).render(event)
}

func (r *progressRenderer) render(event ProgressEvent) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w == nil {
		return nil
	}
	event = normalizeProgressEvent(event)
	if !validProgressType(event.Type) {
		return nil
	}
	if r.quiet && event.Type != ProgressTypeResult {
		return nil
	}
	mode := effectiveProgressMode(r.mode, r.terminal)
	if event.Type == ProgressTypeLog {
		return r.renderLog(event, mode)
	}
	if mode == ProgressModeTTY && !r.quiet {
		if event.Type == ProgressTypeStep && event.Outcome == ProgressOutcomeFailure {
			r.tail = nil
			r.rendered = 0
		} else if err := r.clearTail(); err != nil {
			return err
		}
	}
	var line string
	if r.quiet {
		line = progressLine(event)
	} else {
		switch mode {
		case ProgressModeRawJSON:
			data, err := marshalProgressEvent(event)
			if err != nil {
				return fmt.Errorf("encoding build progress: %w", err)
			}
			line = string(data)
		case ProgressModeTTY:
			line = ttyProgressLine(event)
		default:
			line = progressLine(event)
		}
	}
	return writeProgressLine(r.w, line)
}

func (r *progressRenderer) renderLog(event ProgressEvent, mode ProgressMode) error {
	if mode == ProgressModeRawJSON {
		data, err := marshalProgressEvent(progressLogRecord{
			Type: event.Type, Step: event.Step, Total: event.Total,
			Stream: event.Stream, Data: event.Data, Truncated: event.Truncated,
		})
		if err != nil {
			return fmt.Errorf("encoding build progress: %w", err)
		}
		return writeProgressLine(r.w, string(data))
	}
	if mode != ProgressModeTTY || r.keepOutput {
		return writeProgressLine(r.w, event.Data)
	}
	r.tail = append(r.tail, event.Data)
	if len(r.tail) > maxRunTailLines {
		r.tail = r.tail[len(r.tail)-maxRunTailLines:]
	}
	if err := r.clearRendered(); err != nil {
		return err
	}
	for _, line := range r.tail {
		if err := writeProgressLine(r.w, line); err != nil {
			return err
		}
	}
	r.rendered = len(r.tail)
	return nil
}

func (r *progressRenderer) clearTail() error {
	r.tail = nil
	return r.clearRendered()
}

func (r *progressRenderer) clearRendered() error {
	if r.rendered == 0 {
		return nil
	}
	escape := fmt.Sprintf("\x1b[%dA\x1b[J", r.rendered)
	r.rendered = 0
	return writeProgressRaw(r.w, escape)
}

func validProgressType(eventType string) bool {
	switch eventType {
	case ProgressTypePlan, ProgressTypeStep, ProgressTypeCache,
		ProgressTypeWarning, ProgressTypeResult, ProgressTypeLog:
		return true
	default:
		return false
	}
}

func ttyProgressLine(event ProgressEvent) string {
	line := progressLine(event)
	if line == "" {
		return ""
	}
	code := "36"
	switch event.Type {
	case ProgressTypeStep:
		code = "32"
		if event.Outcome == ProgressOutcomeFailure {
			code = "31"
		} else if event.Outcome == ProgressOutcomeSkipped {
			code = "33"
		}
	case ProgressTypeWarning:
		code = "33"
	case ProgressTypeResult:
		code = "1;32"
	}
	return "\x1b[" + code + "m" + line + "\x1b[0m"
}

func writeProgressLine(w io.Writer, line string) error {
	return writeProgressRaw(w, line+"\n")
}

func writeProgressRaw(w io.Writer, text string) error {
	data := []byte(text)
	written, err := w.Write(data)
	if err != nil {
		return fmt.Errorf("writing build progress: %w", err)
	}
	if written != len(data) {
		return fmt.Errorf("writing build progress: %w", io.ErrShortWrite)
	}
	return nil
}

// RenderResult renders the deferred-warning summary and final result record
// for callers that did not stream the result during Build.
func RenderResult(w io.Writer, result Result, mode ProgressMode, terminal, quiet bool) error {
	if w == nil {
		return nil
	}
	if !quiet {
		if message := deferredWarningSummary(result.Warnings); message != "" {
			if err := RenderProgress(w, ProgressEvent{
				Type: ProgressTypeWarning, Message: message,
			}, mode, terminal, quiet); err != nil {
				return err
			}
		}
	}
	return RenderProgress(w, ProgressEvent{
		Type: ProgressTypeResult, Identity: result.Identity,
		Digest: result.Image.Digest,
	}, mode, terminal, quiet)
}

func deferredWarningSummary(warnings []jailfile.Warning) string {
	deferred := 0
	for _, warning := range warnings {
		if warning.Phase > 0 && warning.Line > 0 && warning.Directive != "" {
			deferred++
		}
	}
	if deferred == 0 {
		return ""
	}
	return fmt.Sprintf(
		"%d deferred directive(s) were skipped; the resulting image may differ from a Docker build",
		deferred,
	)
}

func (s *buildSession) emitDeferredSummary() error {
	message := deferredWarningSummary(s.warnings)
	if message == "" {
		return nil
	}
	return s.emitProgress(ProgressEvent{Type: ProgressTypeWarning, Message: message})
}
