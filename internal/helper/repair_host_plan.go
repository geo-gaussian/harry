// cspell:ignore Epairs

package helper

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/vnet"
)

var (
	repairBridgePattern = regexp.MustCompile(`^harry[0-9a-f]{8}$`)
	repairEpairPattern  = regexp.MustCompile(`^hv[0-9a-f]{8}[ab]$`)
)

type repairBridgePlan struct {
	name        string
	gatewayCIDR string
}

type repairNetworkRulesPlan struct {
	networkID, externalInterface, subnet string
}

func planHostResources(
	ctx context.Context, policy *Policy, plan *repairPlan, host RepairHost,
) error {
	interfaces, err := host.ListInterfaces(ctx)
	if err != nil {
		return fmt.Errorf("listing interfaces: %w", err)
	}
	anchors, err := host.ListAnchors(ctx)
	if err != nil {
		return fmt.Errorf("listing pf anchors: %w", err)
	}
	interfaceSet := make(map[string]bool, len(interfaces))
	for _, name := range interfaces {
		interfaceSet[name] = true
	}
	anchorSet := make(map[string]bool, len(anchors))
	for _, anchor := range anchors {
		anchorSet[anchor] = true
	}
	networks := append([]vnet.NetworkRecord(nil), plan.networks.Networks...)
	sort.Slice(networks, func(i, j int) bool {
		return networks[i].Name < networks[j].Name ||
			(networks[i].Name == networks[j].Name && networks[i].ID < networks[j].ID)
	})
	expectedBridges := map[string]repairBridgePlan{}
	expectedEpairs := map[string]bool{}
	networkIDs := map[string]bool{}
	jailIDs := map[string]bool{}
	for _, record := range plan.ownership.Records {
		if record.Kind == "jail" {
			jailIDs[record.ID] = true
		}
	}
	for _, record := range networks {
		networkIDs[record.ID] = true
		for _, membership := range record.Memberships {
			jailIDs[membership.JailID] = true
			if membership.EpairHost != "" {
				expectedEpairs[membership.EpairHost] = true
			}
			if membership.EpairJail != "" {
				expectedEpairs[membership.EpairJail] = true
			}
		}
		gateway, err := repairBridgeGateway(record)
		if err != nil {
			return fmt.Errorf("network %s: %w", record.ID, err)
		}
		expectedBridges[record.Bridge] = repairBridgePlan{
			name: record.Bridge, gatewayCIDR: gateway,
		}
		if interfaceSet[record.Bridge] {
			plan.checks = append(plan.checks, "bridge: "+record.Bridge)
		} else {
			plan.createBridges = append(plan.createBridges, repairBridgePlan{
				name: record.Bridge, gatewayCIDR: gateway,
			})
			plan.changes = append(plan.changes, "create bridge "+record.Bridge)
		}
	}
	sortedInterfaces := append([]string(nil), interfaces...)
	sort.Strings(sortedInterfaces)
	for _, name := range sortedInterfaces {
		switch {
		case repairBridgePattern.MatchString(name):
			if _, ok := expectedBridges[name]; !ok {
				plan.destroyInterfaces = append(plan.destroyInterfaces, name)
				plan.changes = append(plan.changes, "remove orphan bridge "+name)
			}
		case repairEpairPattern.MatchString(name):
			if !expectedEpairs[name] {
				plan.destroyInterfaces = append(plan.destroyInterfaces, name)
				plan.changes = append(plan.changes, "remove orphan interface "+name)
			}
		}
	}
	for _, record := range networks {
		if record.Internal {
			continue
		}
		anchor := network.DefaultAnchor + "/net-" + record.ID
		if anchorSet[anchor] {
			plan.checks = append(plan.checks, "pf anchor: "+anchor)
			continue
		}
		if len(policy.Managed.PublishedInterfaces) == 0 {
			plan.warnings = append(plan.warnings,
				"network "+record.Name+" has no published interface for pf rules")
			continue
		}
		plan.ensureNetworkRules = append(plan.ensureNetworkRules, repairNetworkRulesPlan{
			networkID: record.ID, externalInterface: policy.Managed.PublishedInterfaces[0],
			subnet: record.Subnet,
		})
		plan.changes = append(plan.changes, "ensure pf anchor "+anchor)
	}
	sortedJailIDs := make([]string, 0, len(jailIDs))
	for id := range jailIDs {
		sortedJailIDs = append(sortedJailIDs, id)
	}
	sort.Strings(sortedJailIDs)
	for _, id := range sortedJailIDs {
		anchor := network.DefaultAnchor + "/" + id
		if anchorSet[anchor] {
			plan.checks = append(plan.checks, "pf redirect anchor: "+anchor)
		}
	}
	sortedAnchors := append([]string(nil), anchors...)
	sort.Strings(sortedAnchors)
	for _, anchor := range sortedAnchors {
		networkPrefix := network.DefaultAnchor + "/net-"
		if strings.HasPrefix(anchor, networkPrefix) {
			if !networkIDs[strings.TrimPrefix(anchor, networkPrefix)] {
				plan.destroyAnchors = append(plan.destroyAnchors, anchor)
				plan.changes = append(plan.changes, "remove orphan pf anchor "+anchor)
			}
			continue
		}
		jailPrefix := network.DefaultAnchor + "/"
		if strings.HasPrefix(anchor, jailPrefix) &&
			!jailIDs[strings.TrimPrefix(anchor, jailPrefix)] {
			plan.destroyAnchors = append(plan.destroyAnchors, anchor)
			plan.changes = append(plan.changes, "remove orphan pf anchor "+anchor)
		}
	}
	return nil
}

func repairBridgeGateway(record vnet.NetworkRecord) (string, error) {
	prefix, err := netip.ParsePrefix(record.Subnet)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() {
		return "", fmt.Errorf("subnet %q is invalid", record.Subnet)
	}
	gateway, err := netip.ParseAddr(record.Gateway)
	if err != nil || !gateway.Is4() || !prefix.Contains(gateway) {
		return "", fmt.Errorf("gateway %q is invalid", record.Gateway)
	}
	return gateway.String() + "/" + fmt.Sprint(prefix.Bits()), nil
}

func applyRepairHost(ctx context.Context, plan repairPlan) error {
	host := plan.host
	if host == nil {
		return nil
	}
	for _, bridge := range plan.createBridges {
		if err := host.EnsureBridge(ctx, bridge.name, bridge.gatewayCIDR); err != nil {
			return fmt.Errorf("creating bridge %s: %w", bridge.name, err)
		}
	}
	for _, rules := range plan.ensureNetworkRules {
		if err := host.EnsureNetworkRules(ctx, rules.networkID, rules.externalInterface, rules.subnet); err != nil {
			return fmt.Errorf("ensuring pf rules for network %s: %w", rules.networkID, err)
		}
	}
	for _, name := range plan.destroyInterfaces {
		if err := host.DeleteInterface(ctx, name); err != nil {
			return fmt.Errorf("removing interface %s: %w", name, err)
		}
	}
	for _, anchor := range plan.destroyAnchors {
		if err := host.DeleteAnchor(ctx, anchor); err != nil {
			return fmt.Errorf("removing pf anchor %s: %w", anchor, err)
		}
	}
	return nil
}
