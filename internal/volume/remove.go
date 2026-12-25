package volume

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// Remove deletes one unreferenced volume and its managed dataset.
func (s *Service) Remove(ctx context.Context, ref string) (jail.Volume, error) {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	volumes, err := s.store.LoadVolumes(ctx)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("loading volumes: %w", err)
	}
	jails, err := s.store.LoadJails(ctx)
	if err != nil {
		return jail.Volume{}, fmt.Errorf("loading jails: %w", err)
	}
	target, err := resolveVolume(volumes.Volumes, ref)
	if err != nil {
		return jail.Volume{}, err
	}
	if err := s.removeLocked(ctx, &volumes, jails.Jails, target, "volume.rm"); err != nil {
		return jail.Volume{}, err
	}
	return target, nil
}

func (s *Service) removeLocked(ctx context.Context, volumes *state.VolumesFile,
	jails []jail.Jail, target jail.Volume, action string) error {
	if references := referencingJails(target.Name, jails); len(references) > 0 {
		return fmt.Errorf("%w: %s is referenced by %s",
			ErrInUse, target.Name, strings.Join(references, ", "))
	}
	if target.Dataset != "" {
		if err := destroyVolumeDataset(ctx, s.datasets, target.Dataset); err != nil {
			return err
		}
	}

	remaining := make([]jail.Volume, 0, len(volumes.Volumes)-1)
	for _, record := range volumes.Volumes {
		if record.ID != target.ID {
			remaining = append(remaining, record)
		}
	}
	updated := *volumes
	updated.Volumes = remaining
	if err := s.store.SaveVolumes(ctx, updated); err != nil {
		return fmt.Errorf("removing volume %s: %w", target.Name, err)
	}
	volumes.Volumes = remaining
	if err := s.store.AppendEvent(ctx, state.Event{
		Action:  action,
		Subject: target.ID,
		Outcome: state.OutcomeSuccess,
		Detail:  state.SafeDetail(map[string]any{"name": target.Name}),
	}); err != nil {
		return fmt.Errorf("recording removal of volume %s: %w", target.Name, err)
	}
	return nil
}

// RemoveAll attempts every reference and joins the failures.
func (s *Service) RemoveAll(ctx context.Context, refs []string) ([]jail.Volume, error) {
	removed := make([]jail.Volume, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := s.Remove(ctx, ref)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		removed = append(removed, record)
	}
	return removed, errors.Join(failures...)
}

func resolveVolume(records []jail.Volume, ref string) (jail.Volume, error) {
	matches := make([]jail.Volume, 0, 1)
	for _, record := range records {
		if record.Name == ref || record.ID == ref {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return jail.Volume{}, fmt.Errorf("%w: %s", ErrNotFound, ref)
	case 1:
		return matches[0], nil
	default:
		return jail.Volume{}, fmt.Errorf("%w: %s", ErrAmbiguous, ref)
	}
}
