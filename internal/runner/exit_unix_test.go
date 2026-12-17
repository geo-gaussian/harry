//go:build !windows

package runner

import (
	"errors"
	"os/exec"
	"testing"
)

func TestSignalExitCode(t *testing.T) {
	signalled := exec.Command("/bin/sh", "-c", "kill -TERM $$")
	err := signalled.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("signal command error = %v, want *exec.ExitError", err)
	}
	code, ok := signalExitCode(exitErr)
	if !ok || code != 143 {
		t.Errorf("signalExitCode(signalled) = %d, %v; want 143, true", code, ok)
	}

	plain := exec.Command("/bin/sh", "-c", "exit 3")
	err = plain.Run()
	if !errors.As(err, &exitErr) {
		t.Fatalf("plain command error = %v, want *exec.ExitError", err)
	}
	code, ok = signalExitCode(exitErr)
	if ok || code != 0 {
		t.Errorf("signalExitCode(plain) = %d, %v; want 0, false", code, ok)
	}
}
