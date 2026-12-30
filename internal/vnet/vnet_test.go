// cspell:ignore hvabcdef harryffffffff harryeeeeeeee

package vnet

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

var testTime = time.Unix(1, 0).UTC()

func baseNetwork() NetworkRecord {
	return NetworkRecord{
		ID: "0123456789", Name: "app", Driver: DriverBridge,
		Subnet: "10.50.0.0/24", Gateway: "10.50.0.1",
		Bridge: "harry01234567", CreatedAt: testTime,
	}
}

func member(id, jail, ip string) NetworkMembership {
	host, jailName, _ := EpairNames(id)
	return NetworkMembership{
		ID: id, NetworkID: "0123456789", JailID: jail, IPAddress: ip,
		EpairHost: host, EpairJail: jailName, State: MembershipActive, CreatedAt: testTime,
	}
}

func baseLease() AddressLease {
	return AddressLease{
		NetworkID: "0123456789", Address: "10.50.0.10", PrefixLen: 24,
		ResourceKind: "membership", ResourceID: "abcdef0123", AllocatedAt: testTime,
	}
}

func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBridgeAndEpairNames(t *testing.T) {
	bridge, err := BridgeName("0123456789")
	if err != nil || bridge != "harry01234567" {
		t.Fatalf("BridgeName = %q, %v", bridge, err)
	}
	_, err = BridgeName("bad")
	requireError(t, err, ErrInvalidNetwork)
	host, jail, err := EpairNames("abcdef0123")
	if err != nil || host != "hvabcdef01a" || jail != "hvabcdef01b" {
		t.Fatalf("EpairNames = %q, %q, %v", host, jail, err)
	}
	_, _, err = EpairNames("bad")
	requireError(t, err, ErrInvalidMembership)
}

func TestNetworkValidationErrors(t *testing.T) {
	base := baseNetwork()
	mut := func(change func(*NetworkRecord)) error {
		network := base
		change(&network)
		return ValidateNetwork(network)
	}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"id", mut(func(n *NetworkRecord) { n.ID = "bad" }), ErrInvalidNetwork},
		{"name", mut(func(n *NetworkRecord) { n.Name = "" }), ErrInvalidNetwork},
		{"driver", mut(func(n *NetworkRecord) { n.Driver = "host" }), ErrUnsupportedOption},
		{"ipv6", mut(func(n *NetworkRecord) { n.IPv6 = true }), ErrUnsupportedOption},
		{"subnet parse", mut(func(n *NetworkRecord) { n.Subnet = "bad" }), ErrInvalidNetwork},
		{"subnet bits", mut(func(n *NetworkRecord) { n.Subnet = "10.0.0.0/31" }), ErrInvalidNetwork},
		{"subnet reserved", mut(func(n *NetworkRecord) { n.Subnet = "127.0.0.0/24" }), ErrInvalidNetwork},
		{"gateway", mut(func(n *NetworkRecord) { n.Gateway = "bad" }), ErrInvalidNetwork},
		{"gateway reserved", mut(func(n *NetworkRecord) { n.Gateway = "10.50.0.0" }), ErrInvalidNetwork},
		{"range parse", mut(func(n *NetworkRecord) { n.IPRange = "bad" }), ErrInvalidNetwork},
		{"range outside", mut(func(n *NetworkRecord) { n.IPRange = "10.51.0.0/24" }), ErrInvalidNetwork},
		{"label key", mut(func(n *NetworkRecord) { n.Labels = map[string]string{"\x01": "v"} }), ErrInvalidNetwork},
		{"label value", mut(func(n *NetworkRecord) { n.Labels = map[string]string{"k": "\x01"} }), ErrInvalidNetwork},
		{"bridge", mut(func(n *NetworkRecord) { n.Bridge = "other" }), ErrInvalidNetwork},
		{"created", mut(func(n *NetworkRecord) { n.CreatedAt = time.Time{} }), ErrInvalidNetwork},
		{"membership", mut(func(n *NetworkRecord) {
			n.Memberships = []NetworkMembership{member("abcdef0123", "bbbbbbbbbb", "10.50.0.1")}
		}), ErrInvalidMembership},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) { requireError(t, testCase.err, testCase.want) })
	}
}

func TestNetworkAndMembershipListValidation(t *testing.T) {
	network := baseNetwork()
	requireNoError(t, ValidateNetwork(network))
	network.IPRange = "10.50.0.16/28"
	network.Labels = map[string]string{"env": "test"}
	valid := member("abcdef0123", "b1b2c3d4e5", "10.50.0.17")
	valid.Aliases = []string{"web", "api"}
	network.Memberships = []NetworkMembership{valid}
	requireNoError(t, ValidateNetwork(network))
	requireError(t, ValidateMemberships(NetworkRecord{}, nil), ErrInvalidNetwork)
	requireError(t, ValidateMembership(NetworkRecord{}, valid), ErrInvalidNetwork)
	cases := []struct {
		name string
		ms   []NetworkMembership
	}{
		{"duplicate id", []NetworkMembership{valid, member("abcdef0123", "b1b2c3d4e6", "10.50.0.18")}},
		{"duplicate jail", []NetworkMembership{valid, member("abcdef0124", "b1b2c3d4e5", "10.50.0.18")}},
		{"duplicate ip", []NetworkMembership{valid, member("abcdef0124", "b1b2c3d4e6", "10.50.0.17")}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requireError(t, ValidateMemberships(network, testCase.ms), ErrInvalidMembership)
		})
	}
}

func TestMembershipValidationErrors(t *testing.T) {
	network := baseNetwork()
	base := member("abcdef0123", "b1b2c3d4e5", "10.50.0.10")
	mut := func(change func(*NetworkMembership)) error {
		item := base
		change(&item)
		return ValidateMembership(network, item)
	}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"id", mut(func(m *NetworkMembership) { m.ID = "bad" }), ErrInvalidMembership},
		{"network", mut(func(m *NetworkMembership) { m.NetworkID = "ffffffffff" }), ErrInvalidMembership},
		{"jail", mut(func(m *NetworkMembership) { m.JailID = "bad" }), ErrInvalidMembership},
		{"address parse", mut(func(m *NetworkMembership) { m.IPAddress = "bad" }), ErrInvalidMembership},
		{"address reserved", mut(func(m *NetworkMembership) { m.IPAddress = "10.50.0.1" }), ErrAddressReserved},
		{"alias empty", mut(func(m *NetworkMembership) { m.Aliases = []string{""} }), ErrInvalidMembership},
		{"alias duplicate", mut(func(m *NetworkMembership) { m.Aliases = []string{"web", "web"} }), ErrInvalidMembership},
		{"epair", mut(func(m *NetworkMembership) { m.EpairHost = "wrong" }), ErrInvalidMembership},
		{"state", mut(func(m *NetworkMembership) { m.State = "bad" }), ErrInvalidMembership},
		{"created", mut(func(m *NetworkMembership) { m.CreatedAt = time.Time{} }), ErrInvalidMembership},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) { requireError(t, testCase.err, testCase.want) })
	}
}

func TestLeaseValidation(t *testing.T) {
	network := baseNetwork()
	base := baseLease()
	requireNoError(t, ValidateLease(network, base))
	requireNoError(t, ValidateLeases(network, []AddressLease{base}))
	requireError(t, ValidateLeases(network, []AddressLease{base, base}), ErrInvalidLease)
	requireError(t, ValidateLeases(network, []AddressLease{{}}), ErrInvalidLease)
	requireError(t, ValidateLease(NetworkRecord{}, base), ErrInvalidNetwork)
	mut := func(change func(*AddressLease)) error {
		lease := base
		change(&lease)
		return ValidateLease(network, lease)
	}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"network", mut(func(l *AddressLease) { l.NetworkID = "ffffffffff" }), ErrInvalidLease},
		{"address parse", mut(func(l *AddressLease) { l.Address = "bad" }), ErrInvalidLease},
		{"address reserved", mut(func(l *AddressLease) { l.Address = "10.50.0.1" }), ErrInvalidLease},
		{"prefix", mut(func(l *AddressLease) { l.PrefixLen = 16 }), ErrInvalidLease},
		{"resource kind", mut(func(l *AddressLease) { l.ResourceKind = "" }), ErrInvalidLease},
		{"resource id", mut(func(l *AddressLease) { l.ResourceID = " id" }), ErrInvalidLease},
		{"allocated", mut(func(l *AddressLease) { l.AllocatedAt = time.Time{} }), ErrInvalidLease},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) { requireError(t, testCase.err, testCase.want) })
	}
}

func TestNetworkOverlapAndManagedSubnet(t *testing.T) {
	candidate := baseNetwork()
	requireNoError(t, ValidateNetworkOverlaps(candidate, nil, nil))
	existingRange := baseNetwork()
	existingRange.ID, existingRange.Name, existingRange.Bridge = "ffffffffff", "other", "harryffffffff"
	existingRange.Subnet, existingRange.Gateway = "10.60.0.0/24", "10.60.0.1"
	route := netip.MustParsePrefix("10.70.0.0/16")
	requireNoError(t, ValidateNetworkOverlaps(candidate, []NetworkRecord{existingRange}, []netip.Prefix{route}))
	requireError(t, ValidateNetworkOverlaps(NetworkRecord{}, nil, nil), ErrInvalidNetwork)
	duplicate := candidate
	duplicate.Subnet, duplicate.Gateway = "10.60.0.0/24", "10.60.0.1"
	requireError(t, ValidateNetworkOverlaps(duplicate, []NetworkRecord{candidate}, nil), ErrDuplicateNetwork)
	badExisting := existingRange
	badExisting.ID, badExisting.Bridge = "eeeeeeeeee", "harryeeeeeeee"
	badExisting.Subnet = "bad"
	requireError(t, ValidateNetworkOverlaps(candidate, []NetworkRecord{badExisting}, nil), ErrInvalidNetwork)
	overlap := existingRange
	overlap.Subnet, overlap.Gateway = "10.50.0.0/24", "10.50.0.1"
	requireError(t, ValidateNetworkOverlaps(candidate, []NetworkRecord{overlap}, nil), ErrOverlap)
	requireError(t, ValidateNetworkOverlaps(candidate, nil, []netip.Prefix{
		netip.MustParsePrefix("10.50.0.128/25"),
	}), ErrOverlap)
	managed := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	requireNoError(t, CheckManagedSubnet(netip.MustParsePrefix("10.50.0.0/24"), managed))
	requireError(t, CheckManagedSubnet(netip.MustParsePrefix("192.168.0.0/24"), managed), ErrUnmanagedSubnet)
}

func TestAddressAllocationAndStaticValidation(t *testing.T) {
	network := baseNetwork()
	network.Memberships = []NetworkMembership{member("abcdef0123", "b1b2c3d4e5", "10.50.0.10")}
	_, err := AllowedPrefix(network)
	requireNoError(t, err)
	_, err = AllowedPrefix(NetworkRecord{})
	requireError(t, err, ErrInvalidNetwork)
	ranged := network
	ranged.Memberships = nil
	ranged.IPRange = "10.50.0.16/28"
	prefix, err := AllowedPrefix(ranged)
	if err != nil || prefix.String() != "10.50.0.16/28" {
		t.Fatalf("AllowedPrefix range = %v, %v", prefix, err)
	}
	address, err := AllocateAddress(network, []AddressLease{{
		NetworkID: "0123456789", Address: "10.50.0.2", PrefixLen: 24,
		ResourceKind: "membership", ResourceID: "abcdef0124", AllocatedAt: testTime,
	}})
	if err != nil || address != "10.50.0.3" {
		t.Fatalf("AllocateAddress = %q, %v", address, err)
	}
	rangeAddress, err := AllocateAddress(ranged, nil)
	if err != nil || rangeAddress != "10.50.0.17" {
		t.Fatalf("AllocateAddress range = %q, %v", rangeAddress, err)
	}
	_, err = AllocateAddress(NetworkRecord{}, nil)
	requireError(t, err, ErrInvalidNetwork)
	_, err = AllocateAddress(network, []AddressLease{{}})
	requireError(t, err, ErrInvalidLease)
	exhausted := baseNetwork()
	exhausted.Subnet, exhausted.Gateway = "10.50.0.0/30", "10.50.0.1"
	lease := baseLease()
	lease.Address, lease.PrefixLen = "10.50.0.2", 30
	_, err = AllocateAddress(exhausted, []AddressLease{lease})
	requireError(t, err, ErrAddressExhausted)
	requireNoError(t, ValidateStaticAddress(ranged, "10.50.0.20", 1000, nil))
	staticLease := baseLease()
	staticLease.Address = "10.50.0.21"
	requireNoError(t, ValidateStaticAddress(ranged, "10.50.0.20", 1000, []AddressLease{staticLease}))
	requireError(t, ValidateStaticAddress(NetworkRecord{}, "10.50.0.20", 1000, nil), ErrInvalidNetwork)
	requireError(t, ValidateStaticAddress(ranged, "10.50.0.20", 1000, []AddressLease{{}}), ErrInvalidLease)
	requireError(t, ValidateStaticAddress(ranged, "bad", 1000, nil), ErrInvalidMembership)
	requireError(t, ValidateStaticAddress(ranged, "10.50.0.16", 1000, nil), ErrAddressReserved)
	foreign := baseLease()
	foreign.Address, foreign.OwnerUID = "10.50.0.20", 2000
	requireError(t, ValidateStaticAddress(ranged, "10.50.0.20", 1000, []AddressLease{foreign}), ErrAddressInUse)
	own := foreign
	own.OwnerUID = 1000
	requireError(t, ValidateStaticAddress(ranged, "10.50.0.20", 1000, []AddressLease{own}), ErrAddressInUse)
	requireError(t, ValidateStaticAddress(network, "10.50.0.10", 1000, nil), ErrAddressInUse)
}
