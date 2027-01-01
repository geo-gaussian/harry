package command

import (
	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/viper"
)

func newHelperReconciler(
	cfg *config.Config,
	clients *lifecycleHelperClients,
	store state.Store,
) *lifecycle.Reconciler {
	return lifecycle.NewReconciler(clients.jails, clients.datasets, store).
		WithBuildCleanup(lifecycle.BuildReconcileOptions{
			DatasetRoot: cfg.ZFS.Dataset,
			DataDir:     cfg.DataDir,
			Interface:   cfg.Network.LoopbackInterface,
			Subnet:      cfg.Network.LoopbackSubnet,
			Addresses:   network.NewLoopback(runner.New()),
		})
}

func newHelperCopyService() (*lifecycle.CopyService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, err
	}
	store := state.New(cfg.DataDir)
	reconciler := newHelperReconciler(cfg, clients, store)
	return lifecycle.NewCopy(reconciler, clients.datasets, store).
		WithRemote(clients.jails), nil
}

func newHelperExecService() (*lifecycle.ExecService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, err
	}
	store := state.New(cfg.DataDir)
	reconciler := newHelperReconciler(cfg, clients, store)
	return lifecycle.NewExec(reconciler, clients.jails), nil
}

func newHelperRemoveService() (*lifecycle.RemoveService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := newHelperReconciler(cfg, clients, store)
	release := lifecycle.NewNetworkRelease(
		network.NewLoopback(hostRunner),
		network.NewPF(hostRunner),
		store,
		cfg.Network.LoopbackInterface,
		cfg.Network.LoopbackSubnet,
	)
	volumes := &helperVolumeAdmin{
		client: clients.mounts, store: store, datasetRoot: cfg.ZFS.Dataset,
	}
	remove := lifecycle.NewRemove(
		reconciler,
		clients.jails,
		clients.datasets,
		store,
		release,
	)
	remove.WithLimits(clients.limits)
	return remove.WithVolumeCleanup(volumes.CleanupJail), nil
}

func newHelperPruneService() (pruneService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := newHelperReconciler(cfg, clients, store)
	release := lifecycle.NewNetworkRelease(
		network.NewLoopback(hostRunner),
		network.NewPF(hostRunner),
		store,
		cfg.Network.LoopbackInterface,
		cfg.Network.LoopbackSubnet,
	)
	remover := lifecycle.NewRemove(
		reconciler,
		clients.jails,
		clients.datasets,
		store,
		release,
	).WithLimits(clients.limits)
	return lifecycle.NewPrune(reconciler, remover), nil
}
