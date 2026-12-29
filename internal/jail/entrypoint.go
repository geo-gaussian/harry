package jail

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultStartScript is the entry-point launcher inside the jail root.
	DefaultStartScript = "/.harry-start"
	// DefaultExitFile receives the entry-point command's exit status.
	DefaultExitFile = "/.harry-exit"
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

// WriteStartScript writes the entry-point launcher beneath a jail mountpoint.
func WriteStartScript(root string, script []byte) error {
	if root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root || hasControl(root) {
		return fmt.Errorf("%w: start script root %q must be a clean absolute path", ErrInvalidParams, root)
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("opening jail root %s: %w", root, err)
	}
	defer func() { _ = opened.Close() }()
	name := strings.TrimPrefix(DefaultStartScript, "/")
	if err := opened.WriteFile(name, script, 0o700); err != nil {
		return fmt.Errorf("writing start script beneath %s: %w", root, err)
	}
	return nil
}
