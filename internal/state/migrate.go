package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

const (
	// imageIdentityProperty is the ZFS user property carrying the canonical
	// image identity.
	imageIdentityProperty = "harry-potter:identity"
	// imageEncodingProperty is the ZFS user property carrying the encoding
	// version of the image dataset name.
	imageEncodingProperty = "harry-potter:encoding"
)

type imageSchemaMigrator interface {
	MigrateImagesSchema(ctx context.Context) error
}

type jailSchemaMigrator interface {
	MigrateJailsSchema(ctx context.Context) error
}

// MigrateJailsSchema migrates a legacy v1 jails.json to v2 when the store
// supports it. Stores without on-disk schema metadata are left alone.
func MigrateJailsSchema(ctx context.Context, store Store) error {
	if migrator, ok := store.(jailSchemaMigrator); ok {
		return migrator.MigrateJailsSchema(ctx)
	}
	return nil
}

// MigrateImagesSchema migrates a legacy v1 or v2 images.json to v3 when the
// store supports it. Stores without on-disk schema metadata are left alone.
func MigrateImagesSchema(ctx context.Context, store Store) error {
	if migrator, ok := store.(imageSchemaMigrator); ok {
		return migrator.MigrateImagesSchema(ctx)
	}
	return nil
}

// readImagesRaw reads images.json and returns its validated v3 view with the
// legacy on-disk schema version (zero when already current).
func (s *FileStore) readImagesRaw(ctx context.Context) (ImagesFile, bool, int, error) {
	if err := ctx.Err(); err != nil {
		return ImagesFile{}, false, 0, err
	}
	filePath := s.path(ImagesName)
	data, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return ImagesFile{}, false, 0, nil
	}
	if err != nil {
		return ImagesFile{}, false, 0, fmt.Errorf("reading %s: %w", filePath, err)
	}
	var file ImagesFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ImagesFile{}, true, 0, corrupt(filePath, "%v", err)
	}
	version := file.SchemaVersion
	normalized, err := normalizeImagesFile(file, filePath)
	if err != nil {
		return ImagesFile{}, true, 0, err
	}
	if version == ImagesSchemaVersion {
		version = 0
	}
	return normalized, true, version, nil
}

func (s *FileStore) imagesOnDiskVersion(ctx context.Context) (int, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	filePath := s.path(ImagesName)
	data, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("reading %s: %w", filePath, err)
	}
	var header struct {
		SchemaVersion int          `json:"schema_version"`
		Images        []jail.Image `json:"images"`
		Layers        []jail.Layer `json:"layers"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return 0, 0, corrupt(filePath, "%v", err)
	}
	if err := checkImagesSchema(header.SchemaVersion, filePath); err != nil {
		return 0, 0, err
	}
	if header.SchemaVersion == SchemaVersion && len(header.Layers) != 0 {
		return 0, 0, corrupt(filePath, "v1 images file cannot contain layer records")
	}
	if header.SchemaVersion == ImagesSchemaVersion {
		return 0, 0, nil
	}
	return header.SchemaVersion, len(header.Images), nil
}

// MigrateImagesSchema rewrites a legacy v1 or v2 images.json as v3 and appends
// state.migrate. Read-only callers use LoadImages without writing.
func (s *FileStore) MigrateImagesSchema(ctx context.Context) error {
	file, found, legacyVersion, err := s.readImagesRaw(ctx)
	if err != nil || !found || legacyVersion == 0 {
		return err
	}
	if err := file.validate(s.path(ImagesName)); err != nil {
		return err
	}
	return s.SaveImages(ctx, file)
}

func (s *FileStore) jailsOnDiskVersion(ctx context.Context) (int, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	filePath := s.path(JailsName)
	data, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("reading %s: %w", filePath, err)
	}
	var header struct {
		SchemaVersion int         `json:"schema_version"`
		Jails         []jail.Jail `json:"jails"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return 0, 0, corrupt(filePath, "%v", err)
	}
	if err := checkJailsSchema(header.SchemaVersion, filePath); err != nil {
		return 0, 0, err
	}
	if header.SchemaVersion == JailsSchemaVersion {
		return 0, 0, nil
	}
	return header.SchemaVersion, len(header.Jails), nil
}

// MigrateJailsSchema rewrites a legacy v1 jails.json as v2 and appends
// state.migrate. Read-only callers use LoadJails without writing.
func (s *FileStore) MigrateJailsSchema(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file := JailsFile{}
	found, err := s.load(ctx, JailsName, &file)
	if err != nil || !found {
		return err
	}
	if err := file.validate(s.path(JailsName)); err != nil {
		return err
	}
	if file.SchemaVersion == JailsSchemaVersion {
		return nil
	}
	return s.SaveJails(ctx, file)
}

// ImageDatasets is the dataset subset the encoding migration needs. The ZFS
// adapter satisfies it.
type ImageDatasets interface {
	Exists(ctx context.Context, name string) (bool, error)
	Rename(ctx context.Context, from, to string) error
	GetProperty(ctx context.Context, dataset, key string) (string, error)
	SetProperty(ctx context.Context, dataset, key, value string) error
}

// MigrateImages renames image datasets whose recorded encoding version is
// older than targetVersion, following contracts/encoding.md. A record whose
// version is newer than targetVersion is refused and left untouched. The
// caller must hold the state lock.
func MigrateImages(
	ctx context.Context,
	store Store,
	datasets ImageDatasets,
	targetVersion int,
	encodeIdentity func(string) (string, error),
) error {
	images, err := store.LoadImages(ctx)
	if err != nil {
		return fmt.Errorf("loading images for migration: %w", err)
	}

	for i := range images.Images {
		record := &images.Images[i]
		if record.Kind == jail.ImageBuilt {
			continue
		}
		switch {
		case record.EncodingVersion > targetVersion:
			return fmt.Errorf(
				"%w: image %s records encoding version %d, newer than this binary's version %d; refusing to migrate %s",
				ErrEncodingVersion, record.Identity, record.EncodingVersion, targetVersion, record.Dataset)
		case record.EncodingVersion == targetVersion:
			continue
		}

		fromDataset := record.Dataset
		fromVersion := record.EncodingVersion
		toDataset, err := migrateImage(ctx, datasets, record, targetVersion, encodeIdentity)
		if err != nil {
			return err
		}
		record.Dataset = toDataset
		record.EncodingVersion = targetVersion

		if err := store.SaveImages(ctx, images); err != nil {
			return fmt.Errorf("saving migrated image %s: %w", record.Identity, err)
		}
		if err := store.AppendEvent(ctx, Event{
			Action:  "encoding.migrate",
			Subject: record.Identity,
			Outcome: OutcomeSuccess,
			Detail: map[string]any{
				"from_dataset": fromDataset,
				"to_dataset":   toDataset,
				"from_version": fromVersion,
				"to_version":   targetVersion,
			},
		}); err != nil {
			return fmt.Errorf("recording migration of %s: %w", record.Identity, err)
		}
	}
	return nil
}

func migrateImage(
	ctx context.Context,
	datasets ImageDatasets,
	record *jail.Image,
	targetVersion int,
	encodeIdentity func(string) (string, error),
) (string, error) {
	if record.Dataset == "" {
		return "", fmt.Errorf("image %s: no dataset to migrate from encoding version %d",
			record.Identity, record.EncodingVersion)
	}

	component, err := encodeIdentity(record.Identity)
	if err != nil {
		return "", fmt.Errorf("image %s: encoding identity at version %d: %w",
			record.Identity, targetVersion, err)
	}
	toDataset := path.Dir(record.Dataset) + "/" + component

	exists, err := datasets.Exists(ctx, toDataset)
	if err != nil {
		return "", fmt.Errorf("image %s: checking %s: %w", record.Identity, toDataset, err)
	}
	if exists {
		identity, err := datasets.GetProperty(ctx, toDataset, imageIdentityProperty)
		if err != nil {
			return "", fmt.Errorf("image %s: reading the identity of %s: %w", record.Identity, toDataset, err)
		}
		if identity != record.Identity {
			return "", fmt.Errorf("image %s: %s already exists with identity %q; refusing to migrate %s",
				record.Identity, toDataset, identity, record.Dataset)
		}
	} else if err := datasets.Rename(ctx, record.Dataset, toDataset); err != nil {
		return "", fmt.Errorf("image %s: renaming %s to %s: %w", record.Identity, record.Dataset, toDataset, err)
	}

	if err := datasets.SetProperty(ctx, toDataset, imageEncodingProperty, strconv.Itoa(targetVersion)); err != nil {
		return "", fmt.Errorf("image %s: recording encoding version %d on %s: %w",
			record.Identity, targetVersion, toDataset, err)
	}
	return toDataset, nil
}
