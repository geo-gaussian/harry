package build

import (
	"fmt"
	"strings"
)

// Progress event types, cache decisions and outcomes.
const (
	ProgressTypePlan    = "plan"
	ProgressTypeStep    = "step"
	ProgressTypeCache   = "cache"
	ProgressTypeWarning = "warning"
	ProgressTypeResult  = "result"
	ProgressTypeLog     = "log"

	ProgressStreamStdout = "stdout"
	ProgressStreamStderr = "stderr"

	ProgressCacheHit     = "hit"
	ProgressCacheMiss    = "miss"
	ProgressCacheRebuild = "rebuild"

	ProgressOutcomeSuccess = "success"
	ProgressOutcomeFailure = "failure"
	ProgressOutcomeSkipped = "skipped"
)

const maxProgressText = 512

// ProgressEvent is one live build progress record. Optional fields are omitted
// when empty; summaries are redacted and bounded before emission.
type ProgressEvent struct {
	Type        string `json:"type"`
	Mode        string `json:"mode,omitempty"`
	Source      string `json:"source,omitempty"`
	Step        int    `json:"step,omitempty"`
	Total       int    `json:"total,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	Cache       string `json:"cache,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	Line        int    `json:"line,omitempty"`
	Directive   string `json:"directive,omitempty"`
	Phase       int    `json:"phase,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Message     string `json:"message,omitempty"`
	Identity    string `json:"identity,omitempty"`
	Digest      string `json:"digest,omitempty"`
	Stream      string `json:"stream,omitempty"`
	Data        string `json:"data,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

func (s *buildSession) emitProgress(event ProgressEvent) error {
	return RenderProgress(s.options.Progress, event, s.options.ProgressMode,
		s.options.ProgressTerminal, s.options.Quiet)
}

func normalizeProgressEvent(event ProgressEvent) ProgressEvent {
	event.Type = progressText(event.Type)
	event.Mode = progressText(event.Mode)
	event.Source = progressText(event.Source)
	event.Instruction = progressText(event.Instruction)
	event.Cache = progressText(event.Cache)
	event.Outcome = progressText(event.Outcome)
	event.Directive = progressText(event.Directive)
	event.Detail = progressText(event.Detail)
	event.Message = progressText(event.Message)
	event.Identity = progressText(event.Identity)
	event.Digest = progressText(event.Digest)
	event.Stream = progressText(event.Stream)
	if event.Type == ProgressTypeLog {
		event.Stream = normalizeLogStream(event.Stream)
		event.Data, event.Truncated = normalizeLogLine(event.Data, event.Truncated)
	} else {
		event.Stream = ""
		event.Data = ""
		event.Truncated = false
	}
	return event
}

func progressText(value string) string {
	trimmed := strings.TrimSpace(value)
	sanitized := strings.TrimSpace(strings.Map(func(char rune) rune {
		if char < 0x20 || char == 0x7f {
			return ' '
		}
		return char
	}, trimmed))
	runes := []rune(sanitized)
	if len(runes) > maxProgressText {
		return string(runes[:maxProgressText]) + "..."
	}
	return sanitized
}

func progressLine(event ProgressEvent) string {
	switch event.Type {
	case ProgressTypePlan:
		return fmt.Sprintf("using %s (%s mode)", event.Source, event.Mode)
	case ProgressTypeCache:
		return fmt.Sprintf("[%d/%d] %s (cache %s)",
			event.Step, event.Total, event.Instruction, event.Cache)
	case ProgressTypeStep:
		return fmt.Sprintf("[%d/%d] %s (%s)",
			event.Step, event.Total, event.Instruction, event.Outcome)
	case ProgressTypeWarning:
		switch {
		case event.Phase > 0 && event.Line > 0 && event.Directive != "":
			return fmt.Sprintf("warning: line %d: %s is deferred to Phase %d and was skipped",
				event.Line, event.Directive, event.Phase)
		case event.Line > 0:
			return fmt.Sprintf("warning: line %d: %s", event.Line, event.Message)
		default:
			return "warning: " + event.Message
		}
	case ProgressTypeResult:
		if event.Identity != "" {
			return "built " + event.Identity
		}
		return "built " + event.Digest
	default:
		return ""
	}
}

func progressCacheLabel(action CacheAction) string {
	switch action {
	case CacheReuse:
		return ProgressCacheHit
	case CacheRebuild:
		return ProgressCacheRebuild
	default:
		return ProgressCacheMiss
	}
}
