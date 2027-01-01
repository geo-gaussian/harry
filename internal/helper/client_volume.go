package helper

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
)

// ClientVolume exposes typed volume operations and helper-backed mount seams.
type ClientVolume struct {
	client      *Client
	datasetRoot string
}

var _ interface {
	Validate(context.Context, []jail.Mount) error
	MountAll(context.Context, string, []jail.Mount) error
	UnmountAll(context.Context, string, []jail.Mount) error
} = (*ClientVolume)(nil)

// NewVolumeClient validates the helper client and dataset root configuration.
func NewVolumeClient(client *Client, datasetRoot string) (*ClientVolume, error) {
	if client == nil {
		return nil, errors.New("volume client requires a helper client")
	}
	if datasetRoot == "" || strings.TrimSpace(datasetRoot) != datasetRoot {
		return nil, errors.New("volume client requires a dataset root")
	}
	return &ClientVolume{client: client, datasetRoot: datasetRoot}, nil
}

func (c *ClientVolume) configured() error {
	if c == nil || c.client == nil {
		return errors.New("volume client is not configured")
	}
	return nil
}

func (c *ClientVolume) call(
	ctx context.Context, operation string, params any, result any,
) error {
	return mapVolumeClientError(
		c.client.Call(ctx, CallOptions{Operation: operation, Params: params}, result), operation,
	)
}

// Create creates a named volume through the helper.
func (c *ClientVolume) Create(ctx context.Context, options volume.CreateOptions) (jail.Volume, error) {
	if err := c.configured(); err != nil {
		return jail.Volume{}, err
	}
	var result VolumeResult
	err := c.call(ctx, "volume.create", VolumeCreateParams{
		DatasetRoot: c.datasetRoot, Name: options.Name, Driver: options.Driver,
		Labels: options.Labels, Options: options.Options,
	}, &result)
	if err != nil {
		return jail.Volume{}, err
	}
	return result.Volume, nil
}

// CreateAnonymous creates a helper-owned anonymous volume.
func (c *ClientVolume) CreateAnonymous(ctx context.Context) (jail.Volume, error) {
	if err := c.configured(); err != nil {
		return jail.Volume{}, err
	}
	var result VolumeResult
	err := c.call(ctx, "volume.create", VolumeCreateParams{
		DatasetRoot: c.datasetRoot, Anonymous: true,
	}, &result)
	if err != nil {
		return jail.Volume{}, err
	}
	return result.Volume, nil
}

// Remove removes one helper-owned volume by name or ID.
func (c *ClientVolume) Remove(ctx context.Context, ref string) (jail.Volume, error) {
	if err := c.configured(); err != nil {
		return jail.Volume{}, err
	}
	var result VolumeResult
	if err := c.call(ctx, "volume.remove", VolumeRemoveParams{
		DatasetRoot: c.datasetRoot, Ref: ref,
	}, &result); err != nil {
		return jail.Volume{}, err
	}
	return result.Volume, nil
}

// RemoveAll removes each referenced volume and joins all failures.
func (c *ClientVolume) RemoveAll(ctx context.Context, refs []string) ([]jail.Volume, error) {
	removed := make([]jail.Volume, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := c.Remove(ctx, ref)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		removed = append(removed, record)
	}
	return removed, errors.Join(failures...)
}

// Prune removes the supplied helper-owned volume references.
func (c *ClientVolume) Prune(ctx context.Context, refs []string) (volume.PruneReport, error) {
	if err := c.configured(); err != nil {
		return volume.PruneReport{}, err
	}
	var result VolumePruneResult
	if err := c.call(ctx, "volume.prune", VolumePruneParams{
		DatasetRoot: c.datasetRoot, Refs: refs,
	}, &result); err != nil {
		return volume.PruneReport{}, err
	}
	report := volume.PruneReport{
		Removed: append([]jail.Volume(nil), result.Removed...),
		Failed:  append([]string(nil), result.Failed...),
	}
	if len(result.Failed) > 0 {
		return report, fmt.Errorf("volume prune failed for %s", strings.Join(result.Failed, ", "))
	}
	return report, nil
}

// Validate checks helper ownership and mount sources without mounting.
func (c *ClientVolume) Validate(ctx context.Context, mounts []jail.Mount) error {
	if err := c.configured(); err != nil {
		return err
	}
	return c.call(ctx, "volume.mount", VolumeMountParams{
		DatasetRoot: c.datasetRoot, Mounts: mounts, ValidateOnly: true,
	}, nil)
}

// MountAll validates and mounts volumes and bind sources under root.
func (c *ClientVolume) MountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	if err := c.configured(); err != nil {
		return err
	}
	return c.call(ctx, "volume.mount", VolumeMountParams{
		DatasetRoot: c.datasetRoot, Root: root, Mounts: mounts,
	}, nil)
}

// UnmountAll force-unmounts mounts beneath root in reverse order.
func (c *ClientVolume) UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	if err := c.configured(); err != nil {
		return err
	}
	return c.call(ctx, "volume.unmount", VolumeUnmountParams{
		DatasetRoot: c.datasetRoot, Root: root, Mounts: mounts,
	}, nil)
}

func mapVolumeClientError(err error, operation string) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	invalid := volume.ErrInvalidOptions
	mountOperation := operation == "volume.mount" || operation == "volume.unmount"
	if mountOperation {
		invalid = volume.ErrInvalidMount
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument, protocol.CodeInvalidPath, protocol.CodePathEscape:
		return fmt.Errorf("%w: %w", invalid, detail)
	case protocol.CodeNotFound:
		if mountOperation {
			return fmt.Errorf("%w: mount source: %w", invalid, detail)
		}
		return fmt.Errorf("%w: %w", volume.ErrNotFound, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", volume.ErrAlreadyExists, detail)
	case protocol.CodeBusy:
		return fmt.Errorf("%w: %w", volume.ErrInUse, detail)
	case protocol.CodeUnauthorized, protocol.CodeNotOwner:
		return fmt.Errorf("%w: %w", volume.ErrPermission, detail)
	case protocol.CodeUnavailable:
		return fmt.Errorf("%w: %w", volume.ErrUnavailable, detail)
	default:
		return err
	}
}
