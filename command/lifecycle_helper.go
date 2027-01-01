package command

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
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
	datasets zfs.Manager
	jails    *lifecycleHelperJail
	networks *helper.ClientNetwork
	mounts   *helper.ClientVolume
	limits   *helper.ClientLimits
}

// lifecycleVolumeDatasets keeps legacy volume datasets writable until the
// volume-command cutover gives the helper ownership of new volumes.
type lifecycleVolumeDatasets struct {
	*helper.ClientZFS
	legacy zfs.Manager
}

func (d *lifecycleVolumeDatasets) EnsureDataset(ctx context.Context, name string) (bool, error) {
	if strings.Contains(name, "/volumes/") {
		return d.legacy.EnsureDataset(ctx, name)
	}
	return d.ClientZFS.EnsureDataset(ctx, name)
}

func (d *lifecycleVolumeDatasets) SetProperty(ctx context.Context, dataset, key, value string) error {
	if strings.Contains(dataset, "/volumes/") {
		return d.legacy.SetProperty(ctx, dataset, key, value)
	}
	return d.ClientZFS.SetProperty(ctx, dataset, key, value)
}

type lifecycleHelperJail struct {
	*helper.ClientJail
	legacy jail.Manager
}

// OwnsJailConfig keeps the user-private record config alongside the
// helper-owned runtime config while the legacy loopback path is still active.
func (j *lifecycleHelperJail) OwnsJailConfig() bool { return false }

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
		datasets: &lifecycleVolumeDatasets{
			ClientZFS: datasets,
			legacy:    zfs.New(hostRunner),
		},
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
		WithMounts(&lifecycleFallbackMounts{
			helper: clients.mounts,
			legacy: volume.NewHostMounter(hostRunner),
		}).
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

type hostMountManager interface {
	Validate(ctx context.Context, mounts []jail.Mount) error
	MountAll(ctx context.Context, root string, mounts []jail.Mount) error
	UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error
}

// lifecycleFallbackMounts uses helper-owned mounts when available and keeps
// volumes created before the volume-command cutover mountable.
type lifecycleFallbackMounts struct {
	helper hostMountManager
	legacy hostMountManager
}

func (m *lifecycleFallbackMounts) Validate(ctx context.Context, mounts []jail.Mount) error {
	err := m.helper.Validate(ctx, mounts)
	if errors.Is(err, volume.ErrNotFound) {
		return m.legacy.Validate(ctx, mounts)
	}
	return err
}

func (m *lifecycleFallbackMounts) MountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	err := m.helper.MountAll(ctx, root, mounts)
	if errors.Is(err, volume.ErrNotFound) {
		return m.legacy.MountAll(ctx, root, mounts)
	}
	return err
}

func (m *lifecycleFallbackMounts) UnmountAll(ctx context.Context, root string, mounts []jail.Mount) error {
	err := m.helper.UnmountAll(ctx, root, mounts)
	if errors.Is(err, volume.ErrNotFound) {
		return m.legacy.UnmountAll(ctx, root, mounts)
	}
	return err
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
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	reconciler := newHelperReconciler(cfg, clients, store, hostRunner)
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
	reconciler := lifecycle.NewReconciler(
		clients.jails,
		clients.datasets,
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
	service := lifecycle.NewStop(reconciler, clients.jails, clients.datasets, store, release)
	return service, lifecycle.StopOptions{
		Timeout: time.Duration(cfg.Stop.TimeoutSeconds) * time.Second,
	}, nil
}
