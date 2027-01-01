package build

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/zfs"
)

func buildDatasetRoots(root string) (string, string) {
	trimmed := strings.TrimRight(root, "/")
	return trimmed + "/layers", trimmed + "/build"
}

func prepareBuildDatasets(ctx context.Context, datasets zfs.Manager, root string) (string, string, error) {
	layerRoot, buildRoot := buildDatasetRoots(root)
	for _, name := range []string{layerRoot, buildRoot} {
		if _, err := datasets.EnsureDataset(ctx, name); err != nil {
			return "", "", fmt.Errorf("preparing build dataset %s: %w", name, err)
		}
	}
	return layerRoot, buildRoot, nil
}

type zfsLayerPublisher struct {
	datasets zfs.Manager
	attempts int
	delay    time.Duration
	maxDelay time.Duration
	sleep    func(time.Duration)
}

func newZFSLayerPublisher(datasets zfs.Manager) *zfsLayerPublisher {
	return &zfsLayerPublisher{
		datasets: datasets,
		attempts: 5,
		delay:    100 * time.Millisecond,
		maxDelay: 2 * time.Second,
		sleep:    time.Sleep,
	}
}

func (p *zfsLayerPublisher) CreateWorkingClone(ctx context.Context, parentSnapshot, workDataset string) error {
	if err := p.datasets.Clone(ctx, parentSnapshot, workDataset); err != nil {
		return fmt.Errorf("cloning %s to %s: %w", parentSnapshot, workDataset, err)
	}
	mounted, err := p.datasets.GetProperty(ctx, workDataset, "mounted")
	if err != nil {
		return fmt.Errorf("checking whether %s is mounted: %w", workDataset, err)
	}
	if mounted != "yes" {
		if err := p.datasets.Mount(ctx, workDataset); err != nil {
			return fmt.Errorf("mounting build dataset %s: %w", workDataset, err)
		}
		mounted, err = p.datasets.GetProperty(ctx, workDataset, "mounted")
		if err != nil {
			return fmt.Errorf("checking whether %s is mounted: %w", workDataset, err)
		}
		if mounted != "yes" {
			return fmt.Errorf("build dataset %s is not mounted", workDataset)
		}
	}
	return nil
}

func (p *zfsLayerPublisher) Snapshot(ctx context.Context, dataset, snapshot string) error {
	if err := p.datasets.Snapshot(ctx, dataset, snapshot); err != nil {
		return fmt.Errorf("snapshotting %s@%s: %w", dataset, snapshot, err)
	}
	return nil
}

func (p *zfsLayerPublisher) Publish(
	ctx context.Context,
	workDataset, layerDataset, layerIdentity, parent, mode string,
) (bool, error) {
	if err := p.datasets.Rename(ctx, workDataset, layerDataset); err != nil {
		return false, fmt.Errorf("renaming %s to %s: %w", workDataset, layerDataset, err)
	}
	properties := []struct {
		key   string
		value string
	}{
		{key: "harry:layer", value: layerIdentity},
		{key: "harry:parent", value: parent},
		{key: "harry:mode", value: mode},
	}
	for _, property := range properties {
		if err := p.datasets.SetProperty(ctx, layerDataset, property.key, property.value); err != nil {
			rollbackErr := p.DestroyWorking(ctx, layerDataset)
			err = fmt.Errorf("setting %s on layer %s: %w", property.key, layerIdentity, err)
			if rollbackErr != nil {
				return true, errors.Join(err, fmt.Errorf("rolling back failed layer %s: %w", layerDataset, rollbackErr))
			}
			return true, err
		}
	}
	return true, nil
}

func (p *zfsLayerPublisher) DestroyWorking(ctx context.Context, workDataset string) error {
	mounted, err := p.datasets.GetProperty(ctx, workDataset, "mounted")
	if err != nil {
		if errors.Is(err, zfs.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("checking whether build dataset %s is mounted: %w", workDataset, err)
	}
	if mounted == "yes" {
		if err := p.datasets.Unmount(ctx, workDataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			return fmt.Errorf("unmounting build dataset %s: %w", workDataset, err)
		}
	}
	delay := p.delay
	for attempt := 1; attempt <= p.attempts; attempt++ {
		err := p.datasets.Destroy(ctx, workDataset, true)
		if err == nil || errors.Is(err, zfs.ErrNotFound) {
			return nil
		}
		if !errors.Is(err, zfs.ErrBusy) || attempt == p.attempts {
			return fmt.Errorf("destroying build dataset %s: %w", workDataset, err)
		}
		p.sleep(delay)
		if delay < p.maxDelay {
			if delay > p.maxDelay/2 {
				delay = p.maxDelay
			} else {
				delay *= 2
			}
		}
	}
	return nil
}
