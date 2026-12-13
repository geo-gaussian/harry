//go:build !darwin && !freebsd

package lifecycle

import "os"

func interactiveSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
