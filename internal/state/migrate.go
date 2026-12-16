package state

import (
	"context"
	"fmt"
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

// MigrateImagesSchema migrates a v1 images.json to v2 when the store supports
// it. Stores without on-disk schema metadata are left alone.
func MigrateImagesSchema(ctx context.Context, store Store) error {
	if migrator, ok := store.(imageSchemaMigrator); ok {
		return migrator.MigrateImagesSchema(ctx)
	}
	return nil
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
