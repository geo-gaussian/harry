package state

import (
	"encoding/binary"
	"net/netip"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

var (
	networkIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)
	epairPattern     = regexp.MustCompile(`^hv[0-9a-f]{8}[ab]$`)
)

type endpointIndex struct {
	addresses map[string]bool
	epairs    map[string]bool
}

func newEndpointIndex() *endpointIndex {
	return &endpointIndex{addresses: map[string]bool{}, epairs: map[string]bool{}}
}

func validateJailNetworks(path string, record jail.Jail, index *endpointIndex) error {
	switch record.NetworkMode {
	case jail.NetworkModeVNET:
		if len(record.Networks) == 0 {
			return corrupt(path, "jail %q network mode %q requires a network endpoint",
				record.ID, record.NetworkMode)
		}
	case jail.NetworkLoopbackAlias:
		if len(record.Networks) != 0 {
			return corrupt(path, "jail %q loopback-alias record cannot contain VNET endpoints", record.ID)
		}
		return nil
	}
	networks := make(map[string]bool, len(record.Networks))
	for _, endpoint := range record.Networks {
		if err := validateEndpoint(path, record.ID, endpoint); err != nil {
			return err
		}
		if networks[endpoint.NetworkID] {
			return corrupt(path, "jail %q has duplicate membership for network %q",
				record.ID, endpoint.NetworkID)
		}
		networks[endpoint.NetworkID] = true
		if index.addresses[endpoint.IPAddress] {
			return corrupt(path, "endpoint address %q appears more than once", endpoint.IPAddress)
		}
		index.addresses[endpoint.IPAddress] = true
		if index.epairs[endpoint.EpairHost] || index.epairs[endpoint.EpairJail] {
			return corrupt(path, "jail %q endpoint epair names %q/%q appear more than once",
				record.ID, endpoint.EpairHost, endpoint.EpairJail)
		}
		index.epairs[endpoint.EpairHost] = true
		index.epairs[endpoint.EpairJail] = true
	}
	return nil
}

func validateEndpoint(path, jailID string, endpoint jail.NetworkEndpoint) error {
	if !networkIDPattern.MatchString(endpoint.NetworkID) {
		return corrupt(path, "jail %q endpoint network id %q must be ten lowercase hex",
			jailID, endpoint.NetworkID)
	}
	if len(endpoint.NetworkName) == 0 || len(endpoint.NetworkName) > 64 ||
		!jailNamePattern.MatchString(endpoint.NetworkName) {
		return corrupt(path, "jail %q endpoint has an invalid network name %q", jailID, endpoint.NetworkName)
	}
	if !epairPattern.MatchString(endpoint.EpairHost) || !strings.HasSuffix(endpoint.EpairHost, "a") ||
		!epairPattern.MatchString(endpoint.EpairJail) || !strings.HasSuffix(endpoint.EpairJail, "b") ||
		endpoint.EpairHost[:len(endpoint.EpairHost)-1] != endpoint.EpairJail[:len(endpoint.EpairJail)-1] {
		return corrupt(path, "jail %q endpoint epair names %q/%q are not a paired hv<8hex>a/b set",
			jailID, endpoint.EpairHost, endpoint.EpairJail)
	}
	address, err := netip.ParseAddr(endpoint.IPAddress)
	if err != nil || !address.Is4() || address.String() != endpoint.IPAddress ||
		address.IsUnspecified() || address.IsLoopback() || address.IsLinkLocalUnicast() ||
		address.IsMulticast() || address == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return corrupt(path, "jail %q endpoint address %q is not a usable IPv4 address",
			jailID, endpoint.IPAddress)
	}
	aliases := make(map[string]bool, len(endpoint.Aliases))
	for _, alias := range endpoint.Aliases {
		if len(alias) == 0 || len(alias) > 63 || !jailNamePattern.MatchString(alias) {
			return corrupt(path, "jail %q endpoint alias %q is invalid", jailID, alias)
		}
		if aliases[alias] {
			return corrupt(path, "jail %q endpoint alias %q appears more than once", jailID, alias)
		}
		aliases[alias] = true
	}
	return nil
}

// ValidateNetworks checks every VNET endpoint against the owning managed
// network, including name agreement, subnet/range membership and reservation.
func (f JailsFile) ValidateNetworks(path string, networks []vnet.NetworkRecord) error {
	if err := f.validate(path); err != nil {
		return err
	}
	byID := make(map[string]vnet.NetworkRecord, len(networks))
	for _, network := range networks {
		byID[network.ID] = network
	}
	for _, record := range f.Jails {
		for _, endpoint := range record.Networks {
			network, ok := byID[endpoint.NetworkID]
			if !ok {
				return corrupt(path, "jail %q endpoint references unknown network %q",
					record.ID, endpoint.NetworkID)
			}
			if network.Name != endpoint.NetworkName {
				return corrupt(path, "jail %q endpoint network name %q does not match %q",
					record.ID, endpoint.NetworkName, network.Name)
			}
			if err := vnet.ValidateNetwork(network); err != nil {
				return corrupt(path, "jail %q endpoint network %q is invalid: %v",
					record.ID, endpoint.NetworkID, err)
			}
			if !addressInNetwork(network, endpoint.IPAddress) {
				return corrupt(path, "jail %q endpoint address %q is outside network %q",
					record.ID, endpoint.IPAddress, endpoint.NetworkID)
			}
		}
	}
	return nil
}

func addressInNetwork(network vnet.NetworkRecord, value string) bool {
	subnet, _ := netip.ParsePrefix(network.Subnet)
	gateway, _ := netip.ParseAddr(network.Gateway)
	address, _ := netip.ParseAddr(value)
	if !subnet.Contains(address) || address == subnet.Masked().Addr() ||
		address == lastPrefixAddress(subnet) || address == gateway {
		return false
	}
	if network.IPRange == "" {
		return true
	}
	allowed, _ := netip.ParsePrefix(network.IPRange)
	return allowed.Contains(address) && address != allowed.Masked().Addr() &&
		address != lastPrefixAddress(allowed)
}

func lastPrefixAddress(prefix netip.Prefix) netip.Addr {
	raw := prefix.Masked().Addr().As4()
	value := binary.BigEndian.Uint32(raw[:]) | uint32((uint64(1)<<uint(32-prefix.Bits()))-1)
	var last [4]byte
	binary.BigEndian.PutUint32(last[:], value)
	return netip.AddrFrom4(last)
}
