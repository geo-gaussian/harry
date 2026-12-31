package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// ErrInternalNetworkPublishing reports ports requested on an internal network.
var ErrInternalNetworkPublishing = errors.New("publishing ports on an internal network is not supported")

func primaryNetworkID(record jail.Jail) string {
	if record.NetworkMode != jail.NetworkModeVNET || len(record.Networks) == 0 {
		return ""
	}
	return record.Networks[0].NetworkID
}

func (r *Runner) requirePublishablePrimary(ctx context.Context, ref string) error {
	if r.networks == nil {
		return fmt.Errorf("%w: network membership manager is not configured", ErrInvalidOptions)
	}
	networks, err := r.networks.Inspect(ctx, []string{ref})
	if err != nil {
		return fmt.Errorf("inspecting primary network %q: %w", ref, err)
	}
	if len(networks) != 1 {
		return fmt.Errorf("%w: primary network %q was not found", ErrInvalidOptions, ref)
	}
	if networks[0].Internal {
		return fmt.Errorf("%w: %w: network %q is internal",
			ErrInvalidOptions, ErrInternalNetworkPublishing, networks[0].Name)
	}
	return nil
}

func (r *Runner) restoreRedirects(
	ctx context.Context, jailID string, allocations []state.PortAllocation, address string,
) error {
	if r.redirects == nil || len(allocations) == 0 {
		return nil
	}
	if _, err := r.redirects.ApplyRedirects(ctx, jailID, redirectsFor(allocations, address)); err != nil {
		return fmt.Errorf("restoring pf rules: %w", err)
	}
	return nil
}
