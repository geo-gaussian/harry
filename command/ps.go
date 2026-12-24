package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// listService is the part of lifecycle.PS the command needs.
type listService interface {
	List(ctx context.Context, all bool) ([]jail.Jail, error)
}

// listFactory is a seam so command tests never touch the host.
var listFactory = func() (listService, error) {
	reconciler, err := reconcileFactory()
	if err != nil {
		return nil, err
	}
	return lifecycle.NewPS(reconciler), nil
}

func runList(invoked *cobra.Command, _ []string) error {
	if err := rejectListFlags(invoked); err != nil {
		return err
	}
	all, _ := invoked.Flags().GetBool("all")
	quiet, _ := invoked.Flags().GetBool("quiet")
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}

	service, err := listFactory()
	if err != nil {
		return err
	}
	records, err := service.List(invoked.Context(), all)
	if err != nil {
		return err
	}
	outputs := jailOutputs(records)
	if quiet {
		ids := make([]idOutput, 0, len(outputs))
		values := make([]string, 0, len(outputs))
		for _, output := range outputs {
			ids = append(ids, idOutput{ID: output.ID})
			values = append(values, output.ID)
		}
		return renderQuiet(invoked.OutOrStdout(), invoked.Name(), formatValue, values, idColumns(), ids)
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, jailListColumns(), outputs)
}

func rejectListFlags(invoked *cobra.Command) error {
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		allowed := flag.Name == "all" || flag.Name == "format" || flag.Name == "quiet" || globalFlag(flag.Name)
		if flag.Changed && !allowed && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("%s: --%s is not supported", invoked.Name(), unsupported)
	}
	return nil
}
