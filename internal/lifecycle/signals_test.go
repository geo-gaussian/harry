package lifecycle

import "testing"

func TestHoldInterrupts(t *testing.T) {
	stop := holdInterrupts()
	stop()
}
