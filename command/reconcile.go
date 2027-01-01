package command

import (
	"context"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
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
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, err
	}
	return newHelperReconciler(cfg, clients, state.New(cfg.DataDir)), nil
}
