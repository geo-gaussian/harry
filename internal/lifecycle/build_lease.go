package lifecycle

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/state"
)

type buildAddressManager interface {
	AddAddress(ctx context.Context, ifName, cidr string) error
	RemoveAddress(ctx context.Context, ifName, cidr string) error
}

// BuildAddressLease allocates ephemeral build addresses from the configured
// loopback subnet and applies/removes them through the loopback seam.
type BuildAddressLease struct {
	store         state.Store
	addresses     buildAddressManager
	interfaceName string
	subnet        string
}

// NewBuildAddressLease returns the ephemeral build address leaser.
func NewBuildAddressLease(store state.Store, addresses buildAddressManager, interfaceName, subnet string) *BuildAddressLease {
	return &BuildAddressLease{
		store: store, addresses: addresses, interfaceName: interfaceName, subnet: subnet,
	}
}

// Acquire allocates an address outside recorded jail and build allocations and
// adds it to the configured loopback interface.
func (l *BuildAddressLease) Acquire(ctx context.Context, _ string) (string, error) {
	prefix, err := parseSubnet(l.subnet)
	if err != nil {
		return "", fmt.Errorf("allocating build address: %w", err)
	}
	if strings.TrimSpace(l.interfaceName) == "" {
		return "", fmt.Errorf("allocating build address: loopback interface is required")
	}
	ports, err := l.store.LoadPorts(ctx)
	if err != nil {
		return "", fmt.Errorf("loading port allocations: %w", err)
	}
	builds, err := l.store.LoadBuilds(ctx)
	if err != nil {
		return "", fmt.Errorf("loading build transactions: %w", err)
	}
	allocated := append([]state.AddressAllocation(nil), ports.Addresses...)
	for _, record := range builds.Builds {
		if record.Address != "" {
			allocated = append(allocated, state.AddressAllocation{Address: record.Address, JailID: record.ID})
		}
	}
	address, err := allocateAddress(prefix, "", allocated)
	if err != nil {
		return "", fmt.Errorf("allocating build address: %w", err)
	}
	cidr := address + "/" + strconv.Itoa(prefix.Bits())
	if l.addresses != nil {
		if err := l.addresses.AddAddress(ctx, l.interfaceName, cidr); err != nil {
			return "", fmt.Errorf("adding build address %s: %w", cidr, err)
		}
	}
	return address, nil
}

// Release removes the ephemeral build address from the loopback interface.
func (l *BuildAddressLease) Release(ctx context.Context, _ string, address string) error {
	prefix, err := parseSubnet(l.subnet)
	if err != nil {
		return fmt.Errorf("releasing build address %s: %w", address, err)
	}
	if strings.TrimSpace(l.interfaceName) == "" {
		return fmt.Errorf("releasing build address %s: loopback interface is required", address)
	}
	if l.addresses == nil {
		return nil
	}
	cidr := address + "/" + strconv.Itoa(prefix.Bits())
	if err := l.addresses.RemoveAddress(ctx, l.interfaceName, cidr); err != nil {
		return fmt.Errorf("releasing build address %s: %w", cidr, err)
	}
	return nil
}
