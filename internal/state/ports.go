package state

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// Error classes reported by the port allocator.
var (
	// ErrInvalidPortAllocation reports a binding that cannot be reserved.
	ErrInvalidPortAllocation = errors.New("invalid port allocation")
	// ErrPortInUse reports a host tuple already held by another jail.
	ErrPortInUse = errors.New("host port is already allocated")
	// ErrPortsExhausted reports a range with no free host port.
	ErrPortsExhausted = errors.New("no free host port")
)

// AllocatePorts reserves bindings for jailID. A binding with host port 0
// selects the first free port in 1..65535. The caller appends the returned
// allocations to PortsFile.Ports. Repeating an allocation already held by the
// same jail is idempotent.
func AllocatePorts(existing []PortAllocation, bindings []jail.PortBinding, jailID string, now time.Time) ([]PortAllocation, error) {
	if !jailIDPattern.MatchString(jailID) {
		return nil, fmt.Errorf("%w: jail id %q", ErrInvalidPortAllocation, jailID)
	}

	byKey := make(map[string]PortAllocation, len(existing))
	for _, allocation := range existing {
		byKey[portAllocationKey(allocation.HostIP, allocation.HostPort, allocation.Protocol)] = allocation
	}

	allocations := make([]PortAllocation, 0, len(bindings))
	for _, binding := range bindings {
		hostIP := strings.TrimSpace(binding.HostIP)
		if hostIP == "" {
			hostIP = "0.0.0.0"
		}
		if ip := net.ParseIP(hostIP); ip == nil || ip.To4() == nil {
			return nil, fmt.Errorf("%w: host address %q is not IPv4", ErrInvalidPortAllocation, hostIP)
		}

		protocol := strings.ToLower(strings.TrimSpace(binding.Protocol))
		if protocol == "" {
			protocol = "tcp"
		}
		if !portProtocols[protocol] {
			return nil, fmt.Errorf("%w: unknown protocol %q", ErrInvalidPortAllocation, protocol)
		}

		hostPort, err := allocationPort(binding.HostPort, true)
		if err != nil {
			return nil, err
		}
		jailPort, err := allocationPort(binding.JailPort, false)
		if err != nil {
			return nil, err
		}
		if hostPort == 0 {
			hostPort, err = NextFreePort(append(existing, allocations...), hostIP, protocol, 1, 65535)
			if err != nil {
				return nil, err
			}
		}

		key := portAllocationKey(hostIP, hostPort, protocol)
		if owner, ok := byKey[key]; ok {
			if owner.JailID == jailID && owner.JailPort == jailPort {
				continue
			}
			return nil, fmt.Errorf("%w: %s:%d/%s is held by jail %s",
				ErrPortInUse, hostIP, hostPort, protocol, owner.JailID)
		}

		allocation := PortAllocation{
			HostIP:      hostIP,
			HostPort:    hostPort,
			JailPort:    jailPort,
			Protocol:    protocol,
			JailID:      jailID,
			AllocatedAt: now.UTC(),
		}
		allocations = append(allocations, allocation)
		byKey[key] = allocation
	}
	return allocations, nil
}

// NextFreePort returns the first host port in low..high not allocated for
// hostIP and protocol.
func NextFreePort(existing []PortAllocation, hostIP, protocol string, low, high int) (int, error) {
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	if ip := net.ParseIP(hostIP); ip == nil || ip.To4() == nil {
		return 0, fmt.Errorf("%w: host address %q is not IPv4", ErrInvalidPortAllocation, hostIP)
	}
	if !portProtocols[protocol] {
		return 0, fmt.Errorf("%w: unknown protocol %q", ErrInvalidPortAllocation, protocol)
	}
	if low < 1 || high > 65535 || low > high {
		return 0, fmt.Errorf("%w: port range %d..%d", ErrInvalidPortAllocation, low, high)
	}

	used := make(map[int]bool, len(existing))
	for _, allocation := range existing {
		if allocation.HostIP == hostIP && allocation.Protocol == protocol {
			used[allocation.HostPort] = true
		}
	}
	for port := low; port <= high; port++ {
		if !used[port] {
			return port, nil
		}
	}
	return 0, fmt.Errorf("%w: %s:%s has no free port in %d..%d",
		ErrPortsExhausted, hostIP, protocol, low, high)
}

func allocationPort(value string, allowZero bool) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("%w: empty port", ErrInvalidPortAllocation)
	}
	port, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not a number", ErrInvalidPortAllocation, value)
	}
	minimum := 1
	if allowZero {
		minimum = 0
	}
	if port < minimum || port > 65535 {
		return 0, fmt.Errorf("%w: port %d is outside %d..65535", ErrInvalidPortAllocation, port, minimum)
	}
	return port, nil
}

func portAllocationKey(hostIP string, hostPort int, protocol string) string {
	return fmt.Sprintf("%s/%d/%s", hostIP, hostPort, protocol)
}
