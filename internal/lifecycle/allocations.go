package lifecycle

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func (r *Runner) ensureAllocations(ctx context.Context, record jail.Jail) ([]state.PortAllocation, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return nil, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading port allocations: %w", err)
	}
	changed := false
	if record.NetworkMode != jail.NetworkModeVNET {
		hasAddress := false
		for _, allocation := range ports.Addresses {
			if allocation.JailID == record.ID && allocation.Address == record.Address {
				hasAddress = true
				continue
			}
			if allocation.Address == record.Address && allocation.JailID != record.ID {
				return nil, fmt.Errorf("%w: %s", ErrAddressUnavailable, record.Address)
			}
		}
		if !hasAddress {
			ports.Addresses = append(ports.Addresses, state.AddressAllocation{
				Address: record.Address, JailID: record.ID, AllocatedAt: r.now().UTC(),
			})
			changed = true
		}
	}
	allocations := make([]state.PortAllocation, 0)
	usedPorts := make(map[string]bool, len(ports.Ports))
	for _, allocation := range ports.Ports {
		if allocation.JailID == record.ID {
			allocations = append(allocations, allocation)
			continue
		}
		usedPorts[portKey(allocation.HostIP, allocation.HostPort, allocation.Protocol)] = true
	}
	if len(allocations) == 0 {
		for _, binding := range record.Ports {
			allocation, err := allocationFromBinding(binding, record.ID, r.now().UTC())
			if err != nil {
				return nil, err
			}
			key := portKey(allocation.HostIP, allocation.HostPort, allocation.Protocol)
			if usedPorts[key] {
				return nil, fmt.Errorf("%w: host port %d/%s", state.ErrPortInUse, allocation.HostPort, allocation.Protocol)
			}
			usedPorts[key] = true
			allocations = append(allocations, allocation)
			ports.Ports = append(ports.Ports, allocation)
			changed = true
		}
	}
	if changed {
		if err := r.store.SavePorts(ctx, ports); err != nil {
			return nil, fmt.Errorf("reserving allocations for %s: %w", record.Address, err)
		}
	}
	return allocations, nil
}

func portKey(hostIP string, hostPort int, protocol string) string {
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	return hostIP + "/" + strconv.Itoa(hostPort) + "/" + protocol
}

func allocationFromBinding(binding jail.PortBinding, jailed string, now time.Time) (state.PortAllocation, error) {
	hostPort, err := strconv.Atoi(binding.HostPort)
	if err != nil || hostPort < 1 || hostPort > 65535 {
		return state.PortAllocation{}, fmt.Errorf("%w: host port %q", ErrInvalidOptions, binding.HostPort)
	}
	jailPort, err := strconv.Atoi(binding.JailPort)
	if err != nil || jailPort < 1 || jailPort > 65535 {
		return state.PortAllocation{}, fmt.Errorf("%w: jail port %q", ErrInvalidOptions, binding.JailPort)
	}
	protocol := binding.Protocol
	if protocol == "" {
		protocol = "tcp"
	}
	if protocol != "tcp" && protocol != "udp" {
		return state.PortAllocation{}, fmt.Errorf("%w: protocol %q", ErrInvalidOptions, protocol)
	}
	hostIP := binding.HostIP
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	return state.PortAllocation{
		HostIP: hostIP, HostPort: hostPort, JailPort: jailPort, Protocol: protocol,
		JailID: jailed, AllocatedAt: now,
	}, nil
}
