package lifecycle

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func parseSubnet(cidr string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("%w: subnet %q", ErrInvalidOptions, cidr)
	}
	return prefix.Masked(), nil
}

func allocateAddress(prefix netip.Prefix, requested string, allocated []state.AddressAllocation) (string, error) {
	used := make(map[string]bool, len(allocated))
	for _, allocation := range allocated {
		used[allocation.Address] = true
	}

	network := prefix.Masked().Addr()
	gateway := network.Next()
	broadcast := broadcastAddress(prefix)

	if requested != "" {
		address, err := netip.ParseAddr(requested)
		if err != nil || !address.Is4() || !prefix.Contains(address) ||
			address == network || address == gateway || address == broadcast {
			return "", fmt.Errorf("%w: %s", ErrAddressUnavailable, requested)
		}
		if used[address.String()] {
			return "", fmt.Errorf("%w: %s", ErrAddressUnavailable, requested)
		}
		return address.String(), nil
	}

	for address := gateway.Next(); address.IsValid() && address != broadcast; address = address.Next() {
		if !used[address.String()] {
			return address.String(), nil
		}
	}
	return "", ErrAddressExhausted
}

func broadcastAddress(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Masked().Addr().As4()
	value := binary.BigEndian.Uint32(bytes[:])
	hostBits := 32 - prefix.Bits()
	value |= uint32((uint64(1) << hostBits) - 1)
	var result [4]byte
	binary.BigEndian.PutUint32(result[:], value)
	return netip.AddrFrom4(result)
}

func numeric(value string) bool {
	if value == "" {
		return false
	}
	if _, err := strconv.Atoi(value); err != nil {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func newJailID() (string, error) {
	bytes := make([]byte, 5)
	if _, err := randRead(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func portBindings(allocations []state.PortAllocation) []jail.PortBinding {
	bindings := make([]jail.PortBinding, 0, len(allocations))
	for _, allocation := range allocations {
		bindings = append(bindings, jail.PortBinding{
			HostIP:   allocation.HostIP,
			HostPort: strconv.Itoa(allocation.HostPort),
			JailPort: strconv.Itoa(allocation.JailPort),
			Protocol: allocation.Protocol,
		})
	}
	return bindings
}

func redirectsFor(allocations []state.PortAllocation, address string) []network.Redirect {
	redirects := make([]network.Redirect, 0, len(allocations))
	for _, allocation := range allocations {
		redirects = append(redirects, network.Redirect{
			HostIP:   allocation.HostIP,
			HostPort: allocation.HostPort,
			JailIP:   address,
			JailPort: allocation.JailPort,
			Protocol: allocation.Protocol,
		})
	}
	return redirects
}

func jailAllowances(allocations []state.PortAllocation) []string {
	for _, allocation := range allocations {
		if allocation.JailPort < 1024 {
			return []string{"reserved_ports"}
		}
	}
	return nil
}
