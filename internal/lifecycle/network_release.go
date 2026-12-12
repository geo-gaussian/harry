package lifecycle

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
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

// Release removes the jail's pf rules and address, then returns its address and
// port allocations to the pool. A failed host step leaves the state untouched.
func (r *NetworkRelease) Release(ctx context.Context, target jail.Jail) error {
	if r.redirects != nil {
		if err := r.redirects.RemoveRedirects(ctx, target.ID); err != nil {
			return fmt.Errorf("removing pf rules: %w", err)
		}
	}
	if target.Address != "" {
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
	}
	return r.releaseAllocations(ctx, target.ID)
}

func (r *NetworkRelease) releaseAllocations(ctx context.Context, jailID string) error {
	if r.store == nil {
		return nil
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
	addresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if allocation.JailID != jailID {
			addresses = append(addresses, allocation)
		}
	}
	ports.Addresses = addresses
	allocations := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if allocation.JailID != jailID {
			allocations = append(allocations, allocation)
		}
	}
	ports.Ports = allocations
	if err := r.store.SavePorts(ctx, ports); err != nil {
		return fmt.Errorf("saving released allocations: %w", err)
	}
	return nil
}
