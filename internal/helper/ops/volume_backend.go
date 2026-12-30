package ops

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type volumeBackend interface {
	Create(
		ctx context.Context, params helper.VolumeCreateParams, existing []jail.Volume,
	) (jail.Volume, error)
	Destroy(ctx context.Context, record jail.Volume) error
	ValidateMounts(ctx context.Context, peer helper.PeerIdentity, mounts []jail.Mount) error
	Mount(ctx context.Context, root string, mounts []jail.Mount) error
	Unmount(ctx context.Context, root string, mounts []jail.Mount) error
}

type volumeMounter interface {
	Validate(ctx context.Context, mounts []jail.Mount) error
	MountAll(ctx context.Context, root string, mounts []jail.Mount) error
	UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error
}

type volumeSourceProber interface {
	Probe(ctx context.Context, peer helper.PeerIdentity, kind helper.SourceKind, path string) error
}

type volumeOperations struct {
	datasets helper.ZFSManager
	mounter  volumeMounter
	prober   volumeSourceProber
}

func newVolumeOperations(
	datasets helper.ZFSManager, mounter volumeMounter, prober volumeSourceProber,
) (*volumeOperations, error) {
	if datasets == nil || mounter == nil || prober == nil {
		return nil, errors.New("volume operations require dataset, mount and probe managers")
	}
	return &volumeOperations{datasets: datasets, mounter: mounter, prober: prober}, nil
}

type volumeRequestStore struct {
	state.Store
	volumes state.VolumesFile
	events  []state.Event
}

func (s *volumeRequestStore) Lock(ctx context.Context) (state.Unlock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return func() error { return nil }, nil
}

func (s *volumeRequestStore) LoadVolumes(ctx context.Context) (state.VolumesFile, error) {
	if err := ctx.Err(); err != nil {
		return state.VolumesFile{}, err
	}
	file := s.volumes
	file.Volumes = append([]jail.Volume(nil), s.volumes.Volumes...)
	return file, nil
}

func (s *volumeRequestStore) SaveVolumes(_ context.Context, file state.VolumesFile) error {
	file.SchemaVersion = state.VolumesSchemaVersion
	file.Volumes = append([]jail.Volume(nil), file.Volumes...)
	s.volumes = file
	return nil
}

func (s *volumeRequestStore) AppendEvent(ctx context.Context, event state.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.events = append(s.events, event)
	return nil
}

func (o *volumeOperations) Create(
	ctx context.Context, params helper.VolumeCreateParams, existing []jail.Volume,
) (jail.Volume, error) {
	if err := ctx.Err(); err != nil {
		return jail.Volume{}, err
	}
	store := &volumeRequestStore{
		volumes: state.VolumesFile{
			SchemaVersion: state.VolumesSchemaVersion,
			Volumes:       append([]jail.Volume(nil), existing...),
		},
	}
	service := volume.New(store, o.datasets, params.DatasetRoot)
	if params.Anonymous {
		return service.CreateAnonymousLocked(ctx, &store.volumes)
	}
	return service.Create(ctx, volume.CreateOptions{
		Name: params.Name, Driver: params.Driver, Labels: params.Labels, Options: params.Options,
	})
}

func (o *volumeOperations) Destroy(ctx context.Context, record jail.Volume) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.Dataset == "" {
		return fmt.Errorf("%w: volume dataset is empty", volume.ErrInvalidOptions)
	}
	if err := o.datasets.Destroy(ctx, record.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
		return err
	}
	return nil
}

func (o *volumeOperations) ValidateMounts(
	ctx context.Context, peer helper.PeerIdentity, mounts []jail.Mount,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, mount := range mounts {
		switch mount.Type {
		case jail.MountTypeBind:
			if err := o.prober.Probe(ctx, peer, helper.SourceBind, mount.Source); err != nil {
				return err
			}
		case jail.MountTypeVolume:
		default:
			return fmt.Errorf("%w: unsupported mount type %q", volume.ErrInvalidMount, mount.Type)
		}
	}
	return o.mounter.Validate(ctx, mounts)
}

func (o *volumeOperations) Mount(ctx context.Context, root string, mounts []jail.Mount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.mounter.MountAll(ctx, root, mounts)
}

func (o *volumeOperations) Unmount(ctx context.Context, root string, mounts []jail.Mount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.mounter.UnmountAll(ctx, root, mounts)
}
