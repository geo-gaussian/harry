//go:build !windows

package runner

import (
	"os/exec"
	"syscall"
)

// signalExitCode converts a signalled wait status to the conventional
// 128+signal shell status.
func signalExitCode(exitError *exec.ExitError) (int, bool) {
	status, _ := exitError.Sys().(syscall.WaitStatus)
	if !status.Signaled() {
		return 0, false
	}
	return 128 + int(status.Signal()), true
}
