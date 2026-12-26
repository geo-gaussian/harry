//go:build !darwin && !freebsd

package command

import "testing"

func TestStdinIsTerminalOS(t *testing.T) {
	if stdinIsTerminalOS() || stdoutIsTerminalOS() {
		t.Error("terminal detection = true on a platform without terminal detection")
	}
}
