package volume

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var ErrPruneConfirmationRequired = errors.New("volume prune requires confirmation")

type PruneOptions struct {
	All, Force, Interactive bool
	Filter                  string
	Confirm                 func(context.Context, []jail.Volume) (bool, error)
}

type PruneReport struct {
	Removed []jail.Volume
	Failed  []string
}

// PlanPrune returns volumes selected by the filter without mutating state.
func (s *Service) PlanPrune(ctx context.Context, options PruneOptions) ([]jail.Volume, error) {
	filter, err := parsePruneFilterAt(options.Filter, s.now())
	if err != nil {
		return nil, err
	}
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return nil, fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	volumes, jails, err := s.loadPruneState(ctx)
	if err != nil {
		return nil, err
	}
	return selectPruneVolumes(volumes.Volumes, jails, options.All, filter), nil
}

// Prune removes unused volumes selected by the filter, protecting referenced volumes.
func (s *Service) Prune(ctx context.Context, options PruneOptions) (PruneReport, error) {
	filter, err := parsePruneFilterAt(options.Filter, s.now())
	if err != nil {
		return PruneReport{}, err
	}
	if !options.Force && (!options.Interactive || options.Confirm == nil) {
		return PruneReport{}, fmt.Errorf("%w: pass --force to prune non-interactively", ErrPruneConfirmationRequired)
	}
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return PruneReport{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	volumes, jails, err := s.loadPruneState(ctx)
	if err != nil {
		return PruneReport{}, err
	}
	candidates := selectPruneVolumes(volumes.Volumes, jails, options.All, filter)
	if len(candidates) == 0 {
		return PruneReport{}, nil
	}
	if !options.Force {
		confirmed, err := options.Confirm(ctx, candidates)
		if err != nil || !confirmed {
			return PruneReport{}, err
		}
	}
	return s.removeVolumesLocked(ctx, &volumes, jails, candidates, "volume.prune")
}

func (s *Service) CleanupMounts(ctx context.Context, mounts []jail.Mount) (PruneReport, error) {
	names := make(map[string]bool, len(mounts))
	for _, mount := range mounts {
		if mount.VolumeName != "" {
			names[mount.VolumeName] = true
		}
	}
	if len(names) == 0 {
		return PruneReport{}, nil
	}
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return PruneReport{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	volumes, jails, err := s.loadPruneState(ctx)
	if err != nil {
		return PruneReport{}, err
	}
	candidates := make([]jail.Volume, 0, len(names))
	for _, record := range volumes.Volumes {
		if names[record.Name] && record.Anonymous && !volumeIsReferenced(record.Name, jails) {
			candidates = append(candidates, record)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Name < candidates[j].Name })
	if len(candidates) == 0 {
		return PruneReport{}, nil
	}
	return s.removeVolumesLocked(ctx, &volumes, jails, candidates, "volume.rm")
}

func (s *Service) CleanupJail(ctx context.Context, target jail.Jail) error {
	_, err := s.CleanupMounts(ctx, target.Mounts)
	return err
}

func (s *Service) loadPruneState(ctx context.Context) (state.VolumesFile, []jail.Jail, error) {
	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return state.VolumesFile{}, nil, fmt.Errorf("loading volumes: %w", err)
	}
	jails, err := s.store.LoadJails(ctx)
	if err != nil {
		return state.VolumesFile{}, nil, fmt.Errorf("loading jails: %w", err)
	}
	return volumes, jails.Jails, nil
}

func (s *Service) removeVolumesLocked(ctx context.Context, volumes *state.VolumesFile,
	jails []jail.Jail, candidates []jail.Volume, action string) (PruneReport, error) {
	report := PruneReport{}
	failures := make([]error, 0)
	for _, target := range candidates {
		if err := s.removeLocked(ctx, volumes, jails, target, action); err != nil {
			report.Failed = append(report.Failed, target.Name)
			failures = append(failures, fmt.Errorf("%s: %w", target.Name, err))
			continue
		}
		report.Removed = append(report.Removed, target)
	}
	return report, errors.Join(failures...)
}

type pruneFilter struct {
	hasUntil                bool
	until                   time.Time
	dangling, name, driver  string
	labelKey, labelValue    string
	hasLabel, hasLabelValue bool
}

func parsePruneFilter(value string) (pruneFilter, error) {
	return parsePruneFilterAt(value, time.Now())
}

func parsePruneFilterAt(value string, now time.Time) (pruneFilter, error) {
	if value == "" {
		return pruneFilter{}, nil
	}
	if hasControl(value) || strings.TrimSpace(value) != value {
		return pruneFilter{}, fmt.Errorf("%w: invalid filter %q", ErrInvalidOptions, value)
	}
	key, raw, ok := strings.Cut(value, "=")
	if !ok || key == "" || raw == "" {
		return pruneFilter{}, fmt.Errorf("%w: filter %q must be key=value", ErrInvalidOptions, value)
	}
	filter := pruneFilter{}
	switch key {
	case "until":
		cutoff, err := parseVolumePruneUntil(raw, now)
		if err != nil {
			return pruneFilter{}, err
		}
		filter.hasUntil, filter.until = true, cutoff
	case "dangling":
		if raw != "true" && raw != "false" {
			return pruneFilter{}, fmt.Errorf("%w: invalid dangling filter %q", ErrInvalidOptions, raw)
		}
		filter.dangling = raw
	case "name":
		if !jail.ValidName(raw) {
			return pruneFilter{}, fmt.Errorf("%w: invalid name filter %q", ErrInvalidOptions, raw)
		}
		filter.name = raw
	case "driver":
		filter.driver = raw
	case "label":
		labelKey, labelValue, hasValue := strings.Cut(raw, "=")
		if labelKey == "" {
			return pruneFilter{}, fmt.Errorf("%w: label filter needs a key", ErrInvalidOptions)
		}
		filter.hasLabel, filter.labelKey = true, labelKey
		filter.labelValue, filter.hasLabelValue = labelValue, hasValue
	default:
		return pruneFilter{}, fmt.Errorf("%w: unsupported filter %q", ErrInvalidOptions, key)
	}
	return filter, nil
}

func parseVolumePruneUntil(value string, now time.Time) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return time.Time{}, fmt.Errorf("%w: invalid until filter %q", ErrInvalidOptions, value)
	}
	return now.Add(-duration), nil
}

func (f pruneFilter) matches(record jail.Volume, inUse bool) bool {
	if f.hasUntil && record.CreatedAt.After(f.until) {
		return false
	}
	if f.dangling == "true" && inUse || f.dangling == "false" && !inUse {
		return false
	}
	if f.name != "" && record.Name != f.name || f.driver != "" && record.Driver != f.driver {
		return false
	}
	if !f.hasLabel {
		return true
	}
	value, ok := record.Labels[f.labelKey]
	return ok && (!f.hasLabelValue || value == f.labelValue)
}

func selectPruneVolumes(records []jail.Volume, jails []jail.Jail, all bool, filter pruneFilter) []jail.Volume {
	selected := make([]jail.Volume, 0)
	for _, record := range records {
		if volumeIsReferenced(record.Name, jails) || (!all && !record.Anonymous) ||
			!filter.matches(record, false) {
			continue
		}
		selected = append(selected, record)
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].Name < selected[j].Name })
	return selected
}

func destroyVolumeDataset(ctx context.Context, datasets zfs.Manager, dataset string) error {
	if err := datasets.Destroy(ctx, dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
		return fmt.Errorf("removing volume dataset %s: %w", dataset, err)
	}
	return nil
}
