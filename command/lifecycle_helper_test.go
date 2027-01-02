package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/spf13/viper"
)

type fakeLegacyJail struct {
	startParams jail.Params
	startCalls  int
	unmountPath string
}

func (f *fakeLegacyJail) Start(_ context.Context, params jail.Params) (int, error) {
	f.startCalls++
	f.startParams = params
	return 7, nil
}

func (*fakeLegacyJail) List(context.Context) ([]jail.Runtime, error) { return nil, nil }
func (*fakeLegacyJail) Exec(context.Context, string, []string, bool) (runner.Result, error) {
	return runner.Result{}, nil
}
func (*fakeLegacyJail) Stop(context.Context, string, string, time.Duration) error {
	return nil
}
func (*fakeLegacyJail) Remove(context.Context, string) error { return nil }

func (f *fakeLegacyJail) Unmount(_ context.Context, path string) error {
	f.unmountPath = path
	return nil
}

func resetLifecycleHelperSeams(t *testing.T) {
	t.Helper()
	oldClient := newHelperClient
	oldZFS, oldJail := newLifecycleZFSClient, newLifecycleJailClient
	oldNetwork, oldVolume, oldLimits := newLifecycleNetworkClient, newLifecycleVolumeClient, newLifecycleLimitsClient
	oldWorkspace, oldBuildJail := newBuildWorkspaceClient, newBuildJailClient
	t.Cleanup(func() {
		newHelperClient = oldClient
		newLifecycleZFSClient, newLifecycleJailClient = oldZFS, oldJail
		newLifecycleNetworkClient, newLifecycleVolumeClient = oldNetwork, oldVolume
		newLifecycleLimitsClient = oldLimits
		newBuildWorkspaceClient, newBuildJailClient = oldWorkspace, oldBuildJail
	})
}

func TestLifecycleHelperJailRoutingAndConfigOwnership(t *testing.T) {
	legacy := &fakeLegacyJail{}
	wrapped := &lifecycleHelperJail{ClientJail: &helper.ClientJail{}, legacy: legacy}
	if wrapped.OwnsJailConfig() {
		t.Fatal("helper-backed lifecycle jail must keep local record config")
	}
	if !wrapped.OwnsJailStartScript(jail.NetworkModeVNET) ||
		wrapped.OwnsJailStartScript(jail.NetworkLoopbackAlias) {
		t.Fatal("helper start-script ownership must be VNET-scoped")
	}
	if _, err := wrapped.Start(context.Background(), jail.Params{
		NetworkMode: jail.NetworkLoopbackAlias, Name: "legacy",
	}); err != nil || legacy.startCalls != 1 || legacy.startParams.Name != "legacy" {
		t.Fatalf("legacy start = %v calls=%d params=%+v", err, legacy.startCalls, legacy.startParams)
	}
	if _, err := wrapped.Start(context.Background(), jail.Params{Name: "vnet"}); err == nil {
		t.Fatal("helper start accepted a missing helper client")
	}
	if err := wrapped.Unmount(context.Background(), "/jail/dev"); err != nil ||
		legacy.unmountPath != "/jail/dev" {
		t.Fatalf("unmount = %v path=%q", err, legacy.unmountPath)
	}
}

func TestNewLifecycleClientsErrorPaths(t *testing.T) {
	resetLifecycleHelperSeams(t)
	cfg := config.Default()
	boom := errors.New("boom")

	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }

	newLifecycleZFSClient = func(*helper.Client) (*helper.ClientZFS, error) { return nil, boom }
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("zfs client error = %v", err)
	}
	newLifecycleZFSClient = helper.NewZFSClient

	newLifecycleJailClient = func(*helper.Client) (*helper.ClientJail, error) { return nil, boom }
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("jail client error = %v", err)
	}
	newLifecycleJailClient = helper.NewJailClient

	newLifecycleNetworkClient = func(*helper.Client) (*helper.ClientNetwork, error) { return nil, boom }
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("network client error = %v", err)
	}
	newLifecycleNetworkClient = helper.NewNetworkClient

	newLifecycleVolumeClient = func(*helper.Client, string) (*helper.ClientVolume, error) {
		return nil, boom
	}
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("volume client error = %v", err)
	}
	newLifecycleVolumeClient = helper.NewVolumeClient

	newLifecycleLimitsClient = func(*helper.Client) (*helper.ClientLimits, error) { return nil, boom }
	if _, err := newLifecycleClients(cfg); !errors.Is(err, boom) {
		t.Fatalf("limits client error = %v", err)
	}
	newLifecycleLimitsClient = helper.NewLimitsClient

	clients, err := newLifecycleClients(cfg)
	if err != nil || clients.datasets == nil || clients.jails == nil || clients.networks == nil ||
		clients.mounts == nil || clients.limits == nil {
		t.Fatalf("clients = %+v err=%v", clients, err)
	}
}

func TestLifecycleHelperFactoryErrorPaths(t *testing.T) {
	resetLifecycleHelperSeams(t)
	oldDevfs, oldReconcile := devfsRulesetFactory, reconcileFactory
	t.Cleanup(func() {
		devfsRulesetFactory, reconcileFactory = oldDevfs, oldReconcile
		viper.Reset()
	})
	viper.Reset()
	devfsRulesetFactory = func() (string, error) { return "10", nil }
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }

	viper.Set("zfs.enabled", "invalid")
	if _, _, err := createFactory(); err == nil {
		t.Fatal("createFactory accepted invalid configuration")
	}
	if _, err := renameFactory(); err == nil {
		t.Fatal("renameFactory accepted invalid configuration")
	}
	viper.Reset()

	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, _, err := createFactory(); !errors.Is(err, boom) {
		t.Fatalf("createFactory helper error = %v", err)
	}
	if _, err := renameFactory(); !errors.Is(err, boom) {
		t.Fatalf("renameFactory helper error = %v", err)
	}
	if _, _, err := stopFactory(); !errors.Is(err, boom) {
		t.Fatalf("stopFactory helper error = %v", err)
	}
	if _, _, err := buildFactory(newBuildFlagCommand(), buildRequest{}); !errors.Is(err, boom) {
		t.Fatalf("buildFactory helper error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
}

func TestLifecycleOpsHelperFactoryErrors(t *testing.T) {
	resetLifecycleHelperSeams(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "invalid")
	if _, err := waitFactory(); err == nil {
		t.Fatal("waitFactory accepted invalid configuration")
	}
	viper.Reset()
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := removeFactory(); !errors.Is(err, boom) {
		t.Fatalf("removeFactory helper error = %v", err)
	}
	if _, err := pruneFactory(); !errors.Is(err, boom) {
		t.Fatalf("pruneFactory helper error = %v", err)
	}
	if _, err := execFactory(); !errors.Is(err, boom) {
		t.Fatalf("execFactory helper error = %v", err)
	}
	if _, err := copyFactory(); !errors.Is(err, boom) {
		t.Fatalf("copyFactory helper error = %v", err)
	}
	if _, err := attachFactory(); !errors.Is(err, boom) {
		t.Fatalf("attachFactory helper error = %v", err)
	}
	if _, err := topFactory(); !errors.Is(err, boom) {
		t.Fatalf("topFactory helper error = %v", err)
	}
}

func TestHelperBuildEngineErrorPaths(t *testing.T) {
	resetLifecycleHelperSeams(t)
	cfg := config.Default()
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := newHelperBuildEngine(cfg); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newLifecycleZFSClient = func(*helper.Client) (*helper.ClientZFS, error) { return nil, boom }
	if _, err := newHelperBuildEngine(cfg); !errors.Is(err, boom) {
		t.Fatalf("zfs client error = %v", err)
	}
	newLifecycleZFSClient = helper.NewZFSClient
	newBuildWorkspaceClient = func(*helper.Client) (*helper.ClientBuild, error) { return nil, boom }
	if _, err := newHelperBuildEngine(cfg); !errors.Is(err, boom) {
		t.Fatalf("workspace client error = %v", err)
	}
	newBuildWorkspaceClient = helper.NewBuildClient
	newBuildJailClient = func(*helper.Client) (*helper.ClientBuildJail, error) { return nil, boom }
	if _, err := newHelperBuildEngine(cfg); !errors.Is(err, boom) {
		t.Fatalf("build jail client error = %v", err)
	}
	newBuildJailClient = helper.NewBuildJailClient
	engine, err := newHelperBuildEngine(cfg)
	if err != nil || engine == nil {
		t.Fatalf("newHelperBuildEngine = %v, %v", engine, err)
	}
}
