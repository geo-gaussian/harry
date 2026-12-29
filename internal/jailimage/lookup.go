package jailimage

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry/internal/jail"
)

// WithLayerLookup overrides how an existing immutable layer is resolved.
func (o *Operations) WithLayerLookup(lookup LayerLookup) *Operations {
	if o != nil {
		o.layerLookup = lookup
	}
	return o
}

func (o *Operations) findLayer(
	ctx context.Context, identity, dataset, snapshot string,
) (jail.Layer, bool, error) {
	if o.layerLookup != nil {
		return o.layerLookup(ctx, identity, dataset, snapshot)
	}
	existingImages, err := o.store.LoadImages(ctx)
	if err != nil {
		return jail.Layer{}, false, fmt.Errorf("loading images: %w", err)
	}
	for _, layer := range existingImages.Layers {
		if layer.Identity != identity {
			continue
		}
		exists, err := o.datasets.SnapshotExists(ctx, layer.Dataset, layer.Snapshot)
		if err != nil {
			return jail.Layer{}, false, fmt.Errorf("checking layer snapshot %s: %w", layer.Identity, err)
		}
		if !exists {
			return jail.Layer{}, false, fmt.Errorf(
				"%w: layer %s snapshot is missing", ErrSourceUnavailable, layer.Identity,
			)
		}
		return layer, true, nil
	}
	return jail.Layer{}, false, nil
}

// ResolveJail resolves one jail by unique ID or name.
func ResolveJail(records []jail.Jail, ref string) (jail.Jail, error) {
	return resolveJailRecord(records, ref)
}
