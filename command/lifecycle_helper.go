package command

import (
	"context"
	"time"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/viper"
)

var (
	newLifecycleZFSClient     = helper.NewZFSClient
	newLifecycleJailClient    = helper.NewJailClient
	newLifecycleNetworkClient = helper.NewNetworkClient
	newLifecycleVolumeClient  = helper.NewVolumeClient
	newLifecycleLimitsClient  = helper.NewLimitsClient
)

type lifecycleHelperClients struct {
	client   *helper.Client
	datasets *helper.ClientZFS
	jails    *lifecycleHelperJail
	networks *helper.ClientNetwork
	mounts   *helper.ClientVolume
	limits   *helper.ClientLimits
}

type lifecycleHelperJail struct {
	*helper.ClientJail
	legacy jail.Manager
}

// OwnsJailConfig keeps the user-private record config alongside the
// helper-owned runtime config while the legacy loopback path is still active.
func (j *lifecycleHelperJail) OwnsJailConfig() bool { return false }

// OwnsJailStartScript reports that the helper writes VNET start scripts.
func (j *lifecycleHelperJail) OwnsJailStartScript(mode jail.NetworkMode) bool {
	return mode == jail.NetworkModeVNET
}

func (j *lifecycleHelperJail) Start(ctx context.Context, params jail.Params) (int, error) {
	if params.NetworkMode == jail.NetworkLoopbackAlias {
		return j.legacy.Start(ctx, params)
	}
	return j.ClientJail.Start(ctx, params)
}

func (j *lifecycleHelperJail) Unmount(ctx context.Context, path string) error {
	return j.legacy.Unmount(ctx, path)
}

func newLifecycleClients(cfg *config.Config) (*lifecycleHelperClients, error) {
	client, err := newHelperClient()
	if err != nil {
		return nil, err
	}
	datasets, err := newLifecycleZFSClient(client)
	if err != nil {
		return nil, err
	}
	jailClient, err := newLifecycleJailClient(client)
	if err != nil {
		return nil, err
	}
	networks, err := newLifecycleNetworkClient(client)
	if err != nil {
		return nil, err
	}
	mounts, err := newLifecycleVolumeClient(client, cfg.ZFS.Dataset)
	if err != nil {
		return nil, err
	}
	limits, err := newLifecycleLimitsClient(client)
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	return &lifecycleHelperClients{
		client:   client,
		datasets: datasets,
		jails: &lifecycleHelperJail{
			ClientJail: jailClient,
			legacy:     jail.New(hostRunner),
		},
		networks: networks,
		mounts:   mounts,
		limits:   limits,
	}, nil
}

func helperLifecycleRunner(withReconciler bool) (*lifecycle.Runner, lifecycle.RunOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	ruleset, err := devfsRulesetFactory()
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	service := lifecycle.New(
		clients.datasets,
		clients.jails,
		network.NewLoopback(hostRunner),
		store,
	).WithRedirects(network.NewPF(hostRunner).WithExternalInterface(cfg.Network.ExternalInterface)).
		WithNetworks(clients.networks).
		WithMounts(clients.mounts).
		WithVolumes(clients.mounts).
		WithLimits(clients.limits).
		WithNetworkRelease(lifecycle.NewNetworkRelease(
			network.NewLoopback(hostRunner),
			network.NewPF(hostRunner),
			store,
			cfg.Network.LoopbackInterface,
			cfg.Network.LoopbackSubnet,
		))
	if withReconciler {
		reconciler, err := reconcileFactory()
		if err != nil {
			return nil, lifecycle.RunOptions{}, err
		}
		service.WithReconciler(reconciler)
	}
	options := lifecycle.RunOptions{
		DatasetRoot:       cfg.ZFS.Dataset,
		DataDir:           cfg.DataDir,
		LogDir:            cfg.LogDir,
		Subnet:            cfg.Network.LoopbackSubnet,
		Interface:         cfg.Network.LoopbackInterface,
		ExternalInterface: cfg.Network.ExternalInterface,
		DevfsRuleset:      ruleset,
	}
	service.WithDefaults(options)
	return service, options, nil
}

// createFactory is a seam so command tests never touch the host.
var createFactory = func() (createService, lifecycle.RunOptions, error) {
	service, options, err := helperLifecycleRunner(false)
	if err != nil {
		return nil, lifecycle.RunOptions{}, err
	}
	return service, options, nil
}

// startFactory is a seam so command tests never touch the host.
var startFactory = func() (startService, lifecycle.StartOptions, error) {
	service, _, err := helperLifecycleRunner(true)
	if err != nil {
		return nil, lifecycle.StartOptions{}, err
	}
	return service, lifecycle.StartOptions{}, nil
}

// restartFactory is a seam so command tests never touch the host.
var restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.RestartOptions{}, err
	}
	service, _, err := helperLifecycleRunner(true)
	if err != nil {
		return nil, lifecycle.RestartOptions{}, err
	}
	return service, lifecycle.RestartOptions{
		Timeout: time.Duration(cfg.Stop.TimeoutSeconds) * time.Second,
	}, nil
}

func newHelperLifecycleService() (*lifecycle.LifecycleService, error) {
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
	return lifecycle.NewLifecycle(reconciler, clients.jails, store).
		WithLimits(clients.limits), nil
}

func newHelperStopService() (stopService, lifecycle.StopOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, lifecycle.StopOptions{}, err
	}
	clients, err := newLifecycleClients(cfg)
	if err != nil {
		return nil, lifecycle.StopOptions{}, err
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
	service := lifecycle.NewStop(reconciler, clients.jails, clients.datasets, store, release)
	return service, lifecycle.StopOptions{
		Timeout: time.Duration(cfg.Stop.TimeoutSeconds) * time.Second,
	}, nil
}
