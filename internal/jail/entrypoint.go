package jail

import (
	_ "embed"
	"strings"
)

const (
	// DefaultStartScript is the entry-point launcher inside the jail root.
	DefaultStartScript = "/.harry-potter-start"
	// DefaultExitFile receives the entry-point command's exit status.
	DefaultExitFile = "/.harry-potter-exit"
)

//go:embed templates/attached.sh
var attachedScriptTemplate []byte

//go:embed templates/start.sh.in
var startScriptTemplate string

// RenderAttachedScript returns the placeholder launcher used while an attached
// command runs through jexec. It keeps the jail alive without writing the
// workload's exit-status file.
func RenderAttachedScript() []byte {
	script := strings.Replace(string(attachedScriptTemplate), "{{EXIT_FILE}}", DefaultExitFile, 1)
	return []byte(script)
}

// RenderStartScript returns the shell script that runs an entry-point command
// and records its exit status in DefaultExitFile. The command is started by
// daemon(8) with its file descriptors closed, so jail(8) can return while the
// command keeps running.
func RenderStartScript(command []string) ([]byte, error) {
	return RenderStartScriptWith(command, LaunchOptions{})
}
