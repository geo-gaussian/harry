package vnet

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// Error classes reported by network validation and allocation.
var (
	ErrInvalidNetwork    = errors.New("invalid network")
	ErrInvalidMembership = errors.New("invalid network membership")
	ErrInvalidLease      = errors.New("invalid address lease")
	ErrUnsupportedOption = errors.New("unsupported network option")
	ErrOverlap           = errors.New("network overlaps an existing subnet or route")
	ErrDuplicateNetwork  = errors.New("duplicate network name or id")
	ErrUnmanagedSubnet   = errors.New("subnet is not in a managed network range")
	ErrAddressReserved   = errors.New("address is reserved")
	ErrAddressInUse      = errors.New("address is already in use")
	ErrAddressExhausted  = errors.New("network address range is exhausted")
)

var (
	idPattern    = regexp.MustCompile(`^[0-9a-f]{10}$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	reservedCIDR = []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("0.0.0.0/8"),
	}
)

// BridgeName returns the deterministic bridge interface name for a network.
func BridgeName(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("%w: network id %q must be ten lowercase hex", ErrInvalidNetwork, id)
	}
	return "harry" + id[:8], nil
}

// EpairNames returns the deterministic host and jail epair names for a
// membership.
func EpairNames(membershipID string) (string, string, error) {
	if !idPattern.MatchString(membershipID) {
		return "", "", fmt.Errorf("%w: membership id %q must be ten lowercase hex",
			ErrInvalidMembership, membershipID)
	}
	base := "hv" + membershipID[:8]
	return base + "a", base + "b", nil
}

type parsedNetwork struct {
	subnet  netip.Prefix
	allowed netip.Prefix
	gateway netip.Addr
}

func (p parsedNetwork) reserved(address netip.Addr) bool {
	return address == p.subnet.Masked().Addr() || address == lastAddr(p.subnet) ||
		address == p.gateway || address == p.allowed.Masked().Addr() ||
		address == lastAddr(p.allowed)
}

func parseNetwork(network NetworkRecord) (parsedNetwork, error) {
	if !idPattern.MatchString(network.ID) {
		return parsedNetwork{}, fmt.Errorf("%w: id %q must be ten lowercase hex", ErrInvalidNetwork, network.ID)
	}
	if len(network.Name) == 0 || len(network.Name) > 64 || !namePattern.MatchString(network.Name) {
		return parsedNetwork{}, fmt.Errorf("%w: name %q is invalid", ErrInvalidNetwork, network.Name)
	}
	if network.Driver != DriverBridge {
		return parsedNetwork{}, fmt.Errorf("%w: driver %q must be %q",
			ErrUnsupportedOption, network.Driver, DriverBridge)
	}
	if network.IPv6 {
		return parsedNetwork{}, fmt.Errorf("%w: IPv6 networks are not supported", ErrUnsupportedOption)
	}
	subnet, err := parseSubnet("subnet", network.Subnet)
	if err != nil {
		return parsedNetwork{}, err
	}
	gateway, err := parseGateway(subnet, network.Gateway)
	if err != nil {
		return parsedNetwork{}, err
	}
	allowed := subnet
	if network.IPRange != "" {
		allowed, err = parseRange(subnet, network.IPRange)
		if err != nil {
			return parsedNetwork{}, err
		}
	}
	if err := validateLabels(network.Labels); err != nil {
		return parsedNetwork{}, err
	}
	if network.Bridge != "harry"+network.ID[:8] {
		return parsedNetwork{}, fmt.Errorf("%w: bridge %q must be %q",
			ErrInvalidNetwork, network.Bridge, "harry"+network.ID[:8])
	}
	if network.CreatedAt.IsZero() {
		return parsedNetwork{}, fmt.Errorf("%w: created_at is required", ErrInvalidNetwork)
	}
	return parsedNetwork{subnet: subnet, allowed: allowed, gateway: gateway}, nil
}

func parseSubnet(key, value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() {
		return netip.Prefix{}, fmt.Errorf("%w: %s %q must be a canonical IPv4 prefix",
			ErrInvalidNetwork, key, value)
	}
	if prefix.Bits() < 8 || prefix.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("%w: %s %q must use /8 through /30",
			ErrInvalidNetwork, key, value)
	}
	for _, reserved := range reservedCIDR {
		if prefix.Overlaps(reserved) {
			return netip.Prefix{}, fmt.Errorf("%w: %s %q overlaps reserved %s",
				ErrInvalidNetwork, key, value, reserved)
		}
	}
	return prefix, nil
}

func parseGateway(subnet netip.Prefix, value string) (netip.Addr, error) {
	gateway, err := netip.ParseAddr(value)
	if err != nil || !gateway.Is4() || gateway.String() != value || !subnet.Contains(gateway) {
		return netip.Addr{}, fmt.Errorf("%w: gateway %q must be inside %s", ErrInvalidNetwork, value, subnet)
	}
	if gateway == subnet.Masked().Addr() || gateway == lastAddr(subnet) {
		return netip.Addr{}, fmt.Errorf("%w: gateway %q is a network or broadcast address",
			ErrInvalidNetwork, value)
	}
	return gateway, nil
}

func parseRange(subnet netip.Prefix, value string) (netip.Prefix, error) {
	rangePrefix, err := parseSubnet("ip_range", value)
	if err != nil {
		return netip.Prefix{}, err
	}
	if !subnet.Contains(rangePrefix.Masked().Addr()) || !subnet.Contains(lastAddr(rangePrefix)) {
		return netip.Prefix{}, fmt.Errorf("%w: ip_range %q must be inside %s", ErrInvalidNetwork, value, subnet)
	}
	return rangePrefix, nil
}

func validateLabels(labels map[string]string) error {
	for key, value := range labels {
		if key == "" || len(key) > 64 || strings.TrimSpace(key) != key || hasControl(key) {
			return fmt.Errorf("%w: label key %q is invalid", ErrInvalidNetwork, key)
		}
		if len(value) > 256 || hasControl(value) {
			return fmt.Errorf("%w: label %q has an invalid value", ErrInvalidNetwork, key)
		}
	}
	return nil
}

// ValidateNetwork validates a network record including its memberships.
func ValidateNetwork(network NetworkRecord) error {
	parsed, err := parseNetwork(network)
	if err != nil {
		return err
	}
	return validateMembershipList(parsed, network, network.Memberships)
}

// ValidateMemberships validates memberships against one network, including
// uniqueness of membership ids, jail ids, addresses and epair names.
func ValidateMemberships(network NetworkRecord, memberships []NetworkMembership) error {
	parsed, err := parseNetwork(network)
	if err != nil {
		return err
	}
	return validateMembershipList(parsed, network, memberships)
}

func validateMembershipList(parsed parsedNetwork, network NetworkRecord, memberships []NetworkMembership) error {
	seenIDs := make(map[string]struct{}, len(memberships))
	seenJails := make(map[string]struct{}, len(memberships))
	seenIPs := make(map[string]struct{}, len(memberships))
	for _, membership := range memberships {
		if err := validateOneMembership(parsed, network, membership); err != nil {
			return err
		}
		if _, exists := seenIDs[membership.ID]; exists {
			return fmt.Errorf("%w: duplicate membership id %q", ErrInvalidMembership, membership.ID)
		}
		if _, exists := seenJails[membership.JailID]; exists {
			return fmt.Errorf("%w: jail %q is already a member", ErrInvalidMembership, membership.JailID)
		}
		if _, exists := seenIPs[membership.IPAddress]; exists {
			return fmt.Errorf("%w: duplicate membership address %s", ErrInvalidMembership, membership.IPAddress)
		}
		seenIDs[membership.ID] = struct{}{}
		seenJails[membership.JailID] = struct{}{}
		seenIPs[membership.IPAddress] = struct{}{}
	}
	return nil
}

// ValidateMembership validates one membership against its network.
func ValidateMembership(network NetworkRecord, membership NetworkMembership) error {
	parsed, err := parseNetwork(network)
	if err != nil {
		return err
	}
	return validateOneMembership(parsed, network, membership)
}

func validateOneMembership(parsed parsedNetwork, network NetworkRecord, membership NetworkMembership) error {
	if !idPattern.MatchString(membership.ID) {
		return fmt.Errorf("%w: membership id %q must be ten lowercase hex", ErrInvalidMembership, membership.ID)
	}
	if membership.NetworkID != network.ID {
		return fmt.Errorf("%w: membership network %q must be %q",
			ErrInvalidMembership, membership.NetworkID, network.ID)
	}
	if !idPattern.MatchString(membership.JailID) {
		return fmt.Errorf("%w: jail id %q must be ten lowercase hex", ErrInvalidMembership, membership.JailID)
	}
	address, err := parseAddress(membership.IPAddress)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidMembership, err)
	}
	if err := validateUsable(parsed, address); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidMembership, err)
	}
	if err := validateAliases(membership.Aliases); err != nil {
		return err
	}
	host, jail, _ := EpairNames(membership.ID)
	if membership.EpairHost != host || membership.EpairJail != jail {
		return fmt.Errorf("%w: epair names %q/%q must be %q/%q",
			ErrInvalidMembership, membership.EpairHost, membership.EpairJail, host, jail)
	}
	if membership.State != MembershipActive && membership.State != MembershipDetached {
		return fmt.Errorf("%w: membership state %q is invalid", ErrInvalidMembership, membership.State)
	}
	if membership.CreatedAt.IsZero() {
		return fmt.Errorf("%w: created_at is required", ErrInvalidMembership)
	}
	return nil
}

func parseAddress(value string) (netip.Addr, error) {
	address, err := netip.ParseAddr(value)
	if err != nil || !address.Is4() || address.String() != value {
		return netip.Addr{}, fmt.Errorf("address %q must be a canonical IPv4 address", value)
	}
	return address, nil
}

func validateUsable(parsed parsedNetwork, address netip.Addr) error {
	if !parsed.subnet.Contains(address) || !parsed.allowed.Contains(address) || parsed.reserved(address) {
		return fmt.Errorf("%w: %s", ErrAddressReserved, address)
	}
	return nil
}

func validateAliases(aliases []string) error {
	seen := make(map[string]struct{}, len(aliases))
	for _, alias := range aliases {
		if len(alias) == 0 || len(alias) > 63 || !namePattern.MatchString(alias) {
			return fmt.Errorf("%w: alias %q is invalid", ErrInvalidMembership, alias)
		}
		if _, exists := seen[alias]; exists {
			return fmt.Errorf("%w: duplicate alias %q", ErrInvalidMembership, alias)
		}
		seen[alias] = struct{}{}
	}
	return nil
}

// ValidateLease validates one address lease against its network.
func ValidateLease(network NetworkRecord, lease AddressLease) error {
	parsed, err := parseNetwork(network)
	if err != nil {
		return err
	}
	if lease.NetworkID != network.ID {
		return fmt.Errorf("%w: lease network %q must be %q", ErrInvalidLease, lease.NetworkID, network.ID)
	}
	address, err := parseAddress(lease.Address)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidLease, err)
	}
	if err := validateUsable(parsed, address); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidLease, err)
	}
	if lease.PrefixLen != parsed.subnet.Bits() {
		return fmt.Errorf("%w: prefix length %d must be %d",
			ErrInvalidLease, lease.PrefixLen, parsed.subnet.Bits())
	}
	if err := validateToken("resource_kind", lease.ResourceKind, 64, ErrInvalidLease); err != nil {
		return err
	}
	if err := validateToken("resource_id", lease.ResourceID, 128, ErrInvalidLease); err != nil {
		return err
	}
	if lease.AllocatedAt.IsZero() {
		return fmt.Errorf("%w: allocated_at is required", ErrInvalidLease)
	}
	return nil
}

// ValidateLeases validates a lease slice and rejects duplicate addresses.
func ValidateLeases(network NetworkRecord, leases []AddressLease) error {
	seen := make(map[string]struct{}, len(leases))
	for _, lease := range leases {
		if err := ValidateLease(network, lease); err != nil {
			return err
		}
		if _, exists := seen[lease.Address]; exists {
			return fmt.Errorf("%w: duplicate address %s", ErrInvalidLease, lease.Address)
		}
		seen[lease.Address] = struct{}{}
	}
	return nil
}

// ValidateNetworkOverlaps validates a candidate network and rejects duplicate
// identities, overlapping managed subnets or routes.
func ValidateNetworkOverlaps(candidate NetworkRecord, existing []NetworkRecord, routes []netip.Prefix) error {
	if err := ValidateNetwork(candidate); err != nil {
		return err
	}
	prefix, _ := parseSubnet("subnet", candidate.Subnet)
	for _, network := range existing {
		if network.ID == candidate.ID || network.Name == candidate.Name {
			return fmt.Errorf("%w: network %q/%s exists", ErrDuplicateNetwork, network.Name, network.ID)
		}
		other, err := parseSubnet("subnet", network.Subnet)
		if err != nil {
			return err
		}
		if prefix.Overlaps(other) {
			return fmt.Errorf("%w: %s overlaps %s", ErrOverlap, prefix, other)
		}
	}
	for _, route := range routes {
		if prefix.Overlaps(route.Masked()) {
			return fmt.Errorf("%w: %s overlaps route %s", ErrOverlap, prefix, route.Masked())
		}
	}
	return nil
}

// CheckManagedSubnet verifies that prefix lies inside one managed CIDR.
func CheckManagedSubnet(prefix netip.Prefix, managed []netip.Prefix) error {
	checked := prefix.Masked()
	for _, root := range managed {
		if root.Contains(checked.Addr()) && root.Contains(lastAddr(checked)) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is outside managed ranges", ErrUnmanagedSubnet, checked)
}

func validateToken(field, value string, max int, sentinel error) error {
	if value == "" || len(value) > max || strings.TrimSpace(value) != value || hasControl(value) {
		return fmt.Errorf("%w: %s %q is invalid", sentinel, field, value)
	}
	return nil
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}

func lastAddr(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Masked().Addr().As4()
	for index := prefix.Bits(); index < 32; index++ {
		bytes[index/8] |= 1 << (7 - uint(index%8))
	}
	return netip.AddrFrom4(bytes)
}
