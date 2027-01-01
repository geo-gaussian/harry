package command

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/spf13/viper"
)

type volumeHelper interface {
	Create(ctx context.Context, options volume.CreateOptions) (jail.Volume, error)
	Remove(ctx context.Context, ref string) (jail.Volume, error)
	Prune(ctx context.Context, refs []string) (volume.PruneReport, error)
}

type helperVolumeAdmin struct {
	client      volumeHelper
	store       state.Store
	datasetRoot string
}

// volumeAdminFactory is a seam so command tests never touch host storage.
var volumeAdminFactory = func() (volumeAdminService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	client, err := newHelperClient()
	if err != nil {
		return nil, err
	}
	volumes, err := newLifecycleVolumeClient(client, cfg.ZFS.Dataset)
	if err != nil {
		return nil, err
	}
	return &helperVolumeAdmin{
		client: volumes, store: state.New(cfg.DataDir), datasetRoot: cfg.ZFS.Dataset,
	}, nil
}

func (s *helperVolumeAdmin) Create(
	ctx context.Context, options volume.CreateOptions,
) (jail.Volume, error) {
	record, err := s.client.Create(ctx, options)
	if err != nil {
		return jail.Volume{}, err
	}
	if err := s.recordCreate(ctx, record); err != nil {
		_, removeErr := s.client.Remove(context.WithoutCancel(ctx), record.ID)
		return jail.Volume{}, errors.Join(err, removeErr)
	}
	return record, nil
}

func (s *helperVolumeAdmin) recordCreate(ctx context.Context, record jail.Volume) error {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return fmt.Errorf("loading volumes: %w", err)
	}
	for _, existing := range volumes.Volumes {
		if existing.ID == record.ID {
			return fmt.Errorf("%w: id %s", volume.ErrAlreadyExists, record.ID)
		}
		if existing.Name == record.Name {
			return fmt.Errorf("%w: %s", volume.ErrAlreadyExists, record.Name)
		}
	}
	original := append([]jail.Volume(nil), volumes.Volumes...)
	volumes.Volumes = append(volumes.Volumes, record)
	if err := s.store.SaveVolumes(ctx, volumes); err != nil {
		return fmt.Errorf("saving volume %s: %w", record.Name, err)
	}
	if err := s.store.AppendEvent(ctx, state.Event{
		Action: "volume.create", Subject: record.ID, Outcome: state.OutcomeSuccess,
		Detail: state.SafeDetail(map[string]any{"name": record.Name, "driver": record.Driver}),
	}); err != nil {
		restore := state.VolumesFile{SchemaVersion: volumes.SchemaVersion, Volumes: original}
		return errors.Join(
			fmt.Errorf("recording volume %s: %w", record.Name, err),
			s.store.SaveVolumes(context.WithoutCancel(ctx), restore),
		)
	}
	return nil
}

func (s *helperVolumeAdmin) RemoveAll(ctx context.Context, refs []string) ([]jail.Volume, error) {
	removed := make([]jail.Volume, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := s.removeOne(ctx, ref, "volume.rm")
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		removed = append(removed, record)
	}
	return removed, errors.Join(failures...)
}

func (s *helperVolumeAdmin) removeOne(
	ctx context.Context, ref, action string,
) (jail.Volume, error) {
	target, err := s.resolveUnreferenced(ctx, ref)
	if err != nil {
		return jail.Volume{}, err
	}
	if _, err := s.client.Remove(ctx, target.ID); err != nil {
		return jail.Volume{}, err
	}
	if err := s.recordRemoval(ctx, []jail.Volume{target}, action); err != nil {
		return jail.Volume{}, err
	}
	return target, nil
}

func (s *helperVolumeAdmin) resolveUnreferenced(ctx context.Context, ref string) (jail.Volume, error) {
	volumes, jails, err := s.load(ctx)
	if err != nil {
		return jail.Volume{}, err
	}
	target, err := resolveLocalVolume(volumes, ref)
	if err != nil {
		return jail.Volume{}, err
	}
	if references := referencingJails(target.Name, jails); len(references) > 0 {
		return jail.Volume{}, fmt.Errorf("%w: %s is referenced by %s",
			volume.ErrInUse, target.Name, strings.Join(references, ", "))
	}
	return target, nil
}

func (s *helperVolumeAdmin) PlanPrune(
	ctx context.Context, options volume.PruneOptions,
) ([]jail.Volume, error) {
	return volume.New(s.store, nil, s.datasetRoot).PlanPrune(ctx, options)
}

func (s *helperVolumeAdmin) Prune(
	ctx context.Context, options volume.PruneOptions,
) (volume.PruneReport, error) {
	if !options.Force && (!options.Interactive || options.Confirm == nil) {
		return volume.PruneReport{}, fmt.Errorf(
			"%w: pass --force to prune non-interactively", volume.ErrPruneConfirmationRequired)
	}
	planner := volume.New(s.store, nil, s.datasetRoot)
	candidates, err := planner.PlanPrune(ctx, options)
	if err != nil {
		return volume.PruneReport{}, err
	}
	if len(candidates) == 0 {
		return volume.PruneReport{}, nil
	}
	if !options.Force {
		confirmed, err := options.Confirm(ctx, candidates)
		if err != nil || !confirmed {
			return volume.PruneReport{}, err
		}
	}
	return s.pruneCandidates(ctx, candidates, "volume.prune")
}

func (s *helperVolumeAdmin) pruneCandidates(
	ctx context.Context, candidates []jail.Volume, action string,
) (volume.PruneReport, error) {
	refs := make([]string, len(candidates))
	byID := make(map[string]jail.Volume, len(candidates))
	for index, candidate := range candidates {
		refs[index] = candidate.ID
		byID[candidate.ID] = candidate
	}
	clientReport, clientErr := s.client.Prune(ctx, refs)
	report := volume.PruneReport{}
	removed := make([]jail.Volume, 0, len(clientReport.Removed))
	for _, record := range clientReport.Removed {
		local, ok := byID[record.ID]
		if !ok {
			local = record
		}
		report.Removed = append(report.Removed, local)
		removed = append(removed, local)
	}
	for _, failed := range clientReport.Failed {
		name := failed
		if local, ok := byID[failed]; ok {
			name = local.Name
		}
		report.Failed = append(report.Failed, name)
	}
	if err := s.recordRemoval(ctx, removed, action); err != nil {
		return report, errors.Join(clientErr, err)
	}
	return report, clientErr
}

// CleanupJail removes unreferenced anonymous volumes mounted by a removed jail.
func (s *helperVolumeAdmin) CleanupJail(ctx context.Context, target jail.Jail) error {
	names := make(map[string]bool, len(target.Mounts))
	for _, mount := range target.Mounts {
		if mount.VolumeName != "" {
			names[mount.VolumeName] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	volumes, jails, err := s.load(ctx)
	if err != nil {
		return err
	}
	candidates := make([]jail.Volume, 0, len(names))
	for _, record := range volumes {
		if !names[record.Name] || !record.Anonymous || len(referencingJails(record.Name, jails)) > 0 {
			continue
		}
		candidates = append(candidates, record)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Name < candidates[j].Name })
	if len(candidates) == 0 {
		return nil
	}
	_, err = s.pruneCandidates(ctx, candidates, "volume.rm")
	return err
}

func (s *helperVolumeAdmin) load(
	ctx context.Context,
) ([]jail.Volume, []jail.Jail, error) {
	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("loading volumes: %w", err)
	}
	jails, err := s.store.LoadJails(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("loading jails: %w", err)
	}
	return append([]jail.Volume(nil), volumes.Volumes...),
		append([]jail.Jail(nil), jails.Jails...), nil
}

func (s *helperVolumeAdmin) recordRemoval(
	ctx context.Context, removed []jail.Volume, action string,
) error {
	if len(removed) == 0 {
		return nil
	}
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return fmt.Errorf("loading volumes: %w", err)
	}
	remove := make(map[string]bool, len(removed))
	for _, record := range removed {
		remove[record.ID] = true
	}
	kept := make([]jail.Volume, 0, len(volumes.Volumes))
	for _, record := range volumes.Volumes {
		if !remove[record.ID] {
			kept = append(kept, record)
		}
	}
	volumes.Volumes = kept
	if err := s.store.SaveVolumes(ctx, volumes); err != nil {
		return fmt.Errorf("removing volume state: %w", err)
	}
	failures := make([]error, 0)
	for _, record := range removed {
		if err := s.store.AppendEvent(ctx, state.Event{
			Action: action, Subject: record.ID, Outcome: state.OutcomeSuccess,
			Detail: state.SafeDetail(map[string]any{"name": record.Name}),
		}); err != nil {
			failures = append(failures, fmt.Errorf("recording removal of volume %s: %w", record.Name, err))
		}
	}
	return errors.Join(failures...)
}

func resolveLocalVolume(records []jail.Volume, ref string) (jail.Volume, error) {
	matches := make([]jail.Volume, 0, 1)
	for _, record := range records {
		if record.Name == ref || record.ID == ref {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return jail.Volume{}, fmt.Errorf("%w: %s", volume.ErrNotFound, ref)
	case 1:
		return matches[0], nil
	default:
		return jail.Volume{}, fmt.Errorf("%w: %s", volume.ErrAmbiguous, ref)
	}
}

func referencingJails(name string, jails []jail.Jail) []string {
	references := make([]string, 0)
	for _, record := range jails {
		for _, mount := range record.Mounts {
			if mount.VolumeName == name {
				references = append(references, record.ID)
				break
			}
		}
	}
	sort.Strings(references)
	return references
}
