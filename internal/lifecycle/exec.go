package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// Error classes reported by the exec service.
var (
	// ErrJailNotFound reports a reference that matches no recorded jail.
	ErrJailNotFound = errors.New("jail not found")
	// ErrJailAmbiguous reports a reference that matches more than one record.
	ErrJailAmbiguous = errors.New("jail reference is ambiguous")
	// ErrJailNotRunning reports a jail that exists but is not running.
	ErrJailNotRunning = errors.New("jail is not running")
)

// ExecService runs a command inside a running jail.
type ExecService struct {
	reconciler ReconcileService
	jails      jail.Manager
}

// NewExec returns an exec service over a reconciler and jail adapter.
func NewExec(reconciler ReconcileService, jails jail.Manager) *ExecService {
	return &ExecService{reconciler: reconciler, jails: jails}
}

// Exec resolves ref from reconciled state, runs command through jexec and
// writes its captured stdout and stderr. With attached, jexec inherits the
// host's standard streams instead. The returned code is the command's exit
// status.
func (e *ExecService) Exec(ctx context.Context, ref string, command []string, attached bool, stdout, stderr io.Writer) (int, error) {
	if strings.TrimSpace(ref) == "" || len(command) == 0 {
		return 0, fmt.Errorf("%w: exec needs a jail and a command", jail.ErrInvalidParams)
	}

	records, err := e.reconciler.Reconcile(ctx)
	if err != nil {
		return 0, err
	}
	target, err := resolveExecTarget(records, ref)
	if err != nil {
		return 0, err
	}

	stop := func() {}
	if attached {
		stop = holdInterrupts()
	}
	defer stop()
	result, err := e.jails.Exec(ctx, target.Name, command, attached)
	if err != nil {
		return 0, err
	}
	if attached {
		return result.ExitCode, nil
	}
	if len(result.Stdout) > 0 {
		if _, err := stdout.Write(result.Stdout); err != nil {
			return 0, fmt.Errorf("writing exec stdout: %w", err)
		}
	}
	if len(result.Stderr) > 0 {
		if _, err := stderr.Write(result.Stderr); err != nil {
			return 0, fmt.Errorf("writing exec stderr: %w", err)
		}
	}
	return result.ExitCode, nil
}

func resolveJail(records []jail.Jail, ref string) (jail.Jail, error) {
	matches := make([]jail.Jail, 0, 1)
	for _, record := range records {
		if record.ID == ref || record.Name == ref {
			matches = append(matches, record)
		}
	}
	switch len(matches) {
	case 0:
		return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, ref)
	case 1:
		return matches[0], nil
	default:
		return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailAmbiguous, ref)
	}
}

func resolveExecTarget(records []jail.Jail, ref string) (jail.Jail, error) {
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	if target.State != jail.StateRunning {
		return jail.Jail{}, fmt.Errorf("%w: %s is %s", ErrJailNotRunning, ref, target.State)
	}
	return target, nil
}
