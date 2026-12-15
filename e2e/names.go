//go:build freebsd

package e2e

import (
	"fmt"
	"os"
)

// maxInterfaceUnit is FreeBSD's historical interface unit limit, IF_MAXUNIT
// in <net/if.h>. Allocating a unit above it fails with ENOSPC.
const maxInterfaceUnit = 0x7fff

// loopbackName returns a loopback interface name with a unit below
// maxInterfaceUnit. The E2E process PID can exceed the usable range on a
// long-running guest, so it is folded into a bounded slot and the caller's
// offset is added.
func loopbackName(slot int) string {
	base := 1000 + (os.Getpid()%2000)*10
	return fmt.Sprintf("lo%d", base+slot)
}
