package lifecycle

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// addressReleaser removes a jail address from the loopback interface.
type addressReleaser interface {
	RemoveAddress(ctx context.Context, ifName, cidr string) error
}

// redirectReleaser removes the per-jail pf rules.
type redirectReleaser interface {
	RemoveRedirects(ctx context.Context, jailID string) error
}

// NetworkReleaser releases a jail's host network resources.
type NetworkReleaser interface {
	Release(ctx context.Context, target jail.Jail) error
}

// NetworkRelease removes pf rules, the loopback address and the allocations.
type NetworkRelease struct {
	addresses     addressReleaser
	redirects     redirectReleaser
	store         state.Store
	interfaceName string
	subnet        string
}

// NewNetworkRelease returns a release service.
func NewNetworkRelease(
	addresses addressReleaser,
	redirects redirectReleaser,
	store state.Store,
	interfaceName string,
	subnet string,
) *NetworkRelease {
	return &NetworkRelease{
		addresses:     addresses,
		redirects:     redirects,
		store:         store,
		interfaceName: interfaceName,
		subnet:        subnet,
	}
}

// Release removes the jail's pf rules and, when the address allocation still
// belongs to it, its loopback address. It then returns its address and port
// allocations to the pool. A failed host step leaves the state untouched.
func (r *NetworkRelease) Release(ctx context.Context, target jail.Jail) error {
	if r.redirects != nil && (target.NetworkMode != jail.NetworkModeVNET || len(target.Ports) > 0) {
		if err := r.redirects.RemoveRedirects(ctx, target.ID); err != nil {
			return fmt.Errorf("removing pf rules: %w", err)
		}
	}
	if r.store == nil {
		return r.removeHostAddress(ctx, target)
	}

	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return fmt.Errorf("loading allocations: %w", err)
	}
	ownsAddress := false
	for _, allocation := range ports.Addresses {
		if allocation.Address == target.Address && allocation.JailID == target.ID &&
			target.NetworkMode != jail.NetworkModeVNET {
			ownsAddress = true
			break
		}
	}
	if ownsAddress {
		if err := r.removeHostAddress(ctx, target); err != nil {
			return err
		}
	}

	addresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if allocation.JailID != target.ID {
			addresses = append(addresses, allocation)
		}
	}
	ports.Addresses = addresses
	allocations := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if allocation.JailID != target.ID {
			allocations = append(allocations, allocation)
		}
	}
	ports.Ports = allocations
	if err := r.store.SavePorts(ctx, ports); err != nil {
		return fmt.Errorf("saving released allocations: %w", err)
	}
	return nil
}

func (r *NetworkRelease) removeHostAddress(ctx context.Context, target jail.Jail) error {
	if target.Address == "" {
		return nil
	}
	prefix, err := netip.ParsePrefix(r.subnet)
	if err != nil {
		return fmt.Errorf("releasing address %s: %w", target.Address, err)
	}
	if r.interfaceName == "" {
		return fmt.Errorf("releasing address %s: no loopback interface configured", target.Address)
	}
	if r.addresses != nil {
		cidr := target.Address + "/" + strconv.Itoa(prefix.Bits())
		if err := r.addresses.RemoveAddress(ctx, r.interfaceName, cidr); err != nil {
			return fmt.Errorf("releasing address %s: %w", cidr, err)
		}
	}
	return nil
}
