//go:build windows

package runner

import "os/exec"

func signalExitCode(*exec.ExitError) (int, bool) {
	return 0, false
}
