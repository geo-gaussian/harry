package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// ErrJailRunning reports a running jail that must be stopped before removal.
var ErrJailRunning = errors.New("jail is running; stop it first")

type RemoveOptions struct{ Volumes bool }

// RemoveService removes a stopped, partial or failed jail and its dataset.
type RemoveService struct {
	reconciler ReconcileService
	jails      jail.Manager
	datasets   zfs.Manager
	store      state.Store
	release    NetworkReleaser
	limits     limits.Controller
	sleep      func(time.Duration)
	removeFile func(string) error
	attempts   int
	delay      time.Duration
	maxDelay   time.Duration

	cleanup func(context.Context, jail.Jail) error
}

// NewRemove returns a remove service.
func NewRemove(
	reconciler ReconcileService,
	jails jail.Manager,
	datasets zfs.Manager,
	store state.Store,
	release NetworkReleaser,
) *RemoveService {
	return &RemoveService{
		reconciler: reconciler,
		jails:      jails,
		datasets:   datasets,
		store:      store,
		release:    release,
		sleep:      time.Sleep,
		removeFile: os.Remove,
		attempts:   5,
		delay:      100 * time.Millisecond,
		maxDelay:   2 * time.Second,
	}
}

// WithVolumeCleanup configures optional anonymous-volume cleanup for rm -v.
func (s *RemoveService) WithVolumeCleanup(cleanup func(context.Context, jail.Jail) error) *RemoveService {
	s.cleanup = cleanup
	return s
}

// WithLimits configures the resource-limit controller cleared on removal.
func (s *RemoveService) WithLimits(controller limits.Controller) *RemoveService {
	s.limits = controller
	return s
}

// Remove removes one jail. A running jail is refused and names stop.
func (s *RemoveService) Remove(ctx context.Context, ref string) (jail.Jail, error) {
	return s.removeWithAction(ctx, ref, "jail.rm")
}

func (s *RemoveService) removeWithAction(ctx context.Context, ref, action string) (jail.Jail, error) {
	return s.removeWithOptions(ctx, ref, action, RemoveOptions{})
}

func (s *RemoveService) removeWithOptions(
	ctx context.Context,
	ref, action string,
	options RemoveOptions,
) (jail.Jail, error) {
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	if target.State == jail.StateRunning {
		return jail.Jail{}, fmt.Errorf("%w: %s; run harry stop %s first", ErrJailRunning, ref, ref)
	}

	if err := s.removeJail(ctx, target); err != nil {
		return jail.Jail{}, err
	}
	if err := s.removeDataset(ctx, target); err != nil {
		return jail.Jail{}, err
	}
	if target.ConfigPath != "" && !jail.OwnsConfig(s.jails) {
		if err := s.removeFile(target.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return jail.Jail{}, fmt.Errorf("removing %s: %w", target.ConfigPath, err)
		}
	}
	if target.LogPath != "" {
		if err := s.removeFile(target.LogPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return jail.Jail{}, fmt.Errorf("removing %s: %w", target.LogPath, err)
		}
	}
	if s.release != nil {
		if err := s.release.Release(ctx, target); err != nil {
			return jail.Jail{}, err
		}
	}
	if hasResourceLimits(overlayResources(target.Resources, target.AppliedResources)) {
		if s.limits == nil {
			return jail.Jail{}, fmt.Errorf("%w: resource limits controller is not configured", ErrInvalidOptions)
		}
		if err := s.limits.Clear(ctx, target); err != nil {
			return jail.Jail{}, fmt.Errorf("clearing resource limits for %s: %w", target.Name, err)
		}
	}
	removed, err := s.purge(ctx, target, action)
	if err != nil {
		return jail.Jail{}, err
	}
	if options.Volumes && s.cleanup != nil {
		if err := s.cleanup(ctx, removed); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// RemoveAll attempts every reference and joins the failures.
func (s *RemoveService) RemoveAll(ctx context.Context, refs []string) error {
	return s.RemoveAllWithOptions(ctx, refs, RemoveOptions{})
}

func (s *RemoveService) RemoveAllWithOptions(ctx context.Context, refs []string, options RemoveOptions) error {
	failures := make([]error, 0)
	for _, ref := range refs {
		if _, err := s.removeWithOptions(ctx, ref, "jail.rm", options); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
		}
	}
	return errors.Join(failures...)
}

func (s *RemoveService) removeJail(ctx context.Context, target jail.Jail) error {
	if jail.OwnsConfig(s.jails) {
		if err := s.jails.Remove(ctx, target.Name); err != nil && !errors.Is(err, jail.ErrNotFound) {
			return err
		}
		return nil
	}
	runtimes, err := s.jails.List(ctx)
	if err != nil {
		return err
	}
	if hasRuntime(runtimes, target.Name) {
		return s.jails.Remove(ctx, target.Name)
	}
	if err := s.jails.Remove(ctx, target.Name); err != nil && !errors.Is(err, jail.ErrNotFound) {
		return err
	}
	return nil
}

func (s *RemoveService) removeDataset(ctx context.Context, target jail.Jail) error {
	if target.Dataset == "" {
		return nil
	}
	mountpoint, err := s.datasets.GetProperty(ctx, target.Dataset, "mountpoint")
	if err != nil && !errors.Is(err, zfs.ErrNotFound) {
		return err
	}
	if err == nil && usableMountpoint(mountpoint) {
		unmountDevfs(ctx, s.jails, mountpoint)
		for _, mount := range target.Mounts {
			if mount.Destination != "" {
				_ = s.jails.Unmount(ctx, filepath.Join(mountpoint,
					strings.TrimPrefix(mount.Destination, "/")))
			}
		}
	}
	return s.destroy(ctx, target.Dataset)
}

func usableMountpoint(mountpoint string) bool {
	return mountpoint != "" && mountpoint != "none" && mountpoint != "legacy" &&
		filepath.IsAbs(mountpoint)
}

func (s *RemoveService) destroy(ctx context.Context, dataset string) error {
	delay := s.delay
	for attempt := 1; attempt <= s.attempts; attempt++ {
		_ = s.datasets.Unmount(ctx, dataset, false)
		err := s.datasets.Destroy(ctx, dataset, true)
		if err == nil || errors.Is(err, zfs.ErrNotFound) {
			return nil
		}
		if !errors.Is(err, zfs.ErrBusy) || attempt == s.attempts {
			return err
		}
		s.sleep(delay)
		if delay < s.maxDelay {
			if delay > s.maxDelay/2 {
				delay = s.maxDelay
			} else {
				delay *= 2
			}
		}
	}
	return nil
}

func (s *RemoveService) purge(ctx context.Context, target jail.Jail, action string) (jail.Jail, error) {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	records, err := s.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	for i := range records.Jails {
		record := records.Jails[i]
		if record.ID != target.ID {
			continue
		}
		records.Jails = append(records.Jails[:i], records.Jails[i+1:]...)
		if err := s.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("purging jail %s: %w", target.ID, err)
		}
		if err := s.store.AppendEvent(ctx, state.Event{
			Action:  action,
			Subject: target.ID,
			Outcome: state.OutcomeSuccess,
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording removal for %s: %w", target.ID, err)
		}
		return record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}
