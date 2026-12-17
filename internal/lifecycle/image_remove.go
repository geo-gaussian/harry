package lifecycle

import (
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func sameImageDigest(first, second jail.Image) bool {
	if first.Digest != "" || second.Digest != "" {
		return first.Digest != "" && first.Digest == second.Digest
	}
	return first.Dataset != "" && first.Dataset == second.Dataset && first.Snapshot == second.Snapshot
}

func hasOtherTag(records []jail.Image, target jail.Image) bool {
	for _, record := range records {
		if record.Identity == target.Identity {
			continue
		}
		if sameImageDigest(record, target) {
			return true
		}
	}
	return false
}

func dependentImages(records []jail.Image, target jail.Image) []string {
	if target.Digest == "" {
		return nil
	}
	seen := make(map[string]bool)
	dependents := make([]string, 0)
	for _, record := range records {
		if record.Identity == target.Identity {
			continue
		}
		if record.Kind != jail.ImageBuilt || record.BaseImage != target.Digest {
			continue
		}
		if seen[record.Identity] {
			continue
		}
		seen[record.Identity] = true
		dependents = append(dependents, record.Identity)
	}
	sort.Strings(dependents)
	return dependents
}

func unreachableLayers(layers []jail.Layer, records []jail.Image, target jail.Image) ([]jail.Layer, error) {
	if target.Kind != jail.ImageBuilt {
		return nil, nil
	}
	reachable := make(map[string]bool)
	for _, record := range records {
		for _, identity := range record.Layers {
			reachable[identity] = true
		}
	}
	byIdentity := make(map[string]jail.Layer, len(layers))
	for _, layer := range layers {
		byIdentity[layer.Identity] = layer
	}
	removed := make([]jail.Layer, 0)
	seen := make(map[string]bool)
	for index := len(target.Layers) - 1; index >= 0; index-- {
		identity := target.Layers[index]
		if reachable[identity] || seen[identity] {
			continue
		}
		seen[identity] = true
		layer, ok := byIdentity[identity]
		if !ok {
			return nil, fmt.Errorf("%w: built image %s references missing layer %s",
				state.ErrStateCorrupt, target.Identity, identity)
		}
		removed = append(removed, layer)
	}
	return removed, nil
}

func withoutImage(records []jail.Image, identity string) []jail.Image {
	remaining := make([]jail.Image, 0, len(records))
	for _, record := range records {
		if record.Identity == identity {
			continue
		}
		remaining = append(remaining, record)
	}
	return remaining
}

func withoutLayers(layers []jail.Layer, removed []jail.Layer) []jail.Layer {
	if len(removed) == 0 {
		return layers
	}
	removedIdentities := make(map[string]bool, len(removed))
	for _, layer := range removed {
		removedIdentities[layer.Identity] = true
	}
	remaining := make([]jail.Layer, 0, len(layers))
	for _, layer := range layers {
		if removedIdentities[layer.Identity] {
			continue
		}
		remaining = append(remaining, layer)
	}
	return remaining
}
