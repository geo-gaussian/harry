//go:build darwin || freebsd

package command

import "testing"

func TestStdinIsTerminalOS(t *testing.T) {
	_ = stdinIsTerminalOS()
	_ = stdoutIsTerminalOS()
}
