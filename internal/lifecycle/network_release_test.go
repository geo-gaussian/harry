package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

type fakeAddressReleaser struct {
	err    error
	calls  int
	ifName string
	cidr   string
}

func (f *fakeAddressReleaser) RemoveAddress(_ context.Context, ifName, cidr string) error {
	f.calls++
	f.ifName = ifName
	f.cidr = cidr
	return f.err
}

type fakeRedirectReleaser struct {
	err    error
	calls  int
	jailID string
}

func (f *fakeRedirectReleaser) RemoveRedirects(_ context.Context, jailID string) error {
	f.calls++
	f.jailID = jailID
	return f.err
}

func TestNetworkReleaseRemovesHostAndStateAllocations(t *testing.T) {
	addresses := &fakeAddressReleaser{}
	redirects := &fakeRedirectReleaser{}
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses: []state.AddressAllocation{
			{Address: "10.0.0.2", JailID: "a1b2c3d4e5"},
			{Address: "10.0.0.3", JailID: "ffffffffff"},
		},
		Ports: []state.PortAllocation{
			{HostPort: 8080, JailID: "a1b2c3d4e5"},
			{HostPort: 8081, JailID: "ffffffffff"},
		},
	}}
	release := NewNetworkRelease(addresses, redirects, store, "lo1", "10.0.0.0/24")
	target := jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}

	if err := release.Release(context.Background(), target); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if redirects.jailID != target.ID {
		t.Errorf("redirect jail = %q", redirects.jailID)
	}
	if addresses.ifName != "lo1" || addresses.cidr != "10.0.0.2/24" {
		t.Errorf("address = %s %s", addresses.ifName, addresses.cidr)
	}
	if len(store.ports.Addresses) != 1 || store.ports.Addresses[0].JailID != "ffffffffff" {
		t.Errorf("addresses = %+v", store.ports.Addresses)
	}
	if len(store.ports.Ports) != 1 || store.ports.Ports[0].JailID != "ffffffffff" {
		t.Errorf("ports = %+v", store.ports.Ports)
	}
}

func TestNetworkReleaseSkipsEmptyAddress(t *testing.T) {
	addresses := &fakeAddressReleaser{}
	redirects := &fakeRedirectReleaser{}
	release := NewNetworkRelease(addresses, redirects, &fakeRunStore{}, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5"}); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if addresses.calls != 0 || redirects.calls != 1 {
		t.Errorf("address calls=%d redirect calls=%d", addresses.calls, redirects.calls)
	}
	vnet := jail.Jail{ID: "a1b2c3d4e5", NetworkMode: jail.NetworkModeVNET}
	if err := release.Release(context.Background(), vnet); err != nil || redirects.calls != 1 {
		t.Fatalf("VNET release error=%v redirect calls=%d", err, redirects.calls)
	}
}

func TestNetworkReleaseReportsPFError(t *testing.T) {
	boom := errors.New("pf")
	release := NewNetworkRelease(
		&fakeAddressReleaser{},
		&fakeRedirectReleaser{err: boom},
		&fakeRunStore{},
		"lo1",
		"10.0.0.0/24",
	)

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); !errors.Is(
		err,
		boom,
	) {
		t.Fatalf("Release error = %v, want boom", err)
	}
}

func TestNetworkReleaseReportsAddressError(t *testing.T) {
	boom := errors.New("address")
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}},
	}}
	release := NewNetworkRelease(&fakeAddressReleaser{err: boom}, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); !errors.Is(
		err,
		boom,
	) {
		t.Fatalf("Release error = %v, want boom", err)
	}
}

func TestNetworkReleaseReportsInvalidSubnet(t *testing.T) {
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}},
	}}
	release := NewNetworkRelease(&fakeAddressReleaser{}, &fakeRedirectReleaser{}, store, "lo1", "bad")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); err == nil {
		t.Fatal("Release returned no error")
	}
}

func TestNetworkReleaseReportsMissingInterface(t *testing.T) {
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}},
	}}
	release := NewNetworkRelease(&fakeAddressReleaser{}, &fakeRedirectReleaser{}, store, "", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); err == nil {
		t.Fatal("Release returned no error")
	}
}

func TestNetworkReleaseDoesNotRemoveAnotherJailsAddress(t *testing.T) {
	addresses := &fakeAddressReleaser{}
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: "10.0.0.2", JailID: "ffffffffff"}},
		Ports:         []state.PortAllocation{{HostPort: 8080, JailID: "a1b2c3d4e5"}},
	}}
	release := NewNetworkRelease(addresses, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if addresses.calls != 0 {
		t.Errorf("removed another jail's address: %+v", addresses)
	}
	if len(store.ports.Addresses) != 1 || store.ports.Addresses[0].JailID != "ffffffffff" {
		t.Errorf("addresses = %+v", store.ports.Addresses)
	}
	if len(store.ports.Ports) != 0 {
		t.Errorf("ports = %+v", store.ports.Ports)
	}
}

func TestNetworkReleaseSkipsAMissingAddressAllocation(t *testing.T) {
	addresses := &fakeAddressReleaser{}
	release := NewNetworkRelease(addresses, &fakeRedirectReleaser{}, &fakeRunStore{}, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if addresses.calls != 0 {
		t.Errorf("removed an unallocated address: %+v", addresses)
	}
}

func TestNetworkReleaseSkipsAnEmptyAddress(t *testing.T) {
	addresses := &fakeAddressReleaser{}
	store := &fakeRunStore{ports: state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{JailID: "a1b2c3d4e5"}},
	}}
	release := NewNetworkRelease(addresses, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5"}); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if addresses.calls != 0 {
		t.Errorf("removed an empty address: %+v", addresses)
	}
	if len(store.ports.Addresses) != 0 {
		t.Errorf("addresses = %+v", store.ports.Addresses)
	}
}

func TestNetworkReleaseReportsLockFailure(t *testing.T) {
	store := &fakeRunStore{lockErr: errors.New("lock")}
	release := NewNetworkRelease(&fakeAddressReleaser{}, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5"}); err == nil {
		t.Fatal("Release returned no error")
	}
}

func TestNetworkReleaseReportsLoadFailure(t *testing.T) {
	store := &fakeRunStore{loadPortsAt: map[int]error{1: errors.New("load")}}
	release := NewNetworkRelease(&fakeAddressReleaser{}, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5"}); err == nil {
		t.Fatal("Release returned no error")
	}
}

func TestNetworkReleaseReportsSaveFailure(t *testing.T) {
	store := &fakeRunStore{savePortsErr: errors.New("save")}
	release := NewNetworkRelease(&fakeAddressReleaser{}, &fakeRedirectReleaser{}, store, "lo1", "10.0.0.0/24")

	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5"}); err == nil {
		t.Fatal("Release returned no error")
	}
}

func TestNetworkReleaseAllowsMissingCollaborators(t *testing.T) {
	release := NewNetworkRelease(nil, nil, nil, "lo1", "10.0.0.0/24")
	if err := release.Release(context.Background(), jail.Jail{ID: "a1b2c3d4e5", Address: "10.0.0.2"}); err != nil {
		t.Fatalf("Release error: %v", err)
	}
}
