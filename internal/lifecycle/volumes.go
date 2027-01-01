package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func (r *Runner) resolveRunMounts(ctx context.Context, options RunOptions, imageVolumes []string,
	volumes *state.VolumesFile, jails []jail.Jail) ([]jail.Mount, []jail.Volume, error) {
	created := make([]jail.Volume, 0)
	var validate func(jail.Mount) error
	if r.mounts != nil {
		validate = func(mount jail.Mount) error { return r.mounts.Validate(ctx, []jail.Mount{mount}) }
	}
	anonymous := func(string) (jail.Volume, error) {
		if r.volumes != nil {
			record, err := r.volumes.CreateAnonymous(ctx)
			if err != nil {
				return jail.Volume{}, err
			}
			volumes.Volumes = append(volumes.Volumes, record)
			created = append(created, record)
			return record, nil
		}
		service := volume.New(r.store, r.datasets, options.DatasetRoot)
		record, err := service.CreateAnonymousLocked(ctx, volumes)
		if err != nil {
			return jail.Volume{}, err
		}
		created = append(created, record)
		return record, nil
	}
	mounts, err := volume.ResolveMounts(volume.MountRequest{
		VolumeSpecs: options.Volumes, VolumesFrom: options.VolumesFrom, ImageVolumes: imageVolumes,
	}, volumes.Volumes, jails, validate, anonymous)
	if err != nil {
		return nil, nil, errors.Join(err, r.cleanupCreatedVolumes(ctx, created))
	}
	if len(mounts) > 0 && r.mounts == nil {
		return nil, nil, errors.Join(fmt.Errorf("%w: mount manager is not configured",
			ErrInvalidOptions), r.cleanupCreatedVolumes(ctx, created))
	}
	return mounts, created, nil
}
func (r *Runner) cleanupCreatedVolumes(ctx context.Context, created []jail.Volume) error {
	failures := make([]error, 0)
	for _, record := range created {
		if r.volumes != nil {
			if _, err := r.volumes.Remove(ctx, record.ID); err != nil && !errors.Is(err, volume.ErrNotFound) {
				failures = append(failures, fmt.Errorf("removing anonymous volume %s: %w", record.Name, err))
			}
			continue
		}
		if err := r.datasets.Destroy(ctx, record.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			failures = append(failures, fmt.Errorf("removing anonymous volume dataset %s: %w", record.Dataset, err))
		}
	}
	return errors.Join(failures...)
}
