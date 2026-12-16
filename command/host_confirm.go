package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

type setupConfirmer struct {
	in         io.Reader
	out        io.Writer
	isTerminal func() bool
	dryRun     bool
}

func newSetupConfirmer(cmd *cobra.Command, dryRun bool) *setupConfirmer {
	return &setupConfirmer{
		in:         cmd.InOrStdin(),
		out:        cmd.OutOrStdout(),
		isTerminal: stdinIsTerminal,
		dryRun:     dryRun,
	}
}

func (c *setupConfirmer) IsTerminal() bool {
	return c.isTerminal()
}

func (c *setupConfirmer) Confirm(ctx context.Context, checks, changes, warnings []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	renderSetupPlan(c.out, checks, changes, warnings, c.dryRun)
	fmt.Fprint(c.out, "Apply these changes? [y/N]: ")
	line, err := bufio.NewReader(c.in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("reading confirmation: %w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func renderSetupPlan(output io.Writer, checks, changes, warnings []string, dryRun bool) {
	for _, check := range checks {
		fmt.Fprintf(output, "check: %s\n", check)
	}
	for _, warning := range warnings {
		fmt.Fprintf(output, "warning: %s\n", warning)
	}
	for _, change := range changes {
		if dryRun {
			fmt.Fprintf(output, "would change: %s\n", change)
		} else {
			fmt.Fprintf(output, "change: %s\n", change)
		}
	}
}
