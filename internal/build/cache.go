package build

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

// Cache error classes.
var (
	// ErrDanglingLayer reports a layer record whose snapshot or properties do
	// not match the immutable layer.
	ErrDanglingLayer = errors.New("layer snapshot is missing or mismatched")
	// ErrLayerConflict reports a --no-cache rebuild that differs from an
	// existing immutable layer.
	ErrLayerConflict = errors.New("rebuilt layer content conflicts with the immutable layer")
)

// StepInput is one instruction and its canonical content digest for planning.
type StepInput struct {
	Instruction   jailfile.Instruction
	ContentDigest string
}

// PlannedLayer is one deterministic layer scheduled by the build planner.
type PlannedLayer struct {
	Index         int
	Parent        string
	Identity      string
	Mode          jailfile.Mode
	Instruction   jailfile.Instruction
	ContentDigest string
	Summary       string
	Skipped       bool
	SkipPhase     string
}

// PlanLayers derives deterministic chained layer identities. A change at a
// position changes that layer and every descendant while earlier layers stay
// identical.
func PlanLayers(parentIdentity string, mode jailfile.Mode, steps []StepInput) ([]PlannedLayer, error) {
	parent := parentIdentity
	planned := make([]PlannedLayer, 0, len(steps))
	for index, step := range steps {
		identity, err := LayerIdentity(LayerInput{
			Parent: parent, Mode: mode, Instruction: step.Instruction,
			ContentDigest: step.ContentDigest,
		})
		if err != nil {
			return nil, fmt.Errorf("planning step %d: %w", index+1, err)
		}
		skipPhase := ""
		if step.Instruction.Skipped {
			skipPhase = strconv.Itoa(step.Instruction.SkipPhase)
		}
		planned = append(planned, PlannedLayer{
			Index:         index,
			Parent:        parent,
			Identity:      identity,
			Mode:          mode,
			Instruction:   step.Instruction,
			ContentDigest: step.ContentDigest,
			Summary:       step.Instruction.SafeSummary(),
			Skipped:       step.Instruction.Skipped,
			SkipPhase:     skipPhase,
		})
		parent = identity
	}
	return planned, nil
}

// CacheAction tells the build engine whether to reuse, execute or rebuild a
// planned step.
type CacheAction string

const (
	// CacheReuse reuses an immutable layer without executing anything.
	CacheReuse CacheAction = "reuse"
	// CacheExecute executes a cache-miss step and publishes a new layer.
	CacheExecute CacheAction = "execute"
	// CacheRebuild executes every instruction for --no-cache.
	CacheRebuild CacheAction = "rebuild"
)

// CacheDecision is the result of a cache lookup for one planned step.
type CacheDecision struct {
	Action   CacheAction
	Existing *jail.Layer
}

// Cache resolves layer records and immutable ZFS snapshots for build steps.
type Cache struct {
	store       state.Store
	datasets    zfs.Manager
	datasetRoot string
}

// NewCache returns a cache over state and ZFS adapters.
func NewCache(store state.Store, datasets zfs.Manager, datasetRoot string) *Cache {
	return &Cache{store: store, datasets: datasets, datasetRoot: datasetRoot}
}

// Lookup reports whether identity has a valid layer record and immutable
// snapshot. A missing record is a cache miss; a record with a missing snapshot,
// dataset or mismatched property is refused as dangling.
func (c *Cache) Lookup(ctx context.Context, identity string) (jail.Layer, bool, error) {
	images, err := c.store.LoadImages(ctx)
	if err != nil {
		return jail.Layer{}, false, fmt.Errorf("loading layer records: %w", err)
	}
	var found *jail.Layer
	for index := range images.Layers {
		if images.Layers[index].Identity == identity {
			record := images.Layers[index]
			found = &record
			break
		}
	}
	if found == nil {
		return jail.Layer{}, false, nil
	}
	expected, err := LayerDataset(c.datasetRoot, identity)
	if err != nil {
		return jail.Layer{}, false, err
	}
	if found.Dataset != expected {
		return jail.Layer{}, false, fmt.Errorf("%w: dataset %q does not match %q",
			state.ErrStateCorrupt, found.Dataset, expected)
	}
	exists, err := c.datasets.SnapshotExists(ctx, found.Dataset, LayerSnapshotName)
	if err != nil {
		return jail.Layer{}, false, fmt.Errorf("checking snapshot for layer %s: %w", identity, err)
	}
	if !exists {
		return jail.Layer{}, false, fmt.Errorf("%w: %s@%s", ErrDanglingLayer, found.Dataset, LayerSnapshotName)
	}
	properties := []struct {
		key  string
		want string
	}{
		{key: "harry-potter:layer", want: found.Identity},
		{key: "harry-potter:parent", want: found.Parent},
		{key: "harry-potter:mode", want: found.Mode},
	}
	for _, property := range properties {
		got, err := c.datasets.GetProperty(ctx, found.Dataset, property.key)
		if err != nil {
			return jail.Layer{}, false, fmt.Errorf("reading %s on layer %s: %w", property.key, identity, err)
		}
		if got != property.want {
			return jail.Layer{}, false, fmt.Errorf("%w: layer %s %s is %q, want %q",
				state.ErrStateCorrupt, identity, property.key, got, property.want)
		}
	}
	return *found, true, nil
}

// Decide selects reuse, execution or --no-cache rebuild for a planned step.
func (c *Cache) Decide(ctx context.Context, planned PlannedLayer, noCache bool) (CacheDecision, error) {
	layer, found, err := c.Lookup(ctx, planned.Identity)
	if err != nil {
		return CacheDecision{}, err
	}
	if noCache {
		decision := CacheDecision{Action: CacheRebuild}
		if found {
			decision.Existing = &layer
		}
		return decision, nil
	}
	if found {
		return CacheDecision{Action: CacheReuse, Existing: &layer}, nil
	}
	return CacheDecision{Action: CacheExecute}, nil
}

// CheckConflict refuses a --no-cache rebuild whose content differs from an
// existing immutable layer.
func CheckConflict(planned PlannedLayer, existing *jail.Layer, contentEqual bool) error {
	if existing == nil || contentEqual {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrLayerConflict, planned.Identity)
}
