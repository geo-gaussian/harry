package build

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

var marshalProgressEvent = json.Marshal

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

// RenderProgress renders one typed build progress record in the selected mode.
func RenderProgress(w io.Writer, event ProgressEvent, mode ProgressMode, terminal, quiet bool) error {
	if w == nil {
		return nil
	}
	event = normalizeProgressEvent(event)
	if !validProgressType(event.Type) {
		return nil
	}
	if quiet && event.Type != ProgressTypeResult {
		return nil
	}
	var line string
	if quiet {
		line = progressLine(event)
	} else {
		switch effectiveProgressMode(mode, terminal) {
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
	return writeProgressLine(w, line)
}

func validProgressType(eventType string) bool {
	switch eventType {
	case ProgressTypePlan, ProgressTypeStep, ProgressTypeCache,
		ProgressTypeWarning, ProgressTypeResult:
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
	data := []byte(line + "\n")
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
