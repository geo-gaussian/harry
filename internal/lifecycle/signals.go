package lifecycle

import (
	"os"
	"os/signal"
)

// holdInterrupts keeps the CLI alive while an attached child receives terminal
// interrupts. The child is in the same process group, so it still receives
// Ctrl-C and Ctrl-\\; the parent waits for it and then runs the cleanup path.
func holdInterrupts() func() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, interactiveSignals()...)
	return func() {
		signal.Stop(signals)
	}
}
