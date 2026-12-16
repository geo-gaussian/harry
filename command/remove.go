package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// removeService is the part of lifecycle.RemoveService the command needs.
type removeService interface {
	RemoveAll(ctx context.Context, refs []string) error
}

// removeFactory is a seam so command tests never touch the host.
var removeFactory = func() (removeService, error) {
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
	return lifecycle.NewRemove(
		reconciler,
		jail.New(hostRunner),
		zfs.New(hostRunner),
		store,
		release,
	), nil
}

func runRemove(invoked *cobra.Command, args []string) error {
	if err := rejectRemoveFlags(invoked); err != nil {
		return err
	}
	service, err := removeFactory()
	if err != nil {
		return err
	}
	return service.RemoveAll(invoked.Context(), args)
}

func rejectRemoveFlags(invoked *cobra.Command) error {
	for _, name := range []string{"force", "volumes"} {
		if invoked.Flags().Changed(name) {
			return fmt.Errorf("%s: --%s is not supported in Phase 1", invoked.Name(), name)
		}
	}
	return nil
}
