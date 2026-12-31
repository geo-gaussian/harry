package lifecycle

import (
	"context"
	"fmt"
	"path/filepath"
)

// provision clones the image snapshot and writes the persistent start script
// and jail configuration. It reports whether the clone exists for rollback.
func (r *Runner) provision(ctx context.Context, plan *runPlan) (bool, error) {
	record := plan.record
	snapshot := plan.image.Dataset + "@" + plan.image.Snapshot
	if err := r.datasets.Clone(ctx, snapshot, record.Dataset); err != nil {
		return false, fmt.Errorf("cloning %s: %w", snapshot, err)
	}
	if err := r.checkMounted(ctx, record.Dataset); err != nil {
		return true, err
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return true, fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err)
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return true, fmt.Errorf("dataset %s has an unusable mountpoint %q", record.Dataset, mountpoint)
	}
	plan.mountpoint = mountpoint
	if len(record.Mounts) > 0 {
		if r.mounts == nil {
			return true, fmt.Errorf("%w: mount manager is not configured", ErrInvalidOptions)
		}
		if err := r.mounts.MountAll(ctx, mountpoint, record.Mounts); err != nil {
			return true, fmt.Errorf("mounting volumes for %s: %w", record.Name, err)
		}
		plan.mounted = true
	}
	if err := r.writeJailFiles(ctx, *plan); err != nil {
		return true, err
	}
	return true, nil
}
