// Package network defines the loopback and pf(4) operations the domain
// services depend on.
package network

import "context"

// Redirect maps a host port to a jail port through a pf(4) rdr rule.
type Redirect struct {
	HostIP   string
	HostPort int
	JailIP   string
	JailPort int
	Protocol string
}

// Report describes what a check or a change observed.
type Report struct {
	Interface string
	Changes   []string
}

// AnchorVerifier checks that the pf anchor is part of the active ruleset.
type AnchorVerifier interface {
	VerifyAnchor(ctx context.Context, anchor string) error
}

// PFConfigManager validates and reloads the host pf.conf through pfctl.
type PFConfigManager interface {
	ValidateConfig(ctx context.Context, path string) error
	ReloadConfig(ctx context.Context, path string) error
}

// LoopbackManager manages the dedicated interface that carries jail addresses.
type LoopbackManager interface {
	// CheckOverlap refuses a CIDR that overlaps a route on another interface.
	CheckOverlap(ctx context.Context, ifName, cidr string) error
	CheckLoopback(ctx context.Context, ifName, cidr string) (Report, error)
	EnsureLoopback(ctx context.Context, ifName, cidr string, dryRun bool) (Report, error)
}

// Manager manages the jail address block and the harry pf anchor.
//
// Lifecycle rules are loaded only into harry/<jail-id> and removed with
// pfctl -a ... -F all. The lifecycle manager never runs pfctl -F or edits
// /etc/pf.conf; only host-setup uses PFConfigManager to validate and reload the
// delimited managed block.
type Manager interface {
	AnchorVerifier
	LoopbackManager
	ApplyRedirects(ctx context.Context, jailID string, rules []Redirect) (Report, error)
	RemoveRedirects(ctx context.Context, jailID string) error
	ListRedirects(ctx context.Context, jailID string) ([]Redirect, error)
}

// BridgeManager creates and removes managed bridge interfaces.
type BridgeManager interface {
	EnsureBridge(ctx context.Context, ifName, gatewayCIDR string, dryRun bool) (Report, error)
	DeleteBridge(ctx context.Context, ifName string) error
}

// EpairManager creates and removes deterministic epair pairs attached to a
// managed bridge.
type EpairManager interface {
	AttachEpair(ctx context.Context, bridge, hostName, jailName string) error
	DetachEpair(ctx context.Context, bridge, hostName string) error
}

// VNetManager manages managed bridges and epair attachments.
type VNetManager interface {
	BridgeManager
	EpairManager
}

// NetworkRulesManager manages per-network NAT and outbound pass anchors.
type NetworkRulesManager interface {
	ApplyNetworkRules(ctx context.Context, networkID, externalInterface, subnet string) error
	RemoveNetworkRules(ctx context.Context, networkID string) error
	PruneNetworkRules(ctx context.Context, keep map[string]bool) error
}

// ForwardingManager ensures IPv4 forwarding is enabled for external networks.
type ForwardingManager interface {
	EnsureForwarding(ctx context.Context) (bool, error)
}
