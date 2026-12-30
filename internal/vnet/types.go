// Package vnet defines managed IPv4 bridge networks, memberships, leases and
// deterministic address allocation for VNET jails.
package vnet

import "time"

const (
	// DriverBridge is the only supported network driver.
	DriverBridge = "bridge"
	// MembershipActive marks an attached membership.
	MembershipActive = "active"
	// MembershipDetached marks a disconnected membership.
	MembershipDetached = "detached"
)

// NetworkRecord is one helper-authoritative managed network.
type NetworkRecord struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Driver      string              `json:"driver"`
	Subnet      string              `json:"subnet"`
	Gateway     string              `json:"gateway"`
	IPRange     string              `json:"ip_range,omitempty"`
	Internal    bool                `json:"internal,omitempty"`
	Labels      map[string]string   `json:"labels,omitempty"`
	OwnerUID    uint32              `json:"owner_uid"`
	Bridge      string              `json:"bridge"`
	Memberships []NetworkMembership `json:"memberships,omitempty"`
	CreatedAt   time.Time           `json:"created_at"`
	IPv6        bool                `json:"ipv6"`
}

// NetworkMembership is one jail attachment to a managed network.
type NetworkMembership struct {
	ID        string    `json:"id"`
	NetworkID string    `json:"network_id"`
	JailID    string    `json:"jail_id"`
	OwnerUID  uint32    `json:"owner_uid"`
	IPAddress string    `json:"ip_address"`
	Aliases   []string  `json:"aliases,omitempty"`
	EpairHost string    `json:"epair_host"`
	EpairJail string    `json:"epair_jail"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

// AddressLease is one helper-authoritative address allocation.
type AddressLease struct {
	NetworkID    string    `json:"network_id"`
	Address      string    `json:"address"`
	PrefixLen    int       `json:"prefix_len"`
	OwnerUID     uint32    `json:"owner_uid"`
	ResourceKind string    `json:"resource_kind"`
	ResourceID   string    `json:"resource_id"`
	AllocatedAt  time.Time `json:"allocated_at"`
}
