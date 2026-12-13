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

// reconcileFactory is a seam so command tests never touch the host.
var reconcileFactory = func() (reconcileService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}

	hostRunner := runner.New()
	return lifecycle.NewReconciler(
		jail.New(hostRunner),
		zfs.New(hostRunner),
		state.New(cfg.DataDir),
	).WithRedirects(network.NewPF(hostRunner)), nil
}
