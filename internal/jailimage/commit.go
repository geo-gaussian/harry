package jailimage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var _ Service = (*Operations)(nil)

// Commit creates an immutable image layer from a jail's filesystem changes.
func (o *Operations) Commit(ctx context.Context, options CommitOptions) (jail.Image, error) {
	if err := ctx.Err(); err != nil {
		return jail.Image{}, err
	}
	if strings.TrimSpace(options.Jail) == "" {
		return jail.Image{}, fmt.Errorf("%w: commit needs a jail", ErrInvalidOptions)
	}
	if strings.TrimSpace(options.DatasetRoot) == "" {
		return jail.Image{}, fmt.Errorf("%w: dataset root is required", ErrInvalidOptions)
	}
	record, err := o.loadJail(ctx, options.Jail)
	if err != nil {
		return jail.Image{}, err
	}
	switch record.State {
	case jail.StateRunning, jail.StatePaused, jail.StateStopped, jail.StateExited:
	default:
		return jail.Image{}, fmt.Errorf("%w: jail %s is %s", ErrInvalidOptions, record.Name, record.State)
	}
	base, err := o.resolveBase(ctx, record)
	if err != nil {
		return jail.Image{}, err
	}
	root, err := o.jailRoot(ctx, record)
	if err != nil {
		return jail.Image{}, err
	}
	tagInput := strings.TrimSpace(options.Tag)
	if tagInput == "" {
		tagInput = strings.ToLower(record.Name) + ":latest"
	}
	repo, tag, err := parseCommitTag(tagInput)
	if err != nil {
		return jail.Image{}, err
	}
	config, err := o.commitConfig(ctx, base.Config, options.Changes, root)
	if err != nil {
		return jail.Image{}, err
	}
	changes, err := o.diffAgainstBase(ctx, record, base, root)
	if err != nil {
		return jail.Image{}, err
	}
	changeHash, err := o.changeDigest(changes, root)
	if err != nil {
		return jail.Image{}, err
	}
	configJSON, _ := json.Marshal(config)
	layerIdentity, _ := build.LayerIdentity(build.LayerInput{
		Parent: base.Digest, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "COMMIT", Args: []string{changeHash, build.RawDigest(configJSON)}},
	})
	layerDataset, _ := build.LayerDataset(options.DatasetRoot, layerIdentity)
	now := o.now().UTC()
	summary := commitSummary(record.Name, options.Author, options.Message)
	layerRecord := jail.Layer{
		Identity: layerIdentity, Parent: base.Digest, Mode: string(jailfile.ModeDocker),
		Instruction: summary, Dataset: layerDataset, Snapshot: build.LayerSnapshotName,
		CreatedAt: now,
	}

	existingImages, err := o.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	layerExists := false
	for _, layer := range existingImages.Layers {
		if layer.Identity == layerIdentity {
			snapshot, err := o.datasets.SnapshotExists(ctx, layer.Dataset, layer.Snapshot)
			if err != nil {
				return jail.Image{}, fmt.Errorf("checking layer snapshot %s: %w", layer.Identity, err)
			}
			if !snapshot {
				return jail.Image{}, fmt.Errorf("%w: layer %s snapshot is missing", ErrSourceUnavailable, layer.Identity)
			}
			layerRecord = layer
			layerExists = true
			break
		}
	}

	paused, snapshotCreated, createdLayer := false, false, false
	var snapshotName string
	cleanup := func(cause error) error {
		cleanupCtx := context.WithoutCancel(ctx)
		failures := []error{cause}
		if createdLayer {
			if err := o.datasets.Destroy(cleanupCtx, layerDataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
				failures = append(failures, fmt.Errorf("destroying commit layer %s: %w", layerDataset, err))
			}
		}
		if snapshotCreated {
			if err := o.datasets.DestroySnapshot(cleanupCtx, record.Dataset, snapshotName); err != nil {
				failures = append(failures, fmt.Errorf("destroying commit snapshot %s@%s: %w",
					record.Dataset, snapshotName, err))
			}
		}
		if paused {
			if err := o.signal(cleanupCtx, record, "-CONT", "resuming"); err != nil {
				failures = append(failures, err)
			}
		}
		failures = append(failures, o.commitFailureEvent(cleanupCtx, record.ID, failures[0]))
		return errors.Join(failures...)
	}

	if options.Pause && record.State == jail.StateRunning {
		if err := o.signal(ctx, record, "-STOP", "pausing"); err != nil {
			return jail.Image{}, cleanup(err)
		}
		paused = true
	}
	if !layerExists {
		if _, err := o.datasets.EnsureDataset(ctx, strings.TrimRight(options.DatasetRoot, "/")+"/layers"); err != nil {
			return jail.Image{}, cleanup(fmt.Errorf("preparing layer dataset root: %w", err))
		}
		if err := o.datasets.Snapshot(ctx, record.Dataset, build.LayerSnapshotName); err != nil {
			return jail.Image{}, cleanup(fmt.Errorf("snapshotting jail %s: %w", record.Name, err))
		}
		snapshotName = build.LayerSnapshotName
		snapshotCreated = true
		createdLayer = true
		if err := o.datasets.SendReceive(ctx, record.Dataset+"@"+snapshotName, layerDataset); err != nil {
			return jail.Image{}, cleanup(fmt.Errorf("creating commit layer: %w", err))
		}
		if err := o.datasets.DestroySnapshot(ctx, record.Dataset, snapshotName); err != nil {
			return jail.Image{}, cleanup(fmt.Errorf("removing temporary commit snapshot: %w", err))
		}
		snapshotCreated = false
		for _, property := range []struct{ key, value string }{
			{"harry:layer", layerIdentity}, {"harry:parent", base.Digest}, {"harry:mode", string(jailfile.ModeDocker)},
		} {
			if err := o.datasets.SetProperty(ctx, layerDataset, property.key, property.value); err != nil {
				return jail.Image{}, cleanup(fmt.Errorf("setting %s on commit layer: %w", property.key, err))
			}
		}
	}
	if paused {
		if err := o.signal(ctx, record, "-CONT", "resuming"); err != nil {
			return jail.Image{}, cleanup(err)
		}
		paused = false
	}
	recordImage := jail.Image{
		Identity: repo + ":" + tag + "@" + layerIdentity, Repository: repo, Tag: tag,
		Digest: layerIdentity, SizeBytes: 0, Architecture: base.Architecture,
		Release: base.Release, Kind: jail.ImageBuilt, BaseImage: base.Digest,
		Layers: append(append([]string(nil), base.Layers...), layerIdentity),
		Config: config, Dataset: layerDataset, Snapshot: build.LayerSnapshotName,
		EncodingVersion: encode.Version, CreatedAt: now,
	}
	_, err = o.registerCommit(ctx, recordImage, layerRecord, layerExists, record.ID)
	if err != nil {
		if createdLayer {
			if removeErr := o.datasets.Destroy(ctx, layerDataset, true); removeErr != nil &&
				!errors.Is(removeErr, zfs.ErrNotFound) {
				err = errors.Join(err, fmt.Errorf("destroying commit layer %s: %w", layerDataset, removeErr))
			}
			createdLayer = false
		}
		if eventErr := o.commitFailureEvent(ctx, record.ID, err); eventErr != nil {
			err = errors.Join(err, eventErr)
		}
		return jail.Image{}, err
	}
	return recordImage, nil
}
