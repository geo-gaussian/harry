package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// ErrStopTimeout reports a jail that did not disappear before the timeout.
var ErrStopTimeout = errors.New("jail did not stop before the timeout")

// StopOptions controls one stop operation.
type StopOptions struct {
	Signal  string
	Timeout time.Duration
}

// StopService stops running jails and records the corrected state.
type StopService struct {
	reconciler   ReconcileService
	jails        jail.Manager
	datasets     zfs.Manager
	store        state.Store
	release      NetworkReleaser
	now          func() time.Time
	sleep        func(time.Duration)
	pollInterval time.Duration
}

// NewStop returns a stop service.
func NewStop(
	reconciler ReconcileService,
	jails jail.Manager,
	datasets zfs.Manager,
	store state.Store,
	release NetworkReleaser,
) *StopService {
	return &StopService{
		reconciler:   reconciler,
		jails:        jails,
		datasets:     datasets,
		store:        store,
		release:      release,
		now:          time.Now,
		sleep:        time.Sleep,
		pollInterval: 100 * time.Millisecond,
	}
}

// Stop stops one jail. A stopped or exited record is a successful no-op.
func (s *StopService) Stop(ctx context.Context, ref string, options StopOptions) (jail.Jail, error) {
	explicit := ""
	if options.Signal != "" {
		normalized, err := jail.NormalizeSignal(options.Signal)
		if err != nil {
			return jail.Jail{}, fmt.Errorf("%w: invalid stop signal %q: %v", ErrInvalidOptions, options.Signal, err)
		}
		explicit = normalized
	}
	if options.Timeout < 0 {
		return jail.Jail{}, fmt.Errorf("%w: stop timeout cannot be negative", ErrInvalidOptions)
	}

	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	switch target.State {
	case jail.StateStopped, jail.StateExited:
		return target, nil
	case jail.StateRunning:
	default:
		return jail.Jail{}, fmt.Errorf("%w: %s is %s", ErrJailNotRunning, ref, target.State)
	}
	signal, err := s.effectiveSignal(ctx, target, explicit)
	if err != nil {
		return jail.Jail{}, err
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultStopTimeout
		if target.StopTimeout > 0 {
			timeout = time.Duration(target.StopTimeout) * time.Second
		}
	}

	var stopErr error
	remaining := timeout
	if target.RuntimeMode == jail.RuntimeRunControl {
		started := s.now()
		stopErr = s.jails.Stop(ctx, target.Name, signal, timeout)
		remaining = timeout - s.now().Sub(started)
		if remaining < 0 {
			remaining = 0
		}
	} else {
		result, execErr := s.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-" + signalName(signal), "-1"}, false)
		if execErr != nil {
			stopErr = fmt.Errorf("signalling jail %s: %w", target.Name, execErr)
		} else if result.ExitCode != 0 {
			message := strings.TrimSpace(string(result.Stderr))
			if message == "" {
				message = fmt.Sprintf("exit status %d", result.ExitCode)
			}
			stopErr = fmt.Errorf("signalling jail %s: %s", target.Name, message)
		}
	}
	gone, err := s.waitGone(ctx, target.Name, remaining)
	if err != nil {
		return jail.Jail{}, err
	}
	forced := false
	if !gone {
		forced = true
		_, forceExecErr := s.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-KILL", "-1"}, false)
		forceErr := s.jails.Stop(ctx, target.Name, "SIGKILL", timeout)
		gone, err = s.waitGone(ctx, target.Name, timeout)
		if err != nil {
			return jail.Jail{}, err
		}
		if !gone {
			return jail.Jail{}, errors.Join(stopErr, forceExecErr, forceErr,
				fmt.Errorf("%w: %s", ErrStopTimeout, ref))
		}
	}

	if target.NetworkMode == jail.NetworkModeVNET && target.RuntimeMode != jail.RuntimeRunControl {
		if err := s.jails.Stop(ctx, target.Name, signal, 0); err != nil && !errors.Is(err, jail.ErrNotFound) {
			return jail.Jail{}, fmt.Errorf("detaching networks for %s: %w", target.Name, err)
		}
	}
	unmountDatasetDevfs(ctx, s.jails, s.datasets, target.Dataset)
	if s.release != nil {
		if err := s.release.Release(ctx, target); err != nil {
			return jail.Jail{}, err
		}
	}
	return s.markStopped(ctx, target, forced, signal)
}

const defaultStopTimeout = 10 * time.Second

func (s *StopService) effectiveSignal(ctx context.Context, target jail.Jail, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	signal := target.StopSignal
	if signal == "" {
		if ref, ok := stopImageRef(target.Image); ok {
			images, err := s.store.LoadImages(ctx)
			if err != nil {
				return "", fmt.Errorf("loading images: %w", err)
			}
			recordImage, err := image.Lookup(images.Images, ref)
			switch {
			case err == nil:
				signal = recordImage.Config.StopSignal
			case errors.Is(err, image.ErrImageNotFound):
			default:
				return "", fmt.Errorf("resolving image stop signal: %w", err)
			}
		}
	}
	if signal == "" {
		signal = "SIGTERM"
	}
	normalized, err := jail.NormalizeSignal(signal)
	if err != nil {
		return "", fmt.Errorf("%w: invalid stop signal %q: %v", ErrInvalidOptions, signal, err)
	}
	return normalized, nil
}

func stopImageRef(ref jail.ImageRef) (string, bool) {
	if ref.Identity != "" {
		return ref.Identity, true
	}
	if ref.Repository == "" || ref.Tag == "" {
		return "", false
	}
	value := ref.Repository + ":" + ref.Tag
	if ref.Digest != "" {
		value += "@" + ref.Digest
	}
	return value, true
}

// StopAll attempts every reference and joins the failures.
func (s *StopService) StopAll(ctx context.Context, refs []string, options StopOptions) error {
	failures := make([]error, 0)
	for _, ref := range refs {
		if _, err := s.Stop(ctx, ref, options); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
		}
	}
	return errors.Join(failures...)
}

func (s *StopService) waitGone(ctx context.Context, name string, timeout time.Duration) (bool, error) {
	deadline := s.now().Add(timeout)
	for {
		runtimes, err := s.jails.List(ctx)
		if err != nil {
			return false, err
		}
		if !hasRuntime(runtimes, name) {
			return true, nil
		}
		if !s.now().Before(deadline) {
			return false, nil
		}
		s.sleep(s.pollInterval)
	}
}

func hasRuntime(runtimes []jail.Runtime, name string) bool {
	for _, runtime := range runtimes {
		if runtime.Name == name {
			return true
		}
	}
	return false
}

func signalName(signal string) string {
	name := strings.ToUpper(strings.TrimSpace(signal))
	name = strings.TrimPrefix(name, "SIG")
	if name == "" {
		return "TERM"
	}
	return name
}

func (s *StopService) markStopped(
	ctx context.Context,
	target jail.Jail,
	forced bool,
	signal string,
) (jail.Jail, error) {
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
		record := &records.Jails[i]
		if record.ID != target.ID {
			continue
		}
		record.State = jail.StateStopped
		record.JID = 0
		record.AppliedResources = jail.ResourceConfig{}
		finished := s.now().UTC()
		record.FinishedAt = &finished
		if err := s.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("saving stopped jail: %w", err)
		}
		outcome := state.OutcomeSuccess
		if forced {
			outcome = state.OutcomeWarning
		}
		if err := s.store.AppendEvent(ctx, state.Event{
			Action:  "jail.stop",
			Subject: record.ID,
			Outcome: outcome,
			Detail:  map[string]any{"forced": forced, "signal": signal},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording stop for %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}
