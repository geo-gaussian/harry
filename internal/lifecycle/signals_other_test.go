//go:build !darwin && !freebsd

package lifecycle

import (
	"os"
	"reflect"
	"testing"
)

func TestInteractiveSignals(t *testing.T) {
	want := []os.Signal{os.Interrupt}
	if got := interactiveSignals(); !reflect.DeepEqual(got, want) {
		t.Errorf("interactiveSignals() = %v, want %v", got, want)
	}
}
