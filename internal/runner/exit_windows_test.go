//go:build windows

package runner

import (
	"os/exec"
	"testing"
)

func TestSignalExitCode(t *testing.T) {
	code, ok := signalExitCode(&exec.ExitError{})
	if ok || code != 0 {
		t.Errorf("signalExitCode = %d, %v; want 0, false", code, ok)
	}
}
