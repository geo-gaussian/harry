package state

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

var (
	volumeKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	volumeDrivers    = map[string]bool{"": true, "local": true, "zfs": true}
	volumeScopes     = map[string]bool{"": true, "local": true}
)

func checkVolumesSchema(version int, filePath string) error {
	switch {
	case version == VolumesSchemaVersion:
		return nil
	case version > VolumesSchemaVersion:
		return fmt.Errorf("%w: %s: schema version %d", ErrSchemaTooNew, filePath, version)
	default:
		return corrupt(filePath, "schema version %d is not %d", version, VolumesSchemaVersion)
	}
}

func (f VolumesFile) validate(filePath string) error {
	if err := checkVolumesSchema(f.SchemaVersion, filePath); err != nil {
		return err
	}

	ids := make(map[string]bool, len(f.Volumes))
	names := make(map[string]bool, len(f.Volumes))
	datasets := make(map[string]bool, len(f.Volumes))
	for _, volume := range f.Volumes {
		if !jailIDPattern.MatchString(volume.ID) {
			return corrupt(filePath, "volume id %q is not ten lowercase hexadecimal characters", volume.ID)
		}
		if !jailNamePattern.MatchString(volume.Name) {
			return corrupt(filePath, "volume %q has an invalid name %q", volume.ID, volume.Name)
		}
		if ids[volume.ID] {
			return corrupt(filePath, "volume id %q appears more than once", volume.ID)
		}
		if names[volume.Name] {
			return corrupt(filePath, "volume name %q appears more than once", volume.Name)
		}
		if !volumeDrivers[volume.Driver] {
			return corrupt(filePath, "volume %q has an unknown driver %q", volume.ID, volume.Driver)
		}
		if !volumeScopes[volume.Scope] {
			return corrupt(filePath, "volume %q has an unknown scope %q", volume.ID, volume.Scope)
		}
		if err := validateVolumeStorage(filePath, volume); err != nil {
			return err
		}
		if datasets[volume.Dataset] {
			return corrupt(filePath, "volume dataset %q appears more than once", volume.Dataset)
		}
		if volume.SizeBytes < 0 {
			return corrupt(filePath, "volume %q has a negative size", volume.ID)
		}
		if err := validateVolumeMap(filePath, volume.ID, "labels", volume.Labels); err != nil {
			return err
		}
		if err := validateVolumeMap(filePath, volume.ID, "options", volume.Options); err != nil {
			return err
		}
		ids[volume.ID] = true
		names[volume.Name] = true
		datasets[volume.Dataset] = true
	}
	return nil
}

func validateVolumeStorage(filePath string, volume jail.Volume) error {
	dataset := volume.Dataset
	if dataset == "" || strings.TrimSpace(dataset) != dataset || path.Clean(dataset) != dataset ||
		strings.HasPrefix(dataset, "/") || hasControl(dataset) {
		return corrupt(filePath, "volume %q dataset %q must be a clean relative dataset path", volume.ID, dataset)
	}
	component := path.Base(dataset)
	if component == "." || component == ".." || path.Base(path.Dir(dataset)) != "volumes" ||
		path.Dir(path.Dir(dataset)) == "." {
		return corrupt(filePath, "volume %q dataset %q must be under <root>/volumes/%s",
			volume.ID, dataset, component)
	}
	mountpoint := volume.Mountpoint
	if mountpoint == "" || mountpoint == "/" || !path.IsAbs(mountpoint) || path.Clean(mountpoint) != mountpoint ||
		strings.TrimSpace(mountpoint) != mountpoint || hasControl(mountpoint) {
		return corrupt(filePath, "volume %q mountpoint %q must be a normalized absolute non-root path",
			volume.ID, mountpoint)
	}
	if mountpoint != "/"+dataset {
		return corrupt(filePath, "volume %q mountpoint %q does not belong to dataset %q",
			volume.ID, mountpoint, dataset)
	}
	return nil
}

func validateVolumeMap(filePath, volumeID, field string, entries map[string]string) error {
	for key, value := range entries {
		if !volumeKeyPattern.MatchString(key) {
			return corrupt(filePath, "volume %q has an invalid %s key %q", volumeID, field, key)
		}
		if hasControl(value) {
			return corrupt(filePath, "volume %q %s value for %q contains control characters",
				volumeID, field, key)
		}
	}
	return nil
}

// LoadVolumes reads volumes.json and validates its schema and records.
func (s *FileStore) LoadVolumes(ctx context.Context) (VolumesFile, error) {
	file := VolumesFile{}
	found, err := s.load(ctx, VolumesName, &file)
	if err != nil {
		return VolumesFile{}, err
	}
	if !found {
		return VolumesFile{SchemaVersion: VolumesSchemaVersion}, nil
	}
	if err := file.validate(s.path(VolumesName)); err != nil {
		return VolumesFile{}, err
	}
	return file, nil
}

// SaveVolumes replaces volumes.json atomically as schema v1.
func (s *FileStore) SaveVolumes(ctx context.Context, file VolumesFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file.SchemaVersion = VolumesSchemaVersion
	if err := file.validate(s.path(VolumesName)); err != nil {
		return err
	}
	if _, err := s.LoadVolumes(ctx); err != nil {
		return err
	}
	return s.write(ctx, VolumesName, file)
}
