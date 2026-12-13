package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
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
	store        state.Store
	release      NetworkReleaser
	now          func() time.Time
	sleep        func(time.Duration)
	pollInterval time.Duration
}

// NewStop returns a stop service.
func NewStop(reconciler ReconcileService, jails jail.Manager, store state.Store, release NetworkReleaser) *StopService {
	return &StopService{
		reconciler:   reconciler,
		jails:        jails,
		store:        store,
		release:      release,
		now:          time.Now,
		sleep:        time.Sleep,
		pollInterval: 100 * time.Millisecond,
	}
}

// Stop stops one jail. A stopped or exited record is a successful no-op.
func (s *StopService) Stop(ctx context.Context, ref string, options StopOptions) (jail.Jail, error) {
	signal := options.Signal
	if signal == "" {
		signal = "SIGTERM"
	}
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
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
		_, _ = s.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-" + signalName(signal), "-1"}, false)
	}
	gone, err := s.waitGone(ctx, target.Name, remaining)
	if err != nil {
		return jail.Jail{}, err
	}
	forced := false
	if !gone {
		forced = true
		_, _ = s.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-KILL", "-1"}, false)
		forceErr := s.jails.Stop(ctx, target.Name, "SIGKILL", timeout)
		gone, err = s.waitGone(ctx, target.Name, timeout)
		if err != nil {
			return jail.Jail{}, err
		}
		if !gone {
			return jail.Jail{}, errors.Join(stopErr, forceErr,
				fmt.Errorf("%w: %s", ErrStopTimeout, ref))
		}
	}

	if s.release != nil {
		if err := s.release.Release(ctx, target); err != nil {
			return jail.Jail{}, err
		}
	}
	return s.markStopped(ctx, target, forced)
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

func (s *StopService) markStopped(ctx context.Context, target jail.Jail, forced bool) (jail.Jail, error) {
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
			Detail:  map[string]any{"forced": forced},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording stop for %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}
