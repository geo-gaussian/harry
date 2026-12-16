package jailfile

import "fmt"

// Error reports a parse or validation failure with its source line, directive
// and reason. Phase is non-zero when the syntax belongs to a later phase.
type Error struct {
	Line      int
	Directive string
	Reason    string
	Phase     int
}

// Error implements error and always names the line and reason when known.
func (e *Error) Error() string {
	message := e.Reason
	if e.Directive != "" {
		message = e.Directive + ": " + message
	}
	if e.Phase > 0 {
		message = fmt.Sprintf("%s (Phase %d)", message, e.Phase)
	}
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, message)
	}
	return message
}

func errorAt(line int, directive, reason string) *Error {
	return &Error{Line: line, Directive: directive, Reason: reason}
}

func errorf(line int, directive, format string, args ...any) *Error {
	return &Error{Line: line, Directive: directive, Reason: fmt.Sprintf(format, args...)}
}

func phaseError(line int, directive, reason string, phase int) *Error {
	return &Error{Line: line, Directive: directive, Reason: reason, Phase: phase}
}

func phaseErrorf(line int, directive string, phase int, format string, args ...any) *Error {
	return &Error{Line: line, Directive: directive, Reason: fmt.Sprintf(format, args...), Phase: phase}
}
