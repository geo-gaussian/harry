package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// NetworkConnectOptions controls one network connect operation.
type NetworkConnectOptions struct {
	IPAddress string
	Aliases   []string
}

func (r *Runner) rollbackNetworkConnect(
	ctx context.Context, networkID, jailID string, cause error,
) error {
	if r.networks == nil {
		return cause
	}
	_, _, err := r.networks.DisconnectJail(context.WithoutCancel(ctx), networkID, jailID, true)
	if err != nil {
		return errors.Join(cause, fmt.Errorf("rolling back network membership: %w", err))
	}
	return cause
}

func (r *Runner) restoreNetworkMembership(
	ctx context.Context, target jail.Jail, endpoint jail.NetworkEndpoint, cause error,
) error {
	_, _, err := r.networks.ConnectJail(context.WithoutCancel(ctx), NetworkConnectRequest{
		Network: endpoint.NetworkID, JailID: target.ID, JailName: target.Name,
		IPAddress: endpoint.IPAddress, Aliases: endpoint.Aliases,
	})
	if err != nil {
		return errors.Join(cause, fmt.Errorf("restoring network membership: %w", err))
	}
	return cause
}

// ConnectNetwork adds one managed network membership to an existing VNET jail.
func (r *Runner) ConnectNetwork(
	ctx context.Context, ref, network string, options NetworkConnectOptions,
) (jail.Jail, error) {
	if r.networks == nil {
		return jail.Jail{}, fmt.Errorf("%w: network membership manager is not configured", ErrInvalidOptions)
	}
	if network == "" || strings.TrimSpace(network) != network {
		return jail.Jail{}, fmt.Errorf("%w: network reference is invalid", ErrInvalidOptions)
	}
	if options.IPAddress != "" {
		address, err := netip.ParseAddr(options.IPAddress)
		if err != nil || !address.Is4() || address.String() != options.IPAddress {
			return jail.Jail{}, fmt.Errorf("%w: network address %q is not a canonical IPv4 address",
				ErrInvalidOptions, options.IPAddress)
		}
	}
	records, err := r.reconcileRecords(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	if err := jail.RequireVNETNetwork(target); err != nil {
		return jail.Jail{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	if err := r.ensureDefaultNetwork(ctx, []NetworkSpec{{Name: network}}, r.defaults.Subnet); err != nil {
		return jail.Jail{}, err
	}
	created, membership, err := r.networks.ConnectJail(ctx, NetworkConnectRequest{
		Network: network, JailID: target.ID, JailName: target.Name,
		IPAddress: options.IPAddress, Aliases: options.Aliases,
	})
	if err != nil {
		return jail.Jail{}, err
	}
	endpoint := createdMembership{network: created, membership: membership}.endpoint()
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, r.rollbackNetworkConnect(ctx, created.ID, target.ID,
			fmt.Errorf("locking state: %w", err))
	}
	defer func() {
		_ = unlock()
	}()
	file, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, r.rollbackNetworkConnect(ctx, created.ID, target.ID,
			fmt.Errorf("loading jails: %w", err))
	}
	for index := range file.Jails {
		record := &file.Jails[index]
		if record.ID != target.ID {
			continue
		}
		for _, existing := range record.Networks {
			if existing.NetworkID == endpoint.NetworkID {
				return jail.Jail{}, r.rollbackNetworkConnect(ctx, created.ID, target.ID,
					fmt.Errorf("%w: jail %s already records network %s",
						ErrInvalidOptions, record.Name, endpoint.NetworkName))
			}
		}
		record.Networks = append(append([]jail.NetworkEndpoint(nil), record.Networks...), endpoint)
		if record.Address == "" {
			record.Address = endpoint.IPAddress
		}
		if err := r.store.SaveJails(ctx, file); err != nil {
			return jail.Jail{}, r.rollbackNetworkConnect(ctx, created.ID, target.ID,
				fmt.Errorf("saving connected jail: %w", err))
		}
		return *record, nil
	}
	return jail.Jail{}, r.rollbackNetworkConnect(ctx, created.ID, target.ID,
		fmt.Errorf("%w: %s", ErrJailNotFound, target.ID))
}

// DisconnectNetwork removes one managed network membership from a VNET jail.
func (r *Runner) DisconnectNetwork(
	ctx context.Context, ref, network string, force bool,
) (jail.Jail, error) {
	if r.networks == nil {
		return jail.Jail{}, fmt.Errorf("%w: network membership manager is not configured", ErrInvalidOptions)
	}
	if network == "" || strings.TrimSpace(network) != network {
		return jail.Jail{}, fmt.Errorf("%w: network reference is invalid", ErrInvalidOptions)
	}
	records, err := r.reconcileRecords(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	if err := jail.RequireVNETNetwork(target); err != nil {
		return jail.Jail{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	index := -1
	for candidate, endpoint := range target.Networks {
		if endpoint.NetworkID == network || endpoint.NetworkName == network {
			index = candidate
			break
		}
	}
	if index < 0 {
		if !force {
			return jail.Jail{}, fmt.Errorf("%w: jail %s is not connected to network %s",
				ErrInvalidOptions, target.Name, network)
		}
		if _, _, err := r.networks.DisconnectJail(ctx, network, target.ID, true); err != nil {
			return jail.Jail{}, err
		}
		return target, nil
	}
	if len(target.Networks) == 1 {
		return jail.Jail{}, fmt.Errorf("%w: cannot disconnect the last network from %s",
			ErrInvalidOptions, target.Name)
	}
	primaryWithPorts := index == 0 && len(target.Ports) > 0
	if primaryWithPorts && !force {
		return jail.Jail{}, fmt.Errorf(
			"%w: disconnecting the primary network with published ports requires --force",
			ErrInvalidOptions)
	}
	if primaryWithPorts && r.redirects == nil {
		return jail.Jail{}, fmt.Errorf("%w: publishing ports needs a pf adapter", ErrInvalidOptions)
	}
	endpoint := target.Networks[index]
	if _, _, err := r.networks.DisconnectJail(ctx, endpoint.NetworkID, target.ID, force); err != nil {
		return jail.Jail{}, err
	}
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
			fmt.Errorf("locking state: %w", err))
	}
	defer func() {
		_ = unlock()
	}()
	file, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
			fmt.Errorf("loading jails: %w", err))
	}
	for recordIndex := range file.Jails {
		record := &file.Jails[recordIndex]
		if record.ID != target.ID {
			continue
		}
		updated := *record
		remaining := make([]jail.NetworkEndpoint, 0, len(record.Networks)-1)
		for _, existing := range record.Networks {
			if existing.NetworkID != endpoint.NetworkID {
				remaining = append(remaining, existing)
			}
		}
		updated.Networks = remaining
		if endpoint.NetworkID == target.Networks[0].NetworkID && len(remaining) > 0 {
			updated.Address = remaining[0].IPAddress
		}
		if primaryWithPorts {
			updated.Ports = nil
		}
		var originalPorts state.PortsFile
		var oldAllocations []state.PortAllocation
		if primaryWithPorts {
			originalPorts, err = r.store.LoadPorts(ctx)
			if err != nil {
				return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
					fmt.Errorf("loading port allocations: %w", err))
			}
			for _, allocation := range originalPorts.Ports {
				if allocation.JailID == target.ID {
					oldAllocations = append(oldAllocations, allocation)
				}
			}
			if err := r.redirects.RemoveRedirects(ctx, target.ID); err != nil {
				return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
					fmt.Errorf("removing pf rules: %w", err))
			}
			updatedPorts := originalPorts
			updatedPorts.Ports = make([]state.PortAllocation, 0, len(originalPorts.Ports))
			for _, allocation := range originalPorts.Ports {
				if allocation.JailID != target.ID {
					updatedPorts.Ports = append(updatedPorts.Ports, allocation)
				}
			}
			if err := r.store.SavePorts(ctx, updatedPorts); err != nil {
				restoreErr := r.restoreRedirects(ctx, target.ID, oldAllocations, target.Address)
				return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
					errors.Join(fmt.Errorf("saving released port allocations: %w", err), restoreErr))
			}
		}
		file.Jails[recordIndex] = updated
		if err := r.store.SaveJails(ctx, file); err != nil {
			failures := []error{fmt.Errorf("saving disconnected jail: %w", err)}
			if primaryWithPorts {
				if err := r.store.SavePorts(ctx, originalPorts); err != nil {
					failures = append(failures, fmt.Errorf("restoring port allocations: %w", err))
				}
				if err := r.restoreRedirects(ctx, target.ID, oldAllocations, target.Address); err != nil {
					failures = append(failures, err)
				}
			}
			return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
				errors.Join(failures...))
		}
		return updated, nil
	}
	return jail.Jail{}, r.restoreNetworkMembership(ctx, target, endpoint,
		fmt.Errorf("%w: %s", ErrJailNotFound, target.ID))
}
