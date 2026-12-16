package command

import (
	"context"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/viper"
)

// reconcileService is the part of lifecycle.Reconciler the commands need.
type reconcileService interface {
	Reconcile(ctx context.Context) ([]jail.Jail, error)
}

// withBuildReconcile configures stale build cleanup for a reconciler.
func withBuildReconcile(reconciler *lifecycle.Reconciler, hostRunner runner.CommandRunner, cfg *config.Config) *lifecycle.Reconciler {
	return reconciler.WithBuildCleanup(lifecycle.BuildReconcileOptions{
		DatasetRoot: cfg.ZFS.Dataset,
		DataDir:     cfg.DataDir,
		Interface:   cfg.Network.LoopbackInterface,
		Subnet:      cfg.Network.LoopbackSubnet,
		Addresses:   network.NewLoopback(hostRunner),
	})
}

// reconcileFactory is a seam so command tests never touch the host.
var reconcileFactory = func() (reconcileService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}

	hostRunner := runner.New()
	reconciler := lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		state.New(cfg.DataDir),
	).WithRedirects(network.NewPF(hostRunner))
	return withBuildReconcile(reconciler, hostRunner, cfg), nil
}
