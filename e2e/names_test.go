//go:build freebsd

package e2e

import (
	"strconv"
	"strings"
	"testing"
)

func TestLoopbackNameStaysBelowTheInterfaceLimit(t *testing.T) {
	for slot := 0; slot < 200; slot++ {
		name := loopbackName(slot)
		if !strings.HasPrefix(name, "lo") {
			t.Fatalf("loopbackName(%d) = %q, want a lo interface", slot, name)
		}
		unit, err := strconv.Atoi(strings.TrimPrefix(name, "lo"))
		if err != nil {
			t.Fatalf("loopbackName(%d) = %q: %v", slot, name, err)
		}
		if unit > maxInterfaceUnit {
			t.Errorf("loopbackName(%d) = %q, unit %d exceeds %d", slot, name, unit, maxInterfaceUnit)
		}
		if len(name) >= 16 {
			t.Errorf("loopbackName(%d) = %q, length %d exceeds IFNAMSIZ", slot, name, len(name))
		}
	}
}
