package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// listService is the part of lifecycle.PS the command needs.
type listService interface {
	List(ctx context.Context, all bool) ([]jail.Jail, error)
}

// listFactory is a seam so command tests never touch the host.
var listFactory = func() (listService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}

	hostRunner := runner.New()
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		state.New(cfg.DataDir),
	)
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
		if flag.Changed && flag.Name != "all" && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("%s: --%s is not supported in Phase 1", invoked.Name(), unsupported)
	}
	return nil
}
