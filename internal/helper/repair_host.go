package helper

import (
	"context"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
)

// RepairHost reconciles managed interfaces, bridges and pf anchors as root.
type RepairHost interface {
	ListInterfaces(ctx context.Context) ([]string, error)
	DeleteInterface(ctx context.Context, name string) error
	EnsureBridge(ctx context.Context, name, gatewayCIDR string) error
	ListAnchors(ctx context.Context) ([]string, error)
	DeleteAnchor(ctx context.Context, anchor string) error
	EnsureNetworkRules(ctx context.Context, networkID, externalInterface, subnet string) error
}

type repairHostAdapter struct {
	runner runner.CommandRunner
	vnet   *network.VNetAdapter
	pf     *network.PFAdapter
}

var _ RepairHost = (*repairHostAdapter)(nil)

func newRepairHostAdapter(commandRunner runner.CommandRunner) *repairHostAdapter {
	return &repairHostAdapter{
		runner: commandRunner, vnet: network.NewVNet(commandRunner), pf: network.NewPF(commandRunner),
	}
}

func (h *repairHostAdapter) ListInterfaces(ctx context.Context) ([]string, error) {
	result, err := h.runner.Run(ctx, network.DefaultIfconfigBinary, "-l")
	if err != nil {
		return nil, fmt.Errorf("listing interfaces: %w", err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("listing interfaces: %s", strings.TrimSpace(string(result.Stderr)))
	}
	return strings.Fields(string(result.Stdout)), nil
}

func (h *repairHostAdapter) DeleteInterface(ctx context.Context, name string) error {
	if err := h.vnet.DeleteBridge(ctx, name); err != nil {
		return fmt.Errorf("removing interface %s: %w", name, err)
	}
	return nil
}

func (h *repairHostAdapter) EnsureBridge(ctx context.Context, name, gatewayCIDR string) error {
	if _, err := h.vnet.EnsureBridge(ctx, name, gatewayCIDR, false); err != nil {
		return fmt.Errorf("creating bridge %s: %w", name, err)
	}
	return nil
}

func (h *repairHostAdapter) ListAnchors(ctx context.Context) ([]string, error) {
	result, err := h.runner.Run(ctx, network.DefaultPFCTLBinary, "-a", network.DefaultAnchor, "-sA")
	if err != nil {
		return nil, fmt.Errorf("listing pf anchors: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		lowered := strings.ToLower(stderr)
		if strings.Contains(lowered, "pf not enabled") || strings.Contains(lowered, "/dev/pf") ||
			strings.Contains(lowered, "no such anchor") {
			return nil, nil
		}
		return nil, fmt.Errorf("listing pf anchors: %s", stderr)
	}
	anchors := make([]string, 0)
	prefix := network.DefaultAnchor + "/"
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		anchor := strings.TrimSpace(line)
		if !strings.HasPrefix(anchor, prefix) {
			continue
		}
		id := strings.TrimPrefix(anchor, prefix)
		if strings.HasPrefix(id, "net-") {
			id = strings.TrimPrefix(id, "net-")
		}
		if !stateIDPattern.MatchString(id) {
			continue
		}
		anchors = append(anchors, anchor)
	}
	return anchors, nil
}

func (h *repairHostAdapter) DeleteAnchor(ctx context.Context, anchor string) error {
	if strings.HasPrefix(anchor, network.DefaultAnchor+"/net-") {
		id := strings.TrimPrefix(anchor, network.DefaultAnchor+"/net-")
		if err := h.pf.RemoveNetworkRules(ctx, id); err != nil {
			return fmt.Errorf("removing pf anchor %s: %w", anchor, err)
		}
		return nil
	}
	if strings.HasPrefix(anchor, network.DefaultAnchor+"/") {
		id := strings.TrimPrefix(anchor, network.DefaultAnchor+"/")
		if err := h.pf.RemoveRedirects(ctx, id); err != nil {
			return fmt.Errorf("removing pf anchor %s: %w", anchor, err)
		}
		return nil
	}
	return fmt.Errorf("removing pf anchor %s: unsupported anchor", anchor)
}

func (h *repairHostAdapter) EnsureNetworkRules(
	ctx context.Context, networkID, externalInterface, subnet string,
) error {
	if err := h.pf.ApplyNetworkRules(ctx, networkID, externalInterface, subnet); err != nil {
		return fmt.Errorf("ensuring pf rules for network %s: %w", networkID, err)
	}
	return nil
}
