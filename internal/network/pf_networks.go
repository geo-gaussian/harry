package network

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/geo-gaussian/harry/internal/runner"
)

const (
	networkAnchorPrefix = DefaultAnchor + "/net-"
	// DefaultSysctlBinary is the fixed path to sysctl(8).
	DefaultSysctlBinary = "/sbin/sysctl"
)

var (
	_ NetworkRulesManager = (*PFAdapter)(nil)
	_ ForwardingManager   = (*ForwardingAdapter)(nil)
)

func networkAnchor(networkID string) (string, error) {
	if !jailIDPattern.MatchString(networkID) {
		return "", fmt.Errorf("pfctl: invalid network id %q", networkID)
	}
	return networkAnchorPrefix + networkID, nil
}

// RenderNetworkRules returns the outbound NAT and pass rules for one external
// VNET network.
func RenderNetworkRules(networkID, externalInterface, subnet string) ([]byte, error) {
	if _, err := networkAnchor(networkID); err != nil {
		return nil, err
	}
	externalInterface = strings.TrimSpace(externalInterface)
	if !interfacePattern.MatchString(externalInterface) {
		return nil, fmt.Errorf("pf: external interface %q is not valid", externalInterface)
	}
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() ||
		prefix.Bits() < 8 || prefix.Bits() > 30 {
		return nil, fmt.Errorf("pf: network subnet %q is not a canonical IPv4 prefix", subnet)
	}
	var rules strings.Builder
	fmt.Fprintf(&rules, "nat on %s inet from %s to any -> (%s)\n",
		externalInterface, prefix, externalInterface)
	fmt.Fprintf(&rules, "pass out on %s inet from %s to any keep state\n",
		externalInterface, prefix)
	return []byte(rules.String()), nil
}

// ApplyNetworkRules replaces the rules inside harry/net-<networkID>.
func (a *PFAdapter) ApplyNetworkRules(
	ctx context.Context, networkID, externalInterface, subnet string,
) error {
	anchor, err := networkAnchor(networkID)
	if err != nil {
		return err
	}
	rules, err := RenderNetworkRules(networkID, externalInterface, subnet)
	if err != nil {
		return err
	}
	result, err := a.runner.RunInput(ctx, bytes.NewReader(rules), a.binary, "-a", anchor, "-f", "-")
	if err != nil {
		return fmt.Errorf("applying pf network rules for %s: %w", networkID, err)
	}
	if result.ExitCode != 0 {
		return pfFailure("applying pf network rules for "+networkID, result.Stderr)
	}
	return nil
}

// RemoveNetworkRules flushes harry/net-<networkID>, tolerating disabled pf and
// missing anchors.
func (a *PFAdapter) RemoveNetworkRules(ctx context.Context, networkID string) error {
	anchor, err := networkAnchor(networkID)
	if err != nil {
		return err
	}
	result, err := a.runner.Run(ctx, a.binary, "-a", anchor, "-F", "all")
	if err != nil {
		return fmt.Errorf("removing pf network rules for %s: %w", networkID, err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) || pfAnchorMissing(stderr) {
			return nil
		}
		return pfFailure("removing pf network rules for "+networkID, result.Stderr)
	}
	return nil
}

// PruneNetworkRules removes every managed network anchor not present in keep.
func (a *PFAdapter) PruneNetworkRules(ctx context.Context, keep map[string]bool) error {
	result, err := a.runner.Run(ctx, a.binary, "-a", DefaultAnchor, "-sA")
	if err != nil {
		return fmt.Errorf("listing pf anchors: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) || pfAnchorMissing(stderr) {
			return nil
		}
		return pfFailure("listing pf anchors", result.Stderr)
	}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		anchor := strings.TrimSpace(line)
		if !strings.HasPrefix(anchor, networkAnchorPrefix) {
			continue
		}
		id := strings.TrimPrefix(anchor, networkAnchorPrefix)
		if !jailIDPattern.MatchString(id) || keep[id] {
			continue
		}
		if err := a.RemoveNetworkRules(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// ForwardingAdapter reads and enables IPv4 forwarding through sysctl.
type ForwardingAdapter struct {
	runner runner.CommandRunner
	binary string
}

// NewForwarding returns an adapter that runs the fixed sysctl binary through r.
func NewForwarding(r runner.CommandRunner) *ForwardingAdapter {
	return &ForwardingAdapter{runner: r, binary: DefaultSysctlBinary}
}

// EnsureForwarding reports whether it enabled IPv4 forwarding.
func (a *ForwardingAdapter) EnsureForwarding(ctx context.Context) (bool, error) {
	result, err := a.runner.Run(ctx, a.binary, "-n", "net.inet.ip.forwarding")
	if err != nil {
		return false, fmt.Errorf("reading IPv4 forwarding: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fmt.Errorf("reading IPv4 forwarding: %s",
			strings.TrimSpace(string(result.Stderr)))
	}
	switch strings.TrimSpace(string(result.Stdout)) {
	case "1":
		return false, nil
	case "0":
	default:
		return false, fmt.Errorf("IPv4 forwarding reported an unexpected value")
	}
	result, err = a.runner.Run(ctx, a.binary, "-w", "net.inet.ip.forwarding=1")
	if err != nil {
		return false, fmt.Errorf("enabling IPv4 forwarding: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fmt.Errorf("enabling IPv4 forwarding: %s",
			strings.TrimSpace(string(result.Stderr)))
	}
	return true, nil
}
