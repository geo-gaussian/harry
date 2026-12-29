package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
)

// AttachOptions controls attaching local streams to a running jail.
type AttachOptions struct {
	DetachKeys string
	NoStdin    bool
	SigProxy   bool
}

// Attach connects the local standard streams to a running jail.
func (s *LifecycleService) Attach(ctx context.Context, ref string, options AttachOptions) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("%w: attach needs a jail", ErrInvalidOptions)
	}
	if err := validateDetachKeys(options.DetachKeys); err != nil {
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
	command := []string{"/bin/sh"}
	if options.NoStdin {
		command = []string{"/bin/sh", "-c", "exec /bin/sh </dev/null"}
	}
	if options.SigProxy {
		stop := holdInterrupts()
		defer stop()
	}
	detail := map[string]any{
		"detach_keys": options.DetachKeys != "", "no_stdin": options.NoStdin,
		"sig_proxy": options.SigProxy,
	}
	exitCode := 0
	var runErr error
	if attacher, ok := s.jails.(jail.Attacher); ok {
		exitCode, runErr = attacher.AttachShell(ctx, target.Name, options.NoStdin, nil, nil, nil)
	} else {
		var result runner.Result
		result, runErr = s.jails.Exec(ctx, target.Name, command, true)
		exitCode = result.ExitCode
	}
	if err := runErr; err != nil {
		return errors.Join(err, s.recordEvent(ctx, state.Event{
			Action: "jail.attach", Subject: target.ID, Outcome: state.OutcomeFailure, Detail: state.SafeDetail(detail),
		}))
	}
	if exitCode != 0 {
		return errors.Join(
			fmt.Errorf("attach: jail %s shell exited with status %d", target.Name, exitCode),
			s.recordEvent(ctx, state.Event{
				Action: "jail.attach", Subject: target.ID, Outcome: state.OutcomeFailure, Detail: state.SafeDetail(detail),
			}),
		)
	}
	return s.recordEvent(ctx, state.Event{
		Action: "jail.attach", Subject: target.ID, Outcome: state.OutcomeSuccess, Detail: state.SafeDetail(detail),
	})
}

func validateDetachKeys(keys string) error {
	if keys == "" {
		return nil
	}
	for _, part := range strings.Split(keys, ",") {
		if part == "" || strings.TrimSpace(part) != part || len(part) > 32 || copyHasControl(part) {
			return fmt.Errorf("%w: invalid detach keys %q", ErrInvalidOptions, keys)
		}
	}
	return nil
}
