package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
)

// Top runs a validated process listing inside a running jail.
func (s *LifecycleService) Top(ctx context.Context, ref string, args []string, w io.Writer) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("%w: top needs a jail", ErrInvalidOptions)
	}
	validated, err := validateTopArgs(args)
	if err != nil {
		return err
	}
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
	if w == nil {
		w = io.Discard
	}
	command := append([]string{"/bin/ps"}, validated...)
	detail := map[string]any{"args": strings.Join(validated, " ")}
	var result runner.Result
	if top, ok := s.jails.(jail.TopManager); ok {
		result, err = top.Top(ctx, target.Name, validated, w)
	} else {
		result, err = s.jails.Exec(ctx, target.Name, command, false)
	}
	if err != nil {
		return errors.Join(err, s.recordEvent(ctx, state.Event{
			Action: "jail.top", Subject: target.ID, Outcome: state.OutcomeFailure, Detail: state.SafeDetail(detail),
		}))
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = fmt.Sprintf("exit status %d", result.ExitCode)
		}
		return errors.Join(
			fmt.Errorf("top: ps in %s failed: %s", target.Name, message),
			s.recordEvent(ctx, state.Event{
				Action: "jail.top", Subject: target.ID, Outcome: state.OutcomeFailure, Detail: state.SafeDetail(detail),
			}),
		)
	}
	if _, err := w.Write(result.Stdout); err != nil {
		return fmt.Errorf("top: writing output: %w", err)
	}
	return s.recordEvent(ctx, state.Event{
		Action: "jail.top", Subject: target.ID, Outcome: state.OutcomeSuccess, Detail: state.SafeDetail(detail),
	})
}

func validateTopArgs(args []string) ([]string, error) {
	validated, err := jail.ValidateTopArgs(args)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOptions, err)
	}
	return validated, nil
}
