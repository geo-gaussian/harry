//go:build darwin || freebsd

package command

import (
	"os"

	"golang.org/x/sys/unix"
)

func stdinIsTerminalOS() bool {
	_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TIOCGETA)
	return err == nil
}
