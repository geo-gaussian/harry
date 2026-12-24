package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

// ErrExitCodeUnavailable reports a jail with no persisted exit status.
var ErrExitCodeUnavailable = errors.New("jail exit code is unavailable")

// Wait blocks until the jails finish and returns their exit codes in argument
// order. Already finished jails return their recorded code immediately.
func (s *LifecycleService) Wait(ctx context.Context, refs []string) ([]int, error) {
	if err := rejectRefs(refs, "wait"); err != nil {
		return nil, err
	}
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]jail.Jail, len(refs))
	codes := make([]int, len(refs))
	waiting := make([]bool, len(refs))
	remaining := 0
	for i, ref := range refs {
		target, err := resolveJail(records, ref)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
		targets[i] = target
		done, code, err := waitState(target)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
		if done {
			codes[i] = code
			continue
		}
		waiting[i] = true
		remaining++
	}

	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.sleep(s.pollInterval)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		records, err := s.reconciler.Reconcile(ctx)
		if err != nil {
			return nil, err
		}
		for i := range refs {
			if !waiting[i] {
				continue
			}
			target, err := resolveJail(records, refs[i])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", refs[i], err)
			}
			done, code, err := waitState(target)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", refs[i], err)
			}
			if done {
				codes[i] = code
				waiting[i] = false
				remaining--
			}
		}
	}

	for i, target := range targets {
		if err := s.recordEvent(ctx, state.Event{
			Action: "jail.wait", Subject: target.ID, Outcome: state.OutcomeSuccess,
			Detail: state.SafeDetail(map[string]any{"exit_code": codes[i]}),
		}); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

func waitState(target jail.Jail) (done bool, code int, err error) {
	switch target.State {
	case jail.StateExited, jail.StateStopped:
		if target.ExitCode == nil {
			if target.StartedAt == nil {
				return false, 0, fmt.Errorf("%w: %s has never run", ErrExitCodeUnavailable, target.Name)
			}
			return false, 0, fmt.Errorf("%w: %s is %s", ErrExitCodeUnavailable, target.Name, target.State)
		}
		return true, *target.ExitCode, nil
	case jail.StateRunning:
		return false, 0, nil
	default:
		return false, 0, fmt.Errorf("%w: %s is %s", ErrJailNotRunning, target.Name, target.State)
	}
}
