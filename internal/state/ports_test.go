package state

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

const (
	testJailID  = "a1b2c3d4e5"
	otherJailID = "ffffffffff"
)

func testPortBinding(hostIP, hostPort, jailPort, protocol string) jail.PortBinding {
	return jail.PortBinding{HostIP: hostIP, HostPort: hostPort, JailPort: jailPort, Protocol: protocol}
}

func testPortAllocation(hostIP string, hostPort, jailPort int, protocol, jailID string) PortAllocation {
	return PortAllocation{
		HostIP: hostIP, HostPort: hostPort, JailPort: jailPort,
		Protocol: protocol, JailID: jailID,
	}
}

func TestAllocatePortsReservesExplicitPorts(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.FixedZone("test", 3600))
	allocations, err := AllocatePorts(nil, []jail.PortBinding{
		testPortBinding("0.0.0.0", "8080", "80", "tcp"),
		testPortBinding("127.0.0.1", "8081", "80", "udp"),
	}, testJailID, now)
	if err != nil {
		t.Fatalf("AllocatePorts error: %v", err)
	}
	if len(allocations) != 2 {
		t.Fatalf("allocations = %+v, want two", allocations)
	}
	if allocations[0].HostPort != 8080 || allocations[0].JailPort != 80 || allocations[0].Protocol != "tcp" {
		t.Errorf("allocation[0] = %+v", allocations[0])
	}
	if allocations[1].HostIP != "127.0.0.1" || allocations[1].Protocol != "udp" {
		t.Errorf("allocation[1] = %+v", allocations[1])
	}
	if allocations[0].JailID != testJailID || !allocations[0].AllocatedAt.Equal(now.UTC()) {
		t.Errorf("allocation[0] = %+v", allocations[0])
	}
}

func TestAllocatePortsDefaultsHostAndProtocol(t *testing.T) {
	allocations, err := AllocatePorts(nil, []jail.PortBinding{
		testPortBinding("", "8080", "80", ""),
	}, testJailID, time.Now())
	if err != nil {
		t.Fatalf("AllocatePorts error: %v", err)
	}
	if len(allocations) != 1 || allocations[0].HostIP != "0.0.0.0" || allocations[0].Protocol != "tcp" {
		t.Errorf("allocations = %+v", allocations)
	}
}

func TestAllocatePortsRejectsAConflict(t *testing.T) {
	existing := []PortAllocation{testPortAllocation("0.0.0.0", 8080, 80, "tcp", otherJailID)}
	_, err := AllocatePorts(existing, []jail.PortBinding{
		testPortBinding("0.0.0.0", "8080", "80", "tcp"),
	}, testJailID, time.Now())
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("AllocatePorts error = %v, want ErrPortInUse", err)
	}
	if !strings.Contains(err.Error(), otherJailID) {
		t.Errorf("error %q does not name the owner", err)
	}
}

func TestAllocatePortsIsIdempotentForTheSameJail(t *testing.T) {
	existing := []PortAllocation{testPortAllocation("0.0.0.0", 8080, 80, "tcp", testJailID)}
	allocations, err := AllocatePorts(existing, []jail.PortBinding{
		testPortBinding("0.0.0.0", "8080", "80", "tcp"),
	}, testJailID, time.Now())
	if err != nil {
		t.Fatalf("AllocatePorts error: %v", err)
	}
	if len(allocations) != 0 {
		t.Errorf("allocations = %+v, want none", allocations)
	}
}

func TestAllocatePortsRejectsAChangedSameJailPort(t *testing.T) {
	existing := []PortAllocation{testPortAllocation("0.0.0.0", 8080, 80, "tcp", testJailID)}
	_, err := AllocatePorts(existing, []jail.PortBinding{
		testPortBinding("0.0.0.0", "8080", "81", "tcp"),
	}, testJailID, time.Now())
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("AllocatePorts error = %v, want ErrPortInUse", err)
	}
}

func TestAllocatePortsSelectsFreePorts(t *testing.T) {
	existing := []PortAllocation{testPortAllocation("0.0.0.0", 1, 80, "tcp", otherJailID)}
	allocations, err := AllocatePorts(existing, []jail.PortBinding{
		testPortBinding("0.0.0.0", "0", "80", "tcp"),
		testPortBinding("0.0.0.0", "0", "81", "tcp"),
	}, testJailID, time.Now())
	if err != nil {
		t.Fatalf("AllocatePorts error: %v", err)
	}
	if len(allocations) != 2 || allocations[0].HostPort != 2 || allocations[1].HostPort != 3 {
		t.Errorf("allocations = %+v, want ports 2 and 3", allocations)
	}
}

func TestAllocatePortsReportsExhaustion(t *testing.T) {
	existing := make([]PortAllocation, 0, 65535)
	for port := 1; port <= 65535; port++ {
		existing = append(existing, testPortAllocation("0.0.0.0", port, 80, "tcp", otherJailID))
	}
	_, err := AllocatePorts(existing, []jail.PortBinding{
		testPortBinding("0.0.0.0", "0", "80", "tcp"),
	}, testJailID, time.Now())
	if !errors.Is(err, ErrPortsExhausted) {
		t.Fatalf("AllocatePorts error = %v, want ErrPortsExhausted", err)
	}
}

func TestAllocatePortsRejectsAConflictWithinOneCall(t *testing.T) {
	_, err := AllocatePorts(nil, []jail.PortBinding{
		testPortBinding("0.0.0.0", "8080", "80", "tcp"),
		testPortBinding("0.0.0.0", "8080", "81", "tcp"),
	}, testJailID, time.Now())
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("AllocatePorts error = %v, want ErrPortInUse", err)
	}
}

func TestAllocatePortsRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name     string
		jailID   string
		bindings []jail.PortBinding
	}{
		{
			name:     "invalid jail id",
			jailID:   "bad",
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "8080", "80", "tcp")},
		},
		{
			name:     "invalid host address",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("nope", "8080", "80", "tcp")},
		},
		{
			name:     "unknown protocol",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "8080", "80", "icmp")},
		},
		{
			name:     "empty host port",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "", "80", "tcp")},
		},
		{
			name:     "invalid host port",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "abc", "80", "tcp")},
		},
		{
			name:     "host port too high",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "65536", "80", "tcp")},
		},
		{
			name:     "empty jail port",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "8080", "", "tcp")},
		},
		{
			name:     "jail port zero",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "8080", "0", "tcp")},
		},
		{
			name:     "invalid jail port",
			jailID:   testJailID,
			bindings: []jail.PortBinding{testPortBinding("0.0.0.0", "8080", "abc", "tcp")},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := AllocatePorts(nil, testCase.bindings, testCase.jailID, time.Now()); !errors.Is(
				err,
				ErrInvalidPortAllocation,
			) {
				t.Fatalf("AllocatePorts error = %v, want ErrInvalidPortAllocation", err)
			}
		})
	}
}

func TestNextFreePort(t *testing.T) {
	existing := []PortAllocation{
		testPortAllocation("0.0.0.0", 1, 80, "tcp", otherJailID),
		testPortAllocation("0.0.0.0", 2, 81, "tcp", otherJailID),
	}
	port, err := NextFreePort(existing, "0.0.0.0", "tcp", 1, 3)
	if err != nil {
		t.Fatalf("NextFreePort error: %v", err)
	}
	if port != 3 {
		t.Errorf("port = %d, want 3", port)
	}

	port, err = NextFreePort(existing, "127.0.0.1", "tcp", 1, 2)
	if err != nil {
		t.Fatalf("NextFreePort for another host error: %v", err)
	}
	if port != 1 {
		t.Errorf("port = %d, want 1 for the other host", port)
	}

	port, err = NextFreePort(existing, "", "udp", 1, 1)
	if err != nil {
		t.Fatalf("NextFreePort with a default host error: %v", err)
	}
	if port != 1 {
		t.Errorf("port = %d, want 1 for udp", port)
	}

	if _, err := NextFreePort(existing, "0.0.0.0", "tcp", 1, 2); !errors.Is(err, ErrPortsExhausted) {
		t.Fatalf("NextFreePort error = %v, want ErrPortsExhausted", err)
	}
}

func TestNextFreePortRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name     string
		hostIP   string
		protocol string
		low      int
		high     int
	}{
		{name: "invalid host", hostIP: "nope", protocol: "tcp", low: 1, high: 2},
		{name: "unknown protocol", hostIP: "0.0.0.0", protocol: "icmp", low: 1, high: 2},
		{name: "low too small", hostIP: "0.0.0.0", protocol: "tcp", low: 0, high: 2},
		{name: "high too large", hostIP: "0.0.0.0", protocol: "tcp", low: 1, high: 65536},
		{name: "reversed range", hostIP: "0.0.0.0", protocol: "tcp", low: 3, high: 2},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := NextFreePort(nil, testCase.hostIP, testCase.protocol, testCase.low, testCase.high); !errors.Is(
				err,
				ErrInvalidPortAllocation,
			) {
				t.Fatalf("NextFreePort error = %v, want ErrInvalidPortAllocation", err)
			}
		})
	}
}
