package network

import (
	"context"
	"fmt"
)

func (a *PFAdapter) ValidateConfig(ctx context.Context, path string) error {
	result, err := a.runner.Run(ctx, a.binary, "-nf", path)
	if err != nil {
		return fmt.Errorf("validating %s: %w", path, err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -nf "+path, result.Stderr)
	}
	return nil
}

// ReloadConfig loads path into the live pf ruleset with pfctl -f.

func (a *PFAdapter) ReloadConfig(ctx context.Context, path string) error {
	result, err := a.runner.Run(ctx, a.binary, "-f", path)
	if err != nil {
		return fmt.Errorf("reloading %s: %w", path, err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -f "+path, result.Stderr)
	}
	return nil
}

// RenderRedirects returns the pf rules for one jail. A wildcard host address
// publishes on the external interface and on the host loopback, so the service
// is reachable from the host itself and from the LAN (R-12). A loopback host
// address publishes only the host-local rule; any other address publishes only
// that address on the external interface.
