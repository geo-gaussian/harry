package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

// NetworkSpec selects one managed network for a new jail.
type NetworkSpec struct {
	Name    string
	IP      string
	Aliases []string
}

// NetworkConnectRequest asks the helper to create or confirm a membership.
type NetworkConnectRequest struct {
	Network   string
	JailID    string
	JailName  string
	IPAddress string
	Aliases   []string
}

// NetworkMembershipManager is the helper-backed membership seam.
type NetworkMembershipManager interface {
	ConnectJail(
		ctx context.Context, request NetworkConnectRequest,
	) (vnet.NetworkRecord, vnet.NetworkMembership, error)
	DisconnectJail(
		ctx context.Context, network, jail string, force bool,
	) (vnet.NetworkRecord, vnet.NetworkMembership, error)
	Inspect(ctx context.Context, refs []string) ([]vnet.NetworkRecord, error)
}

type createdMembership struct {
	network    vnet.NetworkRecord
	membership vnet.NetworkMembership
}

func (c createdMembership) endpoint() jail.NetworkEndpoint {
	return jail.NetworkEndpoint{
		NetworkID: c.network.ID, NetworkName: c.network.Name,
		EpairHost: c.membership.EpairHost, EpairJail: c.membership.EpairJail,
		IPAddress: c.membership.IPAddress,
		Aliases:   append([]string(nil), c.membership.Aliases...),
	}
}

func resolveNetworkSpecs(options RunOptions) ([]NetworkSpec, error) {
	if len(options.Networks) == 0 {
		return nil, nil
	}
	if options.IP != "" && len(options.Networks) != 1 {
		return nil, fmt.Errorf("%w: --ip requires exactly one network", ErrInvalidOptions)
	}
	specs := make([]NetworkSpec, len(options.Networks))
	seen := make(map[string]bool, len(options.Networks))
	for index, spec := range options.Networks {
		if spec.Name == "" || strings.TrimSpace(spec.Name) != spec.Name {
			return nil, fmt.Errorf("%w: network name %q is invalid", ErrInvalidOptions, spec.Name)
		}
		if seen[spec.Name] {
			return nil, fmt.Errorf("%w: network %q is selected more than once", ErrInvalidOptions, spec.Name)
		}
		seen[spec.Name] = true
		if index == 0 && options.IP != "" {
			if spec.IP != "" && spec.IP != options.IP {
				return nil, fmt.Errorf("%w: --ip %q conflicts with network address %q",
					ErrInvalidOptions, options.IP, spec.IP)
			}
			spec.IP = options.IP
		}
		if spec.IP != "" {
			address, err := netip.ParseAddr(spec.IP)
			if err != nil || !address.Is4() || address.String() != spec.IP {
				return nil, fmt.Errorf("%w: network address %q is not a canonical IPv4 address",
					ErrInvalidOptions, spec.IP)
			}
		}
		if len(spec.Aliases) == 0 && len(options.NetworkAliases) > 0 {
			spec.Aliases = append([]string(nil), options.NetworkAliases...)
		}
		specs[index] = spec
	}
	return specs, nil
}

type defaultNetworkEnsurer interface {
	EnsureDefaultNetwork(ctx context.Context, name, subnet string) (vnet.NetworkRecord, error)
}

func (r *Runner) ensureDefaultNetwork(ctx context.Context, specs []NetworkSpec, subnet string) error {
	for _, spec := range specs {
		if spec.Name != "harry" {
			continue
		}
		provider, ok := r.networks.(defaultNetworkEnsurer)
		if !ok {
			return nil
		}
		if _, err := provider.EnsureDefaultNetwork(ctx, spec.Name, subnet); err != nil {
			return fmt.Errorf("ensuring default network %q: %w", spec.Name, err)
		}
		return nil
	}
	return nil
}

func (r *Runner) connectNetworks(
	ctx context.Context, id, name string, specs []NetworkSpec,
) ([]createdMembership, error) {
	if r.networks == nil {
		return nil, fmt.Errorf("%w: network membership manager is not configured", ErrInvalidOptions)
	}
	created := make([]createdMembership, 0, len(specs))
	for _, spec := range specs {
		network, membership, err := r.networks.ConnectJail(ctx, NetworkConnectRequest{
			Network: spec.Name, JailID: id, JailName: name,
			IPAddress: spec.IP, Aliases: spec.Aliases,
		})
		if err != nil {
			if len(created) == 0 {
				return nil, err
			}
			return nil, errors.Join(err, r.rollbackCreatedNetworks(ctx, id, name, created))
		}
		created = append(created, createdMembership{network: network, membership: membership})
	}
	return created, nil
}

func (r *Runner) rollbackCreatedNetworks(
	ctx context.Context, id, name string, created []createdMembership,
) error {
	cleanupCtx := context.WithoutCancel(ctx)
	failures := make([]error, 0)
	for _, item := range created {
		if _, _, err := r.networks.DisconnectJail(cleanupCtx, item.network.ID, id, false); err != nil {
			failures = append(failures, fmt.Errorf("disconnecting network %s: %w", item.network.Name, err))
		}
	}
	if r.jails != nil {
		if err := r.jails.Remove(cleanupCtx, name); err != nil && !errors.Is(err, jail.ErrNotFound) {
			failures = append(failures, fmt.Errorf("removing jail ownership for %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}
