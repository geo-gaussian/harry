package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

// Kill sends a validated POSIX signal to one or more running jails.
func (s *LifecycleService) Kill(ctx context.Context, refs []string, signal string) error {
	if err := rejectRefs(refs, "kill"); err != nil {
		return err
	}
	if signal == "" {
		signal = "SIGKILL"
	}
	normalized, err := jail.NormalizeSignal(signal)
	if err != nil {
		return fmt.Errorf("%w: invalid kill signal %q: %v", ErrInvalidOptions, signal, err)
	}
	return s.eachRef(ctx, refs, func(ctx context.Context, ref string) error {
		return s.killOne(ctx, ref, normalized)
	})
}

func (s *LifecycleService) killOne(ctx context.Context, ref, signal string) error {
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return err
	}
	if target.State != jail.StateRunning {
		return fmt.Errorf("%w: %s is %s", ErrJailNotRunning, ref, target.State)
	}
	if err := s.signalJail(ctx, target, "-"+signalName(signal), "killing"); err != nil {
		return errors.Join(err, s.recordEvent(ctx, state.Event{
			Action: "jail.kill", Subject: target.ID, Outcome: state.OutcomeFailure,
			Detail: state.SafeDetail(map[string]any{"signal": signal}),
		}))
	}
	return s.recordEvent(ctx, state.Event{
		Action: "jail.kill", Subject: target.ID, Outcome: state.OutcomeSuccess,
		Detail: state.SafeDetail(map[string]any{"signal": signal}),
	})
}
