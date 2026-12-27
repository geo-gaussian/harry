package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

type buildLeaseAddresses struct {
	added     []string
	removed   []string
	addErr    error
	removeErr error
}

func (a *buildLeaseAddresses) AddAddress(_ context.Context, ifName, cidr string) error {
	a.added = append(a.added, ifName+" "+cidr)
	return a.addErr
}

func (a *buildLeaseAddresses) RemoveAddress(_ context.Context, ifName, cidr string) error {
	a.removed = append(a.removed, ifName+" "+cidr)
	return a.removeErr
}

func TestBuildAddressLeaseAcquireAndRelease(t *testing.T) {
	store := &fakeRunStore{
		ports: state.PortsFile{Addresses: []state.AddressAllocation{
			{Address: "10.0.0.2"}, {Address: "10.0.0.3"},
		}},
		builds: state.BuildsFile{Builds: []jail.BuildRecord{
			{ID: "a1b2c3d4e5", Address: "10.0.0.4"},
			{ID: "b1b2c3d4e5"},
		}},
	}
	addresses := &buildLeaseAddresses{}
	lease := NewBuildAddressLease(store, addresses, "lo1", "10.0.0.0/24")
	ctx := context.Background()

	address, err := lease.Acquire(ctx, "c1b2c3d4e5")
	if err != nil {
		t.Fatalf("Acquire error: %v", err)
	}
	if address != "10.0.0.5" {
		t.Errorf("Acquire address = %q, want 10.0.0.5", address)
	}
	if len(addresses.added) != 1 || addresses.added[0] != "lo1 10.0.0.5/24" {
		t.Errorf("added = %v", addresses.added)
	}
	if err := lease.Release(ctx, "c1b2c3d4e5", address); err != nil {
		t.Fatalf("Release error: %v", err)
	}
	if len(addresses.removed) != 1 || addresses.removed[0] != "lo1 10.0.0.5/24" {
		t.Errorf("removed = %v", addresses.removed)
	}
}

func TestBuildAddressLeaseNilAddressManager(t *testing.T) {
	store := &fakeRunStore{}
	lease := NewBuildAddressLease(store, nil, "lo1", "10.0.0.0/24")
	address, err := lease.Acquire(context.Background(), "a1b2c3d4e5")
	if err != nil || address != "10.0.0.2" {
		t.Fatalf("Acquire = %q, %v; want 10.0.0.2", address, err)
	}
	if err := lease.Release(context.Background(), "a1b2c3d4e5", address); err != nil {
		t.Fatalf("Release without manager error: %v", err)
	}
}

func TestBuildAddressLeaseReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()
	cases := []struct {
		name          string
		store         *fakeRunStore
		address       *buildLeaseAddresses
		interfaceName string
		subnet        string
		acquire       string
		release       string
	}{
		{
			name: "invalid subnet", store: &fakeRunStore{}, interfaceName: "lo1",
			subnet: "bad", acquire: "allocating build address", release: "releasing build address",
		},
		{
			name: "missing interface", store: &fakeRunStore{}, interfaceName: " ",
			subnet: "10.0.0.0/24", acquire: "loopback interface is required",
			release: "loopback interface is required",
		},
		{
			name: "load ports", store: &fakeRunStore{loadPortsAt: map[int]error{0: boom}},
			interfaceName: "lo1", subnet: "10.0.0.0/24", acquire: "loading port allocations",
		},
		{
			name: "load builds", store: &fakeRunStore{loadBuildsErr: boom},
			interfaceName: "lo1", subnet: "10.0.0.0/24", acquire: "loading build transactions",
		},
		{
			name: "exhausted",
			store: &fakeRunStore{ports: state.PortsFile{
				Addresses: []state.AddressAllocation{{Address: "10.0.0.2"}},
			}},
			interfaceName: "lo1", subnet: "10.0.0.0/30", acquire: "exhausted",
		},
		{
			name: "add address", store: &fakeRunStore{},
			address: &buildLeaseAddresses{addErr: boom}, interfaceName: "lo1",
			subnet: "10.0.0.0/24", acquire: "adding build address",
		},
		{
			name: "remove address", store: &fakeRunStore{},
			address: &buildLeaseAddresses{removeErr: boom}, interfaceName: "lo1",
			subnet: "10.0.0.0/24", release: "releasing build address",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			lease := NewBuildAddressLease(testCase.store, testCase.address, testCase.interfaceName, testCase.subnet)
			address, err := lease.Acquire(ctx, "a1b2c3d4e5")
			if testCase.acquire != "" && (err == nil || !strings.Contains(err.Error(), testCase.acquire)) {
				t.Fatalf("Acquire error = %v, want %q", err, testCase.acquire)
			}
			if testCase.release != "" {
				if err := lease.Release(ctx, "a1b2c3d4e5", "10.0.0.9"); err == nil ||
					!strings.Contains(err.Error(), testCase.release) {
					t.Fatalf("Release error = %v, want %q", err, testCase.release)
				}
			}
			_ = address
		})
	}
}
