package lifecycle

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestRunPublishesPorts(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"8080:80", "127.0.0.1:8443:443/udp"}

	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(record.Ports) != 2 {
		t.Fatalf("ports = %+v, want two", record.Ports)
	}
	if record.Ports[0] != (jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"}) {
		t.Errorf("ports[0] = %+v", record.Ports[0])
	}
	if record.Ports[1] != (jail.PortBinding{HostIP: "127.0.0.1", HostPort: "8443", JailPort: "443", Protocol: "udp"}) {
		t.Errorf("ports[1] = %+v", record.Ports[1])
	}
	if len(fixture.store.savedPorts.Ports) != 2 {
		t.Fatalf("saved ports = %+v", fixture.store.savedPorts.Ports)
	}
	if fixture.store.savedPorts.Ports[0].JailID != record.ID || fixture.store.savedPorts.Ports[0].HostPort != 8080 {
		t.Errorf("saved ports[0] = %+v", fixture.store.savedPorts.Ports[0])
	}
	if fixture.redirects.applies != 1 {
		t.Fatalf("applies = %d, want 1", fixture.redirects.applies)
	}
	if len(fixture.redirects.applied) != 2 || fixture.redirects.applied[0].JailIP != record.Address {
		t.Errorf("applied redirects = %+v", fixture.redirects.applied)
	}
	if fixture.redirects.applied[0].HostPort != 8080 || fixture.redirects.applied[1].Protocol != "udp" {
		t.Errorf("applied redirects = %+v", fixture.redirects.applied)
	}
	if len(fixture.jails.params.Allow) != 1 || fixture.jails.params.Allow[0] != "reserved_ports" {
		t.Errorf("allow = %v, want reserved_ports for a low jail port", fixture.jails.params.Allow)
	}
}

func TestRunPlanJailParamsCarriesCapabilities(t *testing.T) {
	capabilities := []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm}
	params := (runPlan{record: jail.Jail{Capabilities: capabilities}}).jailParams("/root")
	if len(params.Capabilities) != 2 || params.Capabilities[0] != jail.CapabilitySysVMsg ||
		params.Capabilities[1] != jail.CapabilitySysVShm {
		t.Fatalf("jailParams capabilities = %+v", params.Capabilities)
	}
}

func TestRunDoesNotGrantReservedPortsForAHighJailPort(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"8080:8080"}

	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(fixture.jails.params.Allow) != 0 {
		t.Errorf("allow = %v, want none for a high jail port", fixture.jails.params.Allow)
	}
}

func TestRunRejectsAConflictingHostPortBeforeCreatingResources(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.ports.Ports = []state.PortAllocation{{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "ffffffffff",
	}}
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, state.ErrPortInUse) {
		t.Fatalf("Run error = %v, want ErrPortInUse", err)
	}
	if fixture.jails.starts != 0 || len(fixture.datasets.clones) != 0 || len(fixture.addresses.adds) != 0 {
		t.Error("a conflicting run created host resources")
	}
	if fixture.store.portsSaves != 0 || fixture.store.jailsSaves != 0 {
		t.Errorf("state was written: ports=%d jails=%d", fixture.store.portsSaves, fixture.store.jailsSaves)
	}
}

func TestRunRejectsPublishingWithoutAPfAdapter(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.runner.redirects = nil
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
	if fixture.jails.starts != 0 || len(fixture.datasets.clones) != 0 {
		t.Error("run created host resources without a pf adapter")
	}
}

func TestRunRejectsPublishingWithoutAnExternalInterface(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.ExternalInterface = ""
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Run error = %v, want ErrInvalidOptions", err)
	}
}

func TestRunRejectsAnInvalidPublishValue(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Publish = []string{"bad"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrInvalidPortBinding) {
		t.Fatalf("Run error = %v, want ErrInvalidPortBinding", err)
	}
	if fixture.jails.starts != 0 || fixture.store.portsSaves != 0 {
		t.Error("an invalid publish value created resources")
	}
}

func TestRunRollsBackWhenPublishingFails(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.redirects.applyErr = errors.New("pf failed")
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if fixture.jails.removeCalls != 1 {
		t.Errorf("jail removes = %d, want 1", fixture.jails.removeCalls)
	}
	if len(fixture.datasets.destroyed) != 1 {
		t.Errorf("destroyed = %v, want the clone", fixture.datasets.destroyed)
	}
	if len(fixture.addresses.removes) != 1 {
		t.Errorf("address removes = %v, want one", fixture.addresses.removes)
	}
	if fixture.redirects.removes != 1 {
		t.Errorf("redirect removes = %d, want 1", fixture.redirects.removes)
	}
	if len(fixture.store.savedPorts.Ports) != 0 || len(fixture.store.savedPorts.Addresses) != 0 {
		t.Errorf("allocations remain after rollback: %+v", fixture.store.savedPorts)
	}
}

func TestRunReleasesPortsWhenTheRecordCannotBeSaved(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.saveJailsErr = errors.New("boom")
	fixture.options.Publish = []string{"8080:80"}

	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil {
		t.Fatal("Run returned no error")
	}
	if len(fixture.store.savedPorts.Ports) != 0 || len(fixture.store.savedPorts.Addresses) != 0 {
		t.Errorf("saved ports = %+v, want none", fixture.store.savedPorts)
	}
}

func TestNumeric(t *testing.T) {
	for _, value := range []string{"0", "10", "001"} {
		if !numeric(value) {
			t.Errorf("numeric(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"", "ten", "+1", "-1", "1.5", "1 0"} {
		if numeric(value) {
			t.Errorf("numeric(%q) = true, want false", value)
		}
	}
}

func TestParseSubnet(t *testing.T) {
	for _, cidr := range []string{"10.0.0.0/24", "10.0.0.0/30"} {
		if _, err := parseSubnet(cidr); err != nil {
			t.Errorf("parseSubnet(%q) error: %v", cidr, err)
		}
	}
	for _, cidr := range []string{"", "10.0.0.0/31", "10.0.0.0/32", "::1/64", "nope"} {
		if _, err := parseSubnet(cidr); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("parseSubnet(%q) error = %v, want ErrInvalidOptions", cidr, err)
		}
	}
}

func TestAllocateAddress(t *testing.T) {
	prefix, _ := netip.ParsePrefix("10.0.0.0/24")
	allocated := []state.AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}}

	if address, err := allocateAddress(prefix, "", allocated); err != nil || address != "10.0.0.3" {
		t.Errorf("auto address = %q, %v; want 10.0.0.3", address, err)
	}
	if address, err := allocateAddress(prefix, "10.0.0.9", allocated); err != nil || address != "10.0.0.9" {
		t.Errorf("requested address = %q, %v; want 10.0.0.9", address, err)
	}
	if _, err := allocateAddress(prefix, "10.0.0.2", allocated); !errors.Is(err, ErrAddressUnavailable) {
		t.Errorf("allocated address error = %v", err)
	}

	small, _ := netip.ParsePrefix("10.0.0.0/30")
	if _, err := allocateAddress(small, "", []state.AddressAllocation{{Address: "10.0.0.2", JailID: "x"}}); !errors.Is(
		err,
		ErrAddressExhausted,
	) {
		t.Errorf("exhausted error = %v", err)
	}
}

func TestBroadcastAddress(t *testing.T) {
	cases := map[string]string{
		"10.0.0.0/24": "10.0.0.255",
		"10.0.0.0/30": "10.0.0.3",
		"10.0.0.0/8":  "10.255.255.255",
	}
	for cidr, want := range cases {
		prefix, _ := netip.ParsePrefix(cidr)
		if got := broadcastAddress(prefix).String(); got != want {
			t.Errorf("broadcastAddress(%q) = %q, want %q", cidr, got, want)
		}
	}
}

func TestNewJailID(t *testing.T) {
	id, err := newJailID()
	if err != nil {
		t.Fatalf("newJailID error: %v", err)
	}
	if !jailIDPattern.MatchString(id) {
		t.Errorf("newJailID = %q, want ten lowercase hex characters", id)
	}
}

func TestNewJailIDReportsAReadError(t *testing.T) {
	oldRead := randRead
	t.Cleanup(func() { randRead = oldRead })
	randRead = func([]byte) (int, error) { return 0, errors.New("boom") }

	if _, err := newJailID(); err == nil {
		t.Fatal("newJailID returned no error")
	}
}
