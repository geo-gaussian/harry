package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type pruneService interface {
	Prune(ctx context.Context, options lifecycle.PruneOptions) (lifecycle.PruneReport, error)
}

var pruneFactory = func() (pruneService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		store,
	).WithRedirects(network.NewPF(hostRunner))
	reconciler = withBuildReconcile(reconciler, hostRunner, cfg)
	release := lifecycle.NewNetworkRelease(
		network.NewLoopback(hostRunner),
		network.NewPF(hostRunner),
		store,
		cfg.Network.LoopbackInterface,
		cfg.Network.LoopbackSubnet,
	)
	remover := lifecycle.NewRemove(reconciler, jail.New(hostRunner), zfs.New(hostRunner), store, release).
		WithLimits(limits.New(hostRunner))
	return lifecycle.NewPrune(reconciler, remover), nil
}

func runJailPrune(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("prune: unexpected jail arguments")
	}
	force, _ := invoked.Flags().GetBool("force")
	filter, _ := invoked.Flags().GetString("filter")
	service, err := pruneFactory()
	if err != nil {
		return err
	}
	options := lifecycle.PruneOptions{
		Force: force, Filter: filter, Interactive: stdinIsTerminal(),
	}
	if !force && options.Interactive {
		options.Confirm = func(ctx context.Context, targets []jail.Jail) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			fmt.Fprintf(invoked.OutOrStdout(), "Remove %d stopped jail(s)? [y/N]: ", len(targets))
			line, err := bufio.NewReader(invoked.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return false, fmt.Errorf("reading confirmation: %w", err)
			}
			answer := strings.ToLower(strings.TrimSpace(line))
			return answer == "y" || answer == "yes", nil
		}
	}
	report, err := service.Prune(invoked.Context(), options)
	for _, record := range report.Removed {
		fmt.Fprintf(invoked.OutOrStdout(), "%s %s\n", record.ID, record.Name)
	}
	return err
}
