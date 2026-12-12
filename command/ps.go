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

	service, err := listFactory()
	if err != nil {
		return err
	}
	records, err := service.List(invoked.Context(), all)
	if err != nil {
		return err
	}
	return lifecycle.Render(invoked.OutOrStdout(), records)
}

func rejectListFlags(invoked *cobra.Command) error {
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && flag.Name != "all" && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("%s: --%s is not supported in Phase 1", invoked.Name(), unsupported)
	}
	return nil
}
