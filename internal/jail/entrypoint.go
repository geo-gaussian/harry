package jail

import (
	"fmt"
	"strings"
)

const (
	// DefaultStartScript is the entry-point launcher inside the jail root.
	DefaultStartScript = "/.harry-potter-start"
	// DefaultExitFile receives the entry-point command's exit status.
	DefaultExitFile = "/.harry-potter-exit"
)

// RenderAttachedScript returns the placeholder launcher used while an attached
// command runs through jexec. It keeps the jail alive without writing the
// workload's exit-status file.
func RenderAttachedScript() []byte {
	inner := "while :; do sleep 3600; done"
	return []byte("#!/bin/sh\n" +
		"exec </dev/null >/dev/null 2>&1\n" +
		"/usr/sbin/daemon -f /bin/sh -c " + shellQuote(inner) + "\n")
}

// RenderStartScript returns the shell script that runs an entry-point command
// and records its exit status in DefaultExitFile. The command is started by
// daemon(8) with its file descriptors closed, so jail(8) can return while the
// command keeps running.
func RenderStartScript(command []string) ([]byte, error) {
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	for _, argument := range command {
		if hasControl(argument) {
			return nil, fmt.Errorf("%w: command arguments cannot contain control characters", ErrInvalidParams)
		}
	}

	inner := strings.Join(shellQuoteAll(command), " ") +
		"; status=$?; echo \"$status\" > " + DefaultExitFile + "; exit \"$status\""
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("exec </dev/null >/dev/null 2>&1\n")
	script.WriteString("/usr/sbin/daemon -f /bin/sh -c " + shellQuote(inner) + "\n")
	return []byte(script.String()), nil
}
