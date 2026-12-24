package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

var topAllowedFlags = func() map[byte]bool {
	out := make(map[byte]bool)
	for _, token := range strings.Fields("a c d e f g G h H i j J l L m M n N o O p q r s S t T u U v w W x X z Z") {
		out[token[0]] = true
	}
	return out
}()

var topValueFlags = map[byte]bool{
	'g': true, 'G': true, 'j': true, 'J': true, 'L': true, 'M': true,
	'n': true, 'o': true, 'O': true, 'p': true, 't': true, 'T': true, 'U': true,
}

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
	result, err := s.jails.Exec(ctx, target.Name, command, false)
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
	if len(args) == 0 {
		return []string{"-ax"}, nil
	}
	out := make([]string, 0, len(args))
	needValue := false
	for _, arg := range args {
		if arg == "" || len(arg) > 64 || copyHasControl(arg) {
			return nil, fmt.Errorf("%w: invalid top ps argument %q", ErrInvalidOptions, arg)
		}
		if needValue {
			if !validTopValue(arg) {
				return nil, fmt.Errorf("%w: invalid ps option value %q", ErrInvalidOptions, arg)
			}
			out = append(out, arg)
			needValue = false
			continue
		}
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") || len(arg) == 1 {
			return nil, fmt.Errorf("%w: unsupported ps option %q", ErrInvalidOptions, arg)
		}
		chars := arg[1:]
		for index := 0; index < len(chars); index++ {
			flag := chars[index]
			if !topAllowedFlags[flag] {
				return nil, fmt.Errorf("%w: unsupported ps option %q", ErrInvalidOptions, arg)
			}
			if !topValueFlags[flag] {
				continue
			}
			if index == len(chars)-1 {
				needValue = true
				break
			}
			rest := chars[index+1:]
			if !validTopValue(rest) {
				return nil, fmt.Errorf("%w: invalid ps option value %q", ErrInvalidOptions, rest)
			}
			break
		}
		out = append(out, arg)
	}
	if needValue {
		return nil, fmt.Errorf("%w: ps option %q requires a value", ErrInvalidOptions, out[len(out)-1])
	}
	return out, nil
}

func validTopValue(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' || strings.ContainsRune("_.,=+:/%", char)) {
			return false
		}
	}
	return true
}
