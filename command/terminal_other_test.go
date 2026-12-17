//go:build !darwin && !freebsd

package command

import "testing"

func TestStdinIsTerminalOS(t *testing.T) {
	if stdinIsTerminalOS() {
		t.Error("stdinIsTerminalOS() = true on a platform without terminal detection")
	}
}
