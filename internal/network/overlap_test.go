package network

import (
	"net/netip"
	"testing"
)

func TestParseRoutesFromTheFixture(t *testing.T) {
	routes := parseRoutes(fixture(t, "netstat-routes.txt"))
	if len(routes) != 4 {
		t.Fatalf("parseRoutes returned %d routes, want 4: %+v", len(routes), routes)
	}
	if routes[0].Interface != "lo0" || routes[0].Prefix.String() != "127.0.0.1/32" {
		t.Errorf("first route = %+v", routes[0])
	}
}

func TestParseDestination(t *testing.T) {
	if prefix, ok := parseDestination("10.0.0.0/24"); !ok || prefix.String() != "10.0.0.0/24" {
		t.Errorf("parseDestination(cidr) = %v, %v", prefix, ok)
	}
	if prefix, ok := parseDestination("10.0.0.5"); !ok || prefix.String() != "10.0.0.5/32" {
		t.Errorf("parseDestination(address) = %v, %v", prefix, ok)
	}
	if _, ok := parseDestination("bad-destination"); ok {
		t.Error("parseDestination accepted an invalid destination")
	}
}

func TestPrefixesOverlap(t *testing.T) {
	wider := mustPrefix(t, "10.0.0.0/24")
	host := mustPrefix(t, "10.0.0.5/32")
	other := mustPrefix(t, "10.9.0.0/24")

	if !prefixesOverlap(wider, host) {
		t.Error("a host inside the block was not detected")
	}
	if prefixesOverlap(wider, other) {
		t.Error("two separate blocks were reported as overlapping")
	}
}

func mustPrefix(t *testing.T, cidr string) netip.Prefix {
	t.Helper()

	parsed, err := netip.ParsePrefix(cidr)
	if err != nil {
		t.Fatalf("parse %s: %v", cidr, err)
	}
	return parsed
}
