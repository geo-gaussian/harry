//go:build !darwin && !freebsd

package command

func stdinIsTerminalOS() bool {
	return false
}

func stdoutIsTerminalOS() bool {
	return false
}
