package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// removeService is the part of lifecycle.RemoveService the command needs.
type removeService interface {
	RemoveAllWithOptions(ctx context.Context, refs []string, options lifecycle.RemoveOptions) error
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
	volumes := volume.New(store, zfs.New(hostRunner), cfg.ZFS.Dataset)
	remove := lifecycle.NewRemove(
		reconciler,
		jail.New(hostRunner),
		zfs.New(hostRunner),
		store,
		release,
	)
	remove.WithLimits(limits.New(hostRunner))
	return remove.WithVolumeCleanup(volumes.CleanupJail), nil
}

func runRemove(invoked *cobra.Command, args []string) error {
	if err := rejectRemoveFlags(invoked); err != nil {
		return err
	}
	volumes, _ := invoked.Flags().GetBool("volumes")
	service, err := removeFactory()
	if err != nil {
		return err
	}
	return service.RemoveAllWithOptions(invoked.Context(), args, lifecycle.RemoveOptions{Volumes: volumes})
}

func rejectRemoveFlags(invoked *cobra.Command) error {
	if invoked.Flags().Changed("force") {
		return fmt.Errorf("%s: --force is not supported", invoked.Name())
	}
	return nil
}
