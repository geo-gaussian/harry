package volume

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// ErrInvalidMount reports invalid mount syntax, sources, targets or conflicts.
var ErrInvalidMount = errors.New("invalid volume mount")

// MountRequest describes explicit, inherited and image-declared mounts.
type MountRequest struct {
	VolumeSpecs  []string
	VolumesFrom  []string
	ImageVolumes []string
}

// ResolveMounts validates and merges mounts using explicit > inherited > image
// precedence. It creates anonymous volumes only for uncovered image VOLUME
// paths and returns mounts in deterministic order.
func ResolveMounts(request MountRequest, volumes []jail.Volume, jails []jail.Jail,
	validate func(jail.Mount) error, anonymous func(string) (jail.Volume, error)) ([]jail.Mount, error) {
	result := make([]jail.Mount, 0)
	explicit := make(map[string]jail.Mount)
	for _, spec := range request.VolumeSpecs {
		mount, err := ParseMountSpec(spec, volumes)
		if err != nil {
			return nil, err
		}
		if _, ok := explicit[mount.Destination]; ok {
			return nil, fmt.Errorf("%w: duplicate mount destination %q", ErrInvalidMount, mount.Destination)
		}
		if validate != nil {
			if err := validate(mount); err != nil {
				return nil, err
			}
		}
		explicit[mount.Destination] = mount
		result = append(result, mount)
	}
	inherited := make(map[string]jail.Mount)
	for _, ref := range request.VolumesFrom {
		source, err := resolveMountSourceJail(ref, jails)
		if err != nil {
			return nil, err
		}
		for _, mount := range source.Mounts {
			inheritedMount := mount
			inheritedMount.Origin = jail.MountOriginVolumesFrom
			if _, overridden := explicit[inheritedMount.Destination]; overridden {
				continue
			}
			if prior, ok := inherited[inheritedMount.Destination]; ok {
				if prior != inheritedMount {
					return nil, fmt.Errorf("%w: inherited mount destination %q conflicts",
						ErrInvalidMount, inheritedMount.Destination)
				}
				continue
			}
			if validate != nil {
				if err := validate(inheritedMount); err != nil {
					return nil, err
				}
			}
			inherited[inheritedMount.Destination] = inheritedMount
			result = append(result, inheritedMount)
		}
	}
	used := make(map[string]bool, len(explicit)+len(inherited))
	for destination := range explicit {
		used[destination] = true
	}
	for destination := range inherited {
		used[destination] = true
	}
	for _, raw := range request.ImageVolumes {
		destination, err := normalizeMountDestination(raw)
		if err != nil {
			return nil, err
		}
		if used[destination] {
			continue
		}
		if anonymous == nil {
			return nil, fmt.Errorf("%w: no anonymous volume provider for %s", ErrInvalidMount, destination)
		}
		record, err := anonymous(destination)
		if err != nil {
			return nil, err
		}
		if record.Name == "" || record.Mountpoint == "" {
			return nil, fmt.Errorf("%w: anonymous volume for %s is incomplete", ErrInvalidMount, destination)
		}
		mount := jail.Mount{
			Source: record.Mountpoint, Destination: destination, Type: jail.MountTypeVolume,
			VolumeName: record.Name, Anonymous: true,
			Origin: jail.MountOriginImageVolume,
		}
		if validate != nil {
			if err := validate(mount); err != nil {
				return nil, err
			}
		}
		used[destination] = true
		result = append(result, mount)
	}
	return result, nil
}

// ParseMountSpec parses one -v/--volume value into a validated mount record.
func ParseMountSpec(spec string, volumes []jail.Volume) (jail.Mount, error) {
	if spec == "" || strings.TrimSpace(spec) != spec || hasControl(spec) {
		return jail.Mount{}, fmt.Errorf("%w: invalid volume specification %q", ErrInvalidMount, spec)
	}
	parts := strings.Split(spec, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return jail.Mount{}, fmt.Errorf(
			"%w: volume specification %q must be source:destination[:mode]",
			ErrInvalidMount,
			spec,
		)
	}
	source, destination := parts[0], parts[1]
	if source == "" {
		return jail.Mount{}, fmt.Errorf("%w: mount source must not be empty", ErrInvalidMount)
	}
	readOnly := false
	if len(parts) == 3 {
		var err error
		if readOnly, err = parseMountMode(parts[2]); err != nil {
			return jail.Mount{}, err
		}
	}
	destination, err := normalizeMountDestination(destination)
	if err != nil {
		return jail.Mount{}, err
	}
	if strings.HasPrefix(source, "/") || strings.HasPrefix(source, ".") {
		if !path.IsAbs(source) || source == "/" || path.Clean(source) != source || hasControl(source) {
			return jail.Mount{}, fmt.Errorf(
				"%w: bind source %q must be a normalized absolute non-root path",
				ErrInvalidMount,
				source,
			)
		}
		return jail.Mount{
			Source: source, Destination: destination, Type: jail.MountTypeBind,
			Origin: jail.MountOriginExplicit, ReadOnly: readOnly,
		}, nil
	}
	if strings.Contains(source, "/") {
		return jail.Mount{}, fmt.Errorf("%w: relative host path %q is not supported", ErrInvalidMount, source)
	}
	if !jail.ValidName(source) {
		return jail.Mount{}, fmt.Errorf("%w: invalid volume name %q", ErrInvalidMount, source)
	}
	record, err := resolveVolume(volumes, source)
	if err != nil {
		return jail.Mount{}, fmt.Errorf("%w: volume %s: %w", ErrInvalidMount, source, err)
	}
	return jail.Mount{
		Source: record.Mountpoint, Destination: destination, Type: jail.MountTypeVolume,
		VolumeName: record.Name, Anonymous: record.Anonymous,
		Origin: jail.MountOriginExplicit, ReadOnly: readOnly,
	}, nil
}

func normalizeMountDestination(value string) (string, error) {
	if value == "" || value == "/" || strings.TrimSpace(value) != value || hasControl(value) ||
		!path.IsAbs(value) || path.Clean(value) != value {
		return "", fmt.Errorf("%w: mount destination %q must be a normalized absolute non-root jail path",
			ErrInvalidMount, value)
	}
	return value, nil
}

func parseMountMode(raw string) (bool, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || hasControl(raw) {
		return false, fmt.Errorf("%w: invalid mount mode %q", ErrInvalidMount, raw)
	}
	readOnly, readWrite := false, false
	for _, option := range strings.Split(raw, ",") {
		switch strings.ToLower(option) {
		case "ro":
			if readOnly || readWrite {
				return false, fmt.Errorf("%w: conflicting mount mode %q", ErrInvalidMount, raw)
			}
			readOnly = true
		case "rw":
			if readOnly || readWrite {
				return false, fmt.Errorf("%w: conflicting mount mode %q", ErrInvalidMount, raw)
			}
			readWrite = true
		case "shared", "slave", "private", "rshared", "rslave", "rprivate":
			return false, fmt.Errorf("%w: unsupported mount propagation mode %q", ErrInvalidMount, option)
		default:
			return false, fmt.Errorf("%w: unsupported mount option %q", ErrInvalidMount, option)
		}
	}
	return readOnly, nil
}

func resolveMountSourceJail(ref string, jails []jail.Jail) (jail.Jail, error) {
	matches := make([]jail.Jail, 0, 1)
	for _, record := range jails {
		if record.Name == ref || record.ID == ref {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return jail.Jail{}, fmt.Errorf("%w: source jail %q not found", ErrInvalidMount, ref)
	case 1:
		source := matches[0]
		switch source.State {
		case jail.StateRunning, jail.StateStopped, jail.StateExited, jail.StatePaused:
			return source, nil
		default:
			return jail.Jail{}, fmt.Errorf("%w: source jail %s is in state %s", ErrInvalidMount, ref, source.State)
		}
	default:
		return jail.Jail{}, fmt.Errorf("%w: source jail %q is ambiguous", ErrInvalidMount, ref)
	}
}

// CreateAnonymousLocked creates an anonymous managed volume while the caller
// holds the state lock and persists the returned record with the caller's
// state transaction.
func (s *Service) CreateAnonymousLocked(ctx context.Context, volumes *state.VolumesFile) (jail.Volume, error) {
	root, err := normalizeDatasetRoot(s.datasetRoot)
	if err != nil {
		return jail.Volume{}, err
	}
	id, err := s.newID()
	if err != nil {
		return jail.Volume{}, fmt.Errorf("generating a volume id: %w", err)
	}
	if !volumeIDPattern.MatchString(id) {
		return jail.Volume{}, fmt.Errorf("%w: generated volume id %q", ErrInvalidOptions, id)
	}
	name := "volume-" + id
	for _, record := range volumes.Volumes {
		if record.ID == id {
			return jail.Volume{}, fmt.Errorf("%w: id %s", ErrAlreadyExists, id)
		}
		if record.Name == name {
			return jail.Volume{}, fmt.Errorf("%w: %s", ErrAlreadyExists, name)
		}
	}
	dataset := root + "/volumes/" + name
	mountpoint := "/" + dataset
	record := jail.Volume{
		ID: id, Name: name, Driver: "local", Dataset: dataset,
		Mountpoint: mountpoint, Anonymous: true, Scope: "local", CreatedAt: s.now().UTC(),
	}
	created, err := s.datasets.EnsureDataset(ctx, dataset)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("creating volume dataset %s: %w", dataset, err)
	}
	if !created {
		return jail.Volume{}, fmt.Errorf("%w: dataset %s", ErrStorageExists, dataset)
	}
	rollback := func(cause error) error {
		if err := s.datasets.Destroy(ctx, dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			return errors.Join(cause, fmt.Errorf("removing partial volume dataset %s: %w", dataset, err))
		}
		return cause
	}
	if err := s.datasets.SetProperty(ctx, dataset, "mountpoint", mountpoint); err != nil {
		return jail.Volume{}, rollback(fmt.Errorf("configuring volume dataset %s: %w", dataset, err))
	}
	volumes.Volumes = append(volumes.Volumes, record)
	return record, nil
}
