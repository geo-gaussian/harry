package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// ErrJailNotPaused reports an unpause target that is not paused.
var ErrJailNotPaused = errors.New("jail is not paused")

func rejectRefs(refs []string, action string) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: %s needs a jail", ErrInvalidOptions, action)
	}
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			return fmt.Errorf("%w: %s needs a non-empty jail reference", ErrInvalidOptions, action)
		}
		if seen[ref] {
			return fmt.Errorf("%w: duplicate jail %q", ErrInvalidOptions, ref)
		}
		seen[ref] = true
	}
	return nil
}

func (s *LifecycleService) eachRef(ctx context.Context, refs []string, fn func(context.Context, string) error) error {
	failures := make([]error, 0)
	for _, ref := range refs {
		if err := fn(ctx, ref); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
		}
	}
	return errors.Join(failures...)
}

// Pause suspends every process of one or more running jails.
func (s *LifecycleService) Pause(ctx context.Context, refs []string) error {
	if err := rejectRefs(refs, "pause"); err != nil {
		return err
	}
	return s.eachRef(ctx, refs, func(ctx context.Context, ref string) error {
		return s.setPaused(ctx, ref, true)
	})
}

// Unpause resumes every process of one or more paused jails.
func (s *LifecycleService) Unpause(ctx context.Context, refs []string) error {
	if err := rejectRefs(refs, "unpause"); err != nil {
		return err
	}
	return s.eachRef(ctx, refs, func(ctx context.Context, ref string) error {
		return s.setPaused(ctx, ref, false)
	})
}

func (s *LifecycleService) setPaused(ctx context.Context, ref string, pause bool) error {
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return err
	}
	action, verb, signal, rollbackSignal, nextState := "jail.pause", "pausing", "-STOP", "-CONT", jail.StatePaused
	wantState := jail.StateRunning
	if !pause {
		action, verb, signal, rollbackSignal, nextState = "jail.unpause", "unpausing", "-CONT", "-STOP", jail.StateRunning
		wantState = jail.StatePaused
	}
	if target.State != wantState {
		if pause {
			return fmt.Errorf("%w: %s is %s", ErrJailNotRunning, ref, target.State)
		}
		return fmt.Errorf("%w: %s is %s", ErrJailNotPaused, ref, target.State)
	}
	if err := s.signalPaused(ctx, target, pause, signal, verb); err != nil {
		return errors.Join(err, s.recordEvent(ctx, state.Event{
			Action: action, Subject: target.ID, Outcome: state.OutcomeFailure,
			Detail: state.SafeDetail(map[string]any{"state": string(target.State)}),
		}))
	}
	saved, err := s.savePausedState(ctx, target.ID, nextState, action)
	if err != nil {
		if !saved {
			if rollbackErr := s.signalPaused(ctx, target, !pause, rollbackSignal, "restoring "+verb); rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
		}
		return err
	}
	return nil
}

func (s *LifecycleService) signalPaused(
	ctx context.Context, target jail.Jail, pause bool, signal, verb string,
) error {
	if pauseManager, ok := s.jails.(jail.PauseManager); ok {
		var err error
		if pause {
			err = pauseManager.Pause(ctx, target.Name)
		} else {
			err = pauseManager.Unpause(ctx, target.Name)
		}
		if err != nil {
			return fmt.Errorf("%s jail %s: %w", verb, target.Name, err)
		}
		return nil
	}
	return s.signalJail(ctx, target, signal, verb)
}

func (s *LifecycleService) signalJail(ctx context.Context, target jail.Jail, signal, verb string) error {
	result, err := s.jails.Exec(ctx, target.Name, []string{"/bin/kill", signal, "-1"}, false)
	if err != nil {
		return fmt.Errorf("%s jail %s: %w", verb, target.Name, err)
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = fmt.Sprintf("exit status %d", result.ExitCode)
		}
		return fmt.Errorf("%s jail %s: %s", verb, target.Name, message)
	}
	return nil
}

func (s *LifecycleService) savePausedState(
	ctx context.Context,
	id string,
	next jail.State,
	action string,
) (bool, error) {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return false, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := s.store.LoadJails(ctx)
	if err != nil {
		return false, fmt.Errorf("loading jails: %w", err)
	}
	for i := range records.Jails {
		record := &records.Jails[i]
		if record.ID != id {
			continue
		}
		record.State = next
		if err := s.store.SaveJails(ctx, records); err != nil {
			return false, fmt.Errorf("saving %s jail %s: %w", next, id, err)
		}
		if err := s.store.AppendEvent(ctx, state.Event{
			Action: action, Subject: id, Outcome: state.OutcomeSuccess,
		}); err != nil {
			return true, fmt.Errorf("recording %s for %s: %w", action, id, err)
		}
		return true, nil
	}
	return false, fmt.Errorf("%w: %s", ErrJailNotFound, id)
}
