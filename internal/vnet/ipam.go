package vnet

import (
	"fmt"
	"net/netip"
)

// AllowedPrefix returns the address range eligible for allocation.
func AllowedPrefix(network NetworkRecord) (netip.Prefix, error) {
	parsed, err := parseNetwork(network)
	if err != nil {
		return netip.Prefix{}, err
	}
	return parsed.allowed, nil
}

// AllocateAddress selects the lowest free usable address in the network range,
// skipping network, gateway, broadcast and leased or member addresses.
func AllocateAddress(network NetworkRecord, leases []AddressLease) (string, error) {
	if err := ValidateNetwork(network); err != nil {
		return "", err
	}
	if err := ValidateLeases(network, leases); err != nil {
		return "", err
	}
	parsed, _ := parseNetwork(network)
	used := make(map[string]struct{}, len(leases)+len(network.Memberships))
	for _, lease := range leases {
		used[lease.Address] = struct{}{}
	}
	for _, membership := range network.Memberships {
		used[membership.IPAddress] = struct{}{}
	}
	last := lastAddr(parsed.allowed)
	start := parsed.allowed.Masked().Addr().Next()
	for address := start; address.IsValid() && address.Compare(last) < 0; address = address.Next() {
		if !parsed.reserved(address) {
			if _, exists := used[address.String()]; !exists {
				return address.String(), nil
			}
		}
	}
	return "", fmt.Errorf("%w: %s", ErrAddressExhausted, parsed.allowed)
}

// ValidateStaticAddress validates a requested static address and checks that it
// does not collide with an existing lease or member.
func ValidateStaticAddress(
	network NetworkRecord, address string, ownerUID uint32, leases []AddressLease,
) error {
	if err := ValidateNetwork(network); err != nil {
		return err
	}
	if err := ValidateLeases(network, leases); err != nil {
		return err
	}
	parsed, _ := parseNetwork(network)
	parsedAddress, err := parseAddress(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMembership, err)
	}
	if err := validateUsable(parsed, parsedAddress); err != nil {
		return err
	}
	for _, lease := range leases {
		if lease.Address != address {
			continue
		}
		if lease.OwnerUID != ownerUID {
			return fmt.Errorf("%w: %s belongs to uid %d", ErrAddressInUse, address, lease.OwnerUID)
		}
		return fmt.Errorf("%w: %s", ErrAddressInUse, address)
	}
	for _, membership := range network.Memberships {
		if membership.IPAddress == address {
			return fmt.Errorf("%w: %s", ErrAddressInUse, address)
		}
	}
	return nil
}
