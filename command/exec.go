package command

import (
	"context"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// execService is the part of lifecycle.ExecService the command needs.
type execService interface {
	Exec(ctx context.Context, ref string, command []string, attached bool, stdout, stderr io.Writer) (int, error)
}

// execFactory is a seam so command tests never touch the host.
var execFactory = func() (execService, error) {
	reconciler, err := reconcileFactory()
	if err != nil {
		return nil, err
	}
	return lifecycle.NewExec(reconciler, jail.New(runner.New())), nil
}

func runExec(invoked *cobra.Command, args []string) error {
	if err := rejectExecFlags(invoked); err != nil {
		return err
	}
	interactive, _ := invoked.Flags().GetBool("interactive")
	tty, _ := invoked.Flags().GetBool("tty")
	if tty && !stdinIsTerminal() {
		return fmt.Errorf("exec: --tty requires a terminal")
	}

	service, err := execFactory()
	if err != nil {
		return err
	}
	code, err := service.Exec(
		invoked.Context(),
		args[0],
		args[1:],
		interactive || tty,
		invoked.OutOrStdout(),
		invoked.ErrOrStderr(),
	)
	if err != nil {
		return err
	}
	if code != 0 {
		return &exitStatusError{code: code}
	}
	return nil
}

func rejectExecFlags(invoked *cobra.Command) error {
	supported := map[string]bool{
		"interactive": true,
		"tty":         true,
	}
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("%s: --%s is not supported in Phase 1", invoked.Name(), unsupported)
	}
	return nil
}

// exitStatusError carries a command's exit status to Execute without printing
// an error message.
type exitStatusError struct {
	code int
}

func (e *exitStatusError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func (e *exitStatusError) ExitCode() int {
	return e.code
}
