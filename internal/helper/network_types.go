package helper

import "github.com/geo-gaussian/harry/internal/vnet"

// NetworkCreateParams is the closed helper network create request.
type NetworkCreateParams struct {
	Name     string            `json:"name"`
	Driver   string            `json:"driver,omitempty"`
	Subnet   string            `json:"subnet,omitempty"`
	Gateway  string            `json:"gateway,omitempty"`
	IPRange  string            `json:"ip_range,omitempty"`
	Internal bool              `json:"internal,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
}

// NetworkInspectParams is the closed helper network inspect request.
type NetworkInspectParams struct {
	Refs []string `json:"refs"`
}

// NetworkListParams is the closed helper network list request.
type NetworkListParams struct{}

// NetworkRemoveParams is the closed helper network remove request.
type NetworkRemoveParams struct {
	Ref string `json:"ref"`
}

// NetworkResult reports one helper-owned network.
type NetworkResult struct {
	Network vnet.NetworkRecord `json:"network"`
}

// NetworkInspectResult reports networks matching an inspect request.
type NetworkInspectResult struct {
	Networks []vnet.NetworkRecord `json:"networks"`
}

// NetworkListResult reports helper-owned networks.
type NetworkListResult struct {
	Networks []vnet.NetworkRecord `json:"networks"`
}
