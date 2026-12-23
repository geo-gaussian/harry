package build

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

type cacheStore struct {
	state.Store
	images  state.ImagesFile
	loadErr error
}

func (s *cacheStore) LoadImages(context.Context) (state.ImagesFile, error) {
	if s.loadErr != nil {
		return state.ImagesFile{}, s.loadErr
	}
	return s.images, nil
}

type cacheZFS struct {
	zfs.Manager
	snapshotErr   error
	exists        bool
	snapshotCalls []string
	getErrAt      string
	getErr        error
	properties    map[string]string
	propertyCalls []string
	cloneCalls    int
}

func (z *cacheZFS) SnapshotExists(_ context.Context, dataset, snapshot string) (bool, error) {
	z.snapshotCalls = append(z.snapshotCalls, dataset+"@"+snapshot)
	if z.snapshotErr != nil {
		return false, z.snapshotErr
	}
	return z.exists, nil
}

func (z *cacheZFS) GetProperty(_ context.Context, _, key string) (string, error) {
	z.propertyCalls = append(z.propertyCalls, key)
	if key == z.getErrAt {
		return "", z.getErr
	}
	if value, ok := z.properties[key]; ok {
		return value, nil
	}
	return "", nil
}

func (z *cacheZFS) Clone(context.Context, string, string) error {
	z.cloneCalls++
	return errors.New("unexpected clone")
}

func cacheFixture(t *testing.T) (*Cache, *cacheStore, *cacheZFS, jail.Layer) {
	t.Helper()
	identity := "sha256:" + strings.Repeat("a", 64)
	layer := jail.Layer{
		Identity: identity, Parent: "sha256:" + strings.Repeat("b", 64),
		Mode: "docker", Instruction: "COPY app /app", Snapshot: "layer",
		Dataset: "zroot/azkaban/layers/" + strings.Repeat("a", 64),
	}
	store := &cacheStore{images: state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion,
		Layers:        []jail.Layer{layer},
	}}
	properties := map[string]string{
		"harry-potter:layer":  layer.Identity,
		"harry-potter:parent": layer.Parent,
		"harry-potter:mode":   layer.Mode,
	}
	datasets := &cacheZFS{exists: true, properties: properties}
	return NewCache(store, datasets, "zroot/azkaban"), store, datasets, layer
}

func TestCacheLookupHitMissAndDangling(t *testing.T) {
	ctx := context.Background()
	cache, store, datasets, layer := cacheFixture(t)
	got, found, err := cache.Lookup(ctx, layer.Identity)
	if err != nil || !found || got.Identity != layer.Identity {
		t.Fatalf("Lookup hit = %+v, %v, %v", got, found, err)
	}
	if datasets.cloneCalls != 0 || len(datasets.snapshotCalls) != 1 ||
		datasets.snapshotCalls[0] != layer.Dataset+"@layer" || len(datasets.propertyCalls) != 3 {
		t.Errorf("hit calls = clones=%d snapshots=%v properties=%v",
			datasets.cloneCalls, datasets.snapshotCalls, datasets.propertyCalls)
	}
	// Missing record is a miss with no host checks.
	cache, _, datasets, _ = cacheFixture(t)
	_, found, err = cache.Lookup(ctx, "sha256:"+strings.Repeat("f", 64))
	if err != nil || found {
		t.Fatalf("Lookup miss = %v, %v", found, err)
	}
	if len(datasets.snapshotCalls) != 0 || len(datasets.propertyCalls) != 0 {
		t.Error("miss performed host checks")
	}
	// State load error.
	cache, store, _, layer = cacheFixture(t)
	store.loadErr = errors.New("load")
	if _, _, err := cache.Lookup(ctx, layer.Identity); err == nil || !strings.Contains(err.Error(), "load") {
		t.Errorf("Lookup load error = %v", err)
	}
	// Dataset expectation and root errors.
	cache, store, _, layer = cacheFixture(t)
	store.images.Layers[0].Dataset = "other/dataset"
	if _, _, err := cache.Lookup(ctx, layer.Identity); !errors.Is(err, state.ErrStateCorrupt) {
		t.Errorf("Lookup dataset mismatch error = %v", err)
	}
	cache, _, _, layer = cacheFixture(t)
	cache.datasetRoot = ""
	if _, _, err := cache.Lookup(ctx, layer.Identity); err == nil {
		t.Error("Lookup with empty dataset root returned no error")
	}
	// Snapshot and property failures.
	cache, _, datasets, layer = cacheFixture(t)
	datasets.snapshotErr = errors.New("snapshot")
	if _, _, err := cache.Lookup(ctx, layer.Identity); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Errorf("Lookup snapshot error = %v", err)
	}
	cache, _, datasets, layer = cacheFixture(t)
	datasets.exists = false
	if _, _, err := cache.Lookup(ctx, layer.Identity); !errors.Is(err, ErrDanglingLayer) {
		t.Errorf("Lookup dangling error = %v", err)
	}
	for _, property := range []struct {
		key   string
		value string
	}{
		{key: "harry-potter:layer", value: "wrong"},
		{key: "harry-potter:parent", value: "wrong"},
		{key: "harry-potter:mode", value: "wrong"},
	} {
		cache, _, datasets, layer = cacheFixture(t)
		datasets.properties[property.key] = property.value
		if _, _, err := cache.Lookup(ctx, layer.Identity); !errors.Is(err, state.ErrStateCorrupt) {
			t.Errorf("Lookup %s mismatch error = %v", property.key, err)
		}
	}
	cache, _, datasets, layer = cacheFixture(t)
	datasets.getErrAt = "harry-potter:parent"
	datasets.getErr = errors.New("get")
	if _, _, err := cache.Lookup(ctx, layer.Identity); err == nil || !strings.Contains(err.Error(), "get") {
		t.Errorf("Lookup get error = %v", err)
	}
}

func TestCacheDecideAndConflict(t *testing.T) {
	ctx := context.Background()
	cache, _, _, layer := cacheFixture(t)
	planned := PlannedLayer{Identity: layer.Identity}
	decision, err := cache.Decide(ctx, planned, false)
	if err != nil || decision.Action != CacheReuse || decision.Existing == nil ||
		decision.Existing.Identity != layer.Identity {
		t.Fatalf("Decide hit = %+v, %v", decision, err)
	}
	missing := PlannedLayer{Identity: "sha256:" + strings.Repeat("f", 64)}
	decision, err = cache.Decide(ctx, missing, false)
	if err != nil || decision.Action != CacheExecute || decision.Existing != nil {
		t.Fatalf("Decide miss = %+v, %v", decision, err)
	}
	decision, err = cache.Decide(ctx, planned, true)
	if err != nil || decision.Action != CacheRebuild || decision.Existing == nil {
		t.Fatalf("Decide rebuild hit = %+v, %v", decision, err)
	}
	decision, err = cache.Decide(ctx, missing, true)
	if err != nil || decision.Action != CacheRebuild || decision.Existing != nil {
		t.Fatalf("Decide rebuild miss = %+v, %v", decision, err)
	}
	cache, _, datasets, layer := cacheFixture(t)
	datasets.exists = false
	if _, err := cache.Decide(ctx, PlannedLayer{Identity: layer.Identity}, false); !errors.Is(err, ErrDanglingLayer) {
		t.Errorf("Decide dangling error = %v", err)
	}
	if err := CheckConflict(planned, nil, false); err != nil {
		t.Errorf("CheckConflict without existing = %v", err)
	}
	if err := CheckConflict(planned, &layer, true); err != nil {
		t.Errorf("CheckConflict equal = %v", err)
	}
	if err := CheckConflict(planned, &layer, false); !errors.Is(err, ErrLayerConflict) ||
		!strings.Contains(err.Error(), planned.Identity) {
		t.Errorf("CheckConflict conflict = %v", err)
	}
}

func TestPlanLayersAndPositionalInvalidation(t *testing.T) {
	base := "sha256:" + strings.Repeat("a", 64)
	steps := []StepInput{
		{Instruction: jailfile.Instruction{Kind: "COPY", Args: []string{"a", "/app"},
			Modifiers: jailfile.Modifiers{Exclude: []string{"*.tmp"}}}, ContentDigest: "sha256:1"},
		{Instruction: jailfile.Instruction{Kind: "RUN", Form: jailfile.CommandShell, Command: "echo one"}},
		{Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"SECRET=hidden"}}},
		{Instruction: jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data"}, Skipped: true, SkipPhase: 3}},
	}
	planned, err := PlanLayers(base, jailfile.ModeDocker, steps)
	if err != nil {
		t.Fatalf("PlanLayers error: %v", err)
	}
	if len(planned) != 4 || planned[0].Parent != base || planned[1].Parent != planned[0].Identity ||
		planned[0].Index != 0 || planned[2].Skipped || planned[3].Skipped != true ||
		planned[3].SkipPhase != "3" || planned[2].Summary != "ENV <redacted>" {
		t.Errorf("planned layers = %+v", planned)
	}
	for _, layer := range planned {
		if strings.Contains(layer.Summary, "hidden") {
			t.Errorf("summary leaked ENV value: %q", layer.Summary)
		}
	}
	changedSteps := append([]StepInput(nil), steps...)
	changedSteps[1].Instruction.Command = "echo two"
	changed, err := PlanLayers(base, jailfile.ModeDocker, changedSteps)
	if err != nil {
		t.Fatal(err)
	}
	if changed[0].Identity != planned[0].Identity {
		t.Error("change at step 2 invalidated earlier step 1")
	}
	if changed[1].Identity == planned[1].Identity || changed[2].Identity == planned[2].Identity {
		t.Error("change at step 2 did not invalidate step 2 and descendant")
	}
	if changed[2].Parent != changed[1].Identity {
		t.Error("descendant parent does not chain to changed parent")
	}
	// Content digest stability for excluded paths keeps the plan identical.
	sameSteps := append([]StepInput(nil), steps...)
	again, err := PlanLayers(base, jailfile.ModeDocker, sameSteps)
	if err != nil || again[0].Identity != planned[0].Identity {
		t.Errorf("unchanged plan differs: %v", err)
	}
	if _, err := PlanLayers(base, jailfile.ModeDocker, nil); err != nil {
		t.Errorf("empty plan error: %v", err)
	}
	if _, err := PlanLayers(base, jailfile.ModeDocker, []StepInput{{Instruction: jailfile.Instruction{Kind: "COPY"}}}); err == nil ||
		!strings.Contains(err.Error(), "planning step 1") {
		t.Errorf("invalid plan error = %v", err)
	}
}

func TestPlanRuntimeDirectiveInvalidationAndLegacySkippedReuse(t *testing.T) {
	base := "sha256:" + strings.Repeat("a", 64)
	health := &jail.Healthcheck{Form: jail.CommandExec, Args: []string{"check"}, Interval: "30s",
		Timeout: "5s", StartPeriod: "0s", Retries: 3}
	steps := []StepInput{
		{Instruction: jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}}},
		{Instruction: jailfile.Instruction{Kind: "STOPSIGNAL", Args: []string{"SIGTERM"}}},
		{Instruction: jailfile.Instruction{Kind: "HEALTHCHECK", Form: jailfile.CommandExec,
			Args: []string{"check"}, Healthcheck: health}},
	}
	planned, err := PlanLayers(base, jailfile.ModeDocker, steps)
	if err != nil {
		t.Fatalf("PlanLayers error: %v", err)
	}
	if planned[0].Skipped || planned[1].Skipped || planned[2].Skipped || planned[2].SkipPhase != "" ||
		!strings.Contains(planned[2].Summary, "HEALTHCHECK --interval=30s") {
		t.Fatalf("runtime planned layers = %+v", planned)
	}
	mutations := []struct {
		index int
		apply func(*jailfile.Instruction)
	}{
		{0, func(i *jailfile.Instruction) { i.Args = []string{"/var", "/data"} }},
		{1, func(i *jailfile.Instruction) { i.Args = []string{"SIGQUIT"} }},
		{2, func(i *jailfile.Instruction) {
			copied := *i.Healthcheck
			copied.Interval = "31s"
			i.Healthcheck = &copied
		}},
		{2, func(i *jailfile.Instruction) {
			i.Healthcheck = nil
			i.HealthcheckCleared = true
			i.Form, i.Args, i.Command = "", nil, ""
		}},
	}
	for caseIndex, mutation := range mutations {
		changedSteps := []StepInput{steps[0], steps[1], steps[2]}
		if mutation.index == 2 {
			changedSteps[2].Instruction.Healthcheck = &jail.Healthcheck{
				Form: health.Form, Args: append([]string(nil), health.Args...), Command: health.Command,
				Interval: health.Interval, Timeout: health.Timeout, StartPeriod: health.StartPeriod, Retries: health.Retries,
			}
		}
		mutation.apply(&changedSteps[mutation.index].Instruction)
		changed, err := PlanLayers(base, jailfile.ModeDocker, changedSteps)
		if err != nil {
			t.Fatalf("changed PlanLayers error: %v", err)
		}
		if changed[mutation.index].Identity == planned[mutation.index].Identity ||
			(mutation.index > 0 && changed[mutation.index-1].Identity != planned[mutation.index-1].Identity) {
			t.Errorf("mutation %d identity invalidation = %+v, planned = %+v", caseIndex, changed, planned)
		}
	}
	legacyID, err := LayerIdentity(LayerInput{Parent: base, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}, Skipped: true, SkipPhase: 3}})
	if err != nil || legacyID == planned[0].Identity {
		t.Fatalf("legacy skipped identity = %q, %v; supported = %q", legacyID, err, planned[0].Identity)
	}
	dataset, err := LayerDataset("zroot/azkaban", legacyID)
	if err != nil {
		t.Fatal(err)
	}
	store := &cacheStore{images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion, Layers: []jail.Layer{{
		Identity: legacyID, Parent: base, Mode: "docker", Dataset: dataset, Snapshot: "layer",
	}}}}
	datasets := &cacheZFS{exists: true, properties: map[string]string{
		"harry-potter:layer": legacyID, "harry-potter:parent": base, "harry-potter:mode": "docker",
	}}
	decision, err := NewCache(store, datasets, "zroot/azkaban").Decide(context.Background(),
		PlannedLayer{Identity: planned[0].Identity}, false)
	if err != nil || decision.Action != CacheExecute || decision.Existing != nil {
		t.Errorf("legacy skipped layer decision = %+v, %v", decision, err)
	}
}
