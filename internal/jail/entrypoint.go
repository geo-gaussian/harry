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

// RenderStartScript returns the shell script that runs an entry-point command
// and records its exit status in DefaultExitFile. The script redirects its
// standard streams so it cannot hold the caller's pipes open.
func RenderStartScript(command []string) ([]byte, error) {
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	for _, argument := range command {
		if hasControl(argument) {
			return nil, fmt.Errorf("%w: command arguments cannot contain control characters", ErrInvalidParams)
		}
	}

	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("exec </dev/null >/dev/null 2>&1\n")
	script.WriteString(strings.Join(shellQuoteAll(command), " "))
	script.WriteString("\nstatus=$?\n")
	script.WriteString("echo \"$status\" > " + DefaultExitFile + "\n")
	script.WriteString("exit \"$status\"\n")
	return []byte(script.String()), nil
}
