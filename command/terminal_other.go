//go:build !darwin && !freebsd

package command

func stdinIsTerminalOS() bool {
	return false
}
