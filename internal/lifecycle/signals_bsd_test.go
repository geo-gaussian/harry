//go:build darwin || freebsd

package lifecycle

import (
	"os"
	"reflect"
	"syscall"
	"testing"
)

func TestInteractiveSignals(t *testing.T) {
	want := []os.Signal{os.Interrupt, syscall.SIGQUIT}
	if got := interactiveSignals(); !reflect.DeepEqual(got, want) {
		t.Errorf("interactiveSignals() = %v, want %v", got, want)
	}
}
