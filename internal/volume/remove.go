package volume

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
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
	if references := referencingJails(target.Name, jails.Jails); len(references) > 0 {
		return jail.Volume{}, fmt.Errorf("%w: %s is referenced by %s",
			ErrInUse, target.Name, strings.Join(references, ", "))
	}
	if target.Dataset != "" {
		if err := s.datasets.Destroy(ctx, target.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			return jail.Volume{}, fmt.Errorf("removing volume dataset %s: %w", target.Dataset, err)
		}
	}

	remaining := make([]jail.Volume, 0, len(volumes.Volumes)-1)
	for _, record := range volumes.Volumes {
		if record.ID != target.ID {
			remaining = append(remaining, record)
		}
	}
	volumes.Volumes = remaining
	if err := s.store.SaveVolumes(ctx, volumes); err != nil {
		return jail.Volume{}, fmt.Errorf("removing volume %s: %w", target.Name, err)
	}
	if err := s.store.AppendEvent(ctx, state.Event{
		Action:  "volume.rm",
		Subject: target.ID,
		Outcome: state.OutcomeSuccess,
		Detail:  state.SafeDetail(map[string]any{"name": target.Name}),
	}); err != nil {
		return jail.Volume{}, fmt.Errorf("recording removal of volume %s: %w", target.Name, err)
	}
	return target, nil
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

func referencingJails(name string, jails []jail.Jail) []string {
	references := make([]string, 0)
	for _, record := range jails {
		for _, mount := range record.Mounts {
			if mount.VolumeName == name {
				label := record.ID
				if record.Name != "" {
					label = record.Name + " (" + record.ID + ")"
				}
				references = append(references, label)
				break
			}
		}
	}
	sort.Strings(references)
	return references
}
