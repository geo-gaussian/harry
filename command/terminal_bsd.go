//go:build darwin || freebsd

package command

import (
	"os"

	"golang.org/x/sys/unix"
)

func terminalFile(file *os.File) bool {
	_, err := unix.IoctlGetTermios(int(file.Fd()), unix.TIOCGETA)
	return err == nil
}

func stdinIsTerminalOS() bool {
	return terminalFile(os.Stdin)
}

func stdoutIsTerminalOS() bool {
	return terminalFile(os.Stdout)
}
