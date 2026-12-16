package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

type buildAddressRemover interface {
	RemoveAddress(ctx context.Context, ifName, cidr string) error
}

// BuildReconcileOptions configures cleanup of stale builds and orphan build
// resources during reconciliation.
type BuildReconcileOptions struct {
	DatasetRoot string
	DataDir     string
	Interface   string
	Subnet      string
	Addresses   buildAddressRemover
}

// WithBuildCleanup returns the reconciler configured to clean stale build
// transactions, their ephemeral resources and orphan build working artefacts.
func (r *Reconciler) WithBuildCleanup(options BuildReconcileOptions) *Reconciler {
	r.buildDatasetRoot = strings.TrimRight(options.DatasetRoot, "/")
	r.buildDataDir = options.DataDir
	r.buildInterface = options.Interface
	r.buildSubnet = options.Subnet
	if options.Addresses != nil {
		r.buildAddresses = options.Addresses
	}
	return r
}

func (r *Reconciler) reconcileBuilds(ctx context.Context, runtimes []jail.Runtime, datasets []string) ([]state.Event, error) {
	builds, err := r.store.LoadBuilds(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading builds: %w", err)
	}
	present := make(map[string]bool, len(datasets))
	for _, dataset := range datasets {
		present[dataset] = true
	}
	images, err := r.store.LoadImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading images: %w", err)
	}
	events := make([]state.Event, 0)
	cleanedDatasets := make(map[string]bool, len(builds.Builds))
	keptConfigs := make(map[string]bool)
	for _, record := range builds.Builds {
		if err := r.cleanupBuild(ctx, record, runtimes, present); err != nil {
			if record.JailConfigPath != "" {
				keptConfigs[record.JailConfigPath] = true
			}
			return nil, fmt.Errorf("%w: cleaning build %s: %w", state.ErrBuildCleanup, record.ID, err)
		}
		cleanedDatasets[record.WorkingDataset] = true
		events = append(events, state.Event{
			Action:  state.ActionBuildReconcile,
			Subject: record.ID,
			Outcome: state.OutcomeWarning,
			Detail: state.SafeDetail(map[string]any{
				"working_dataset": record.WorkingDataset,
				"jail":            record.JailName,
				"address":         record.Address,
			}),
		})
	}
	if len(builds.Builds) > 0 {
		builds.Builds = nil
		if err := r.store.SaveBuilds(ctx, builds); err != nil {
			return nil, fmt.Errorf("saving reconciled builds: %w", err)
		}
	}
	configEvents, err := r.cleanOrphanBuildConfigs(ctx, keptConfigs)
	if err != nil {
		return nil, err
	}
	events = append(events, configEvents...)
	datasetEvents, err := r.reconcileBuildDatasets(ctx, images, datasets, cleanedDatasets)
	if err != nil {
		return nil, err
	}
	events = append(events, datasetEvents...)
	return events, nil
}

func (r *Reconciler) cleanupBuild(ctx context.Context, record jail.BuildRecord, runtimes []jail.Runtime, present map[string]bool) error {
	var failures []error
	name := record.JailName
	if name == "" {
		name = "hp-build-" + record.ID
	}
	if hasRuntimeName(runtimes, name) {
		if err := r.jails.Remove(ctx, name); err != nil && !errors.Is(err, jail.ErrNotFound) {
			failures = append(failures, fmt.Errorf("removing build jail %s: %w", name, err))
		}
	}
	if record.JailConfigPath != "" {
		if err := r.removeFile(record.JailConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("removing build config %s: %w", record.JailConfigPath, err))
		}
	}
	if record.WorkingDataset != "" && present[record.WorkingDataset] {
		if err := r.unmountAndDestroyBuildDataset(ctx, record.WorkingDataset); err != nil {
			failures = append(failures, err)
		}
	}
	if record.Address != "" {
		if err := r.releaseBuildAddress(ctx, record.Address); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func hasRuntimeName(runtimes []jail.Runtime, name string) bool {
	for _, runtime := range runtimes {
		if runtime.Name == name {
			return true
		}
	}
	return false
}

func (r *Reconciler) unmountAndDestroyBuildDataset(ctx context.Context, dataset string) error {
	mountpoint, err := r.datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil && !errors.Is(err, zfs.ErrNotFound) {
		return fmt.Errorf("reading the mountpoint of %s: %w", dataset, err)
	}
	if err == nil && usableMountpoint(mountpoint) {
		_ = r.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
	}
	if err := r.destroyBuildDataset(ctx, dataset); err != nil {
		return fmt.Errorf("destroying build dataset %s: %w", dataset, err)
	}
	return nil
}

func (r *Reconciler) destroyBuildDataset(ctx context.Context, dataset string) error {
	delay := r.delay
	for attempt := 1; attempt <= r.attempts; attempt++ {
		err := r.datasets.Destroy(ctx, dataset, true)
		if err == nil || errors.Is(err, zfs.ErrNotFound) {
			return nil
		}
		if !errors.Is(err, zfs.ErrBusy) || attempt == r.attempts {
			return err
		}
		r.sleep(delay)
		if delay < r.maxDelay {
			if delay > r.maxDelay/2 {
				delay = r.maxDelay
			} else {
				delay *= 2
			}
		}
	}
	return nil
}

func (r *Reconciler) releaseBuildAddress(ctx context.Context, address string) error {
	if r.buildAddresses == nil {
		return fmt.Errorf("releasing build address %s: no loopback adapter configured", address)
	}
	if r.buildInterface == "" {
		return fmt.Errorf("releasing build address %s: no loopback interface configured", address)
	}
	prefix, err := netip.ParsePrefix(r.buildSubnet)
	if err != nil {
		return fmt.Errorf("releasing build address %s: %w", address, err)
	}
	cidr := address + "/" + strconv.Itoa(prefix.Bits())
	if err := r.buildAddresses.RemoveAddress(ctx, r.buildInterface, cidr); err != nil {
		return fmt.Errorf("releasing build address %s: %w", cidr, err)
	}
	return nil
}

func (r *Reconciler) cleanOrphanBuildConfigs(ctx context.Context, kept map[string]bool) ([]state.Event, error) {
	if r.buildDataDir == "" {
		return nil, nil
	}
	dir := filepath.Join(r.buildDataDir, "build")
	entries, err := r.readDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading build config directory %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".conf") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	events := make([]state.Event, 0, len(names))
	for _, name := range names {
		configPath := filepath.Join(dir, name)
		if kept[configPath] {
			continue
		}
		if err := r.removeFile(configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("removing orphan build config %s: %w", configPath, err)
		}
		events = append(events, state.Event{
			Action:  state.ActionBuildReconcile,
			Subject: name,
			Outcome: state.OutcomeWarning,
			Detail:  state.SafeDetail(map[string]any{"orphan_config": configPath}),
		})
	}
	return events, nil
}

func (r *Reconciler) reconcileBuildDatasets(ctx context.Context, images state.ImagesFile, datasets []string, cleaned map[string]bool) ([]state.Event, error) {
	layerDatasets := make(map[string]bool, len(images.Layers))
	for _, layer := range images.Layers {
		layerDatasets[layer.Dataset] = true
		if !containsDataset(datasets, layer.Dataset) {
			return nil, fmt.Errorf("%w: layer %s dataset %s is missing", state.ErrStateCorrupt, layer.Identity, layer.Dataset)
		}
		exists, err := r.datasets.SnapshotExists(ctx, layer.Dataset, "layer")
		if err != nil {
			return nil, fmt.Errorf("checking snapshot for layer %s: %w", layer.Identity, err)
		}
		if !exists {
			return nil, fmt.Errorf("%w: layer %s snapshot %s@layer is missing", state.ErrStateCorrupt, layer.Identity, layer.Dataset)
		}
	}
	for _, record := range images.Images {
		if record.Kind != jail.ImageBuilt {
			continue
		}
		if !containsDataset(datasets, record.Dataset) {
			return nil, fmt.Errorf("%w: built image %s dataset %s is missing", state.ErrStateCorrupt, record.Identity, record.Dataset)
		}
		exists, err := r.datasets.SnapshotExists(ctx, record.Dataset, record.Snapshot)
		if err != nil {
			return nil, fmt.Errorf("checking snapshot for built image %s: %w", record.Identity, err)
		}
		if !exists {
			return nil, fmt.Errorf("%w: built image %s snapshot %s@%s is missing",
				state.ErrStateCorrupt, record.Identity, record.Dataset, record.Snapshot)
		}
	}
	events := make([]state.Event, 0)
	ordered := append([]string(nil), datasets...)
	sort.Strings(ordered)
	buildPrefix := ""
	layerPrefix := ""
	if r.buildDatasetRoot != "" {
		buildPrefix = r.buildDatasetRoot + "/build/"
		layerPrefix = r.buildDatasetRoot + "/layers/"
	}
	for _, dataset := range ordered {
		if buildPrefix != "" && strings.HasPrefix(dataset, buildPrefix) {
			name := strings.TrimPrefix(dataset, buildPrefix)
			if strings.Contains(name, "/") || cleaned[dataset] {
				continue
			}
			if err := r.unmountAndDestroyBuildDataset(ctx, dataset); err != nil {
				return nil, err
			}
			events = append(events, state.Event{
				Action:  state.ActionBuildReconcile,
				Subject: name,
				Outcome: state.OutcomeWarning,
				Detail:  state.SafeDetail(map[string]any{"orphan_dataset": dataset}),
			})
			continue
		}
		if layerPrefix != "" && strings.HasPrefix(dataset, layerPrefix) && !layerDatasets[dataset] {
			name := strings.TrimPrefix(dataset, layerPrefix)
			events = append(events, state.Event{
				Action:  state.ActionBuildReconcile,
				Subject: name,
				Outcome: state.OutcomeWarning,
				Detail:  state.SafeDetail(map[string]any{"orphan_layer_dataset": dataset}),
			})
		}
	}
	return events, nil
}

func containsDataset(datasets []string, target string) bool {
	for _, dataset := range datasets {
		if dataset == target {
			return true
		}
	}
	return false
}
