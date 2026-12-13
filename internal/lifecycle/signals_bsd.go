//go:build darwin || freebsd

package lifecycle

import (
	"os"
	"syscall"
)

func interactiveSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGQUIT}
}
