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
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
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

type fakeMountManager struct {
	err      error
	calls    int
	lastRoot string
	lastList []jail.Mount
}

func (f *fakeMountManager) Validate(_ context.Context, mounts []jail.Mount) error {
	f.calls++
	f.lastList = append([]jail.Mount(nil), mounts...)
	return f.err
}

func (f *fakeMountManager) MountAll(_ context.Context, root string, mounts []jail.Mount) error {
	f.calls++
	f.lastRoot = root
	f.lastList = append([]jail.Mount(nil), mounts...)
	return f.err
}

func (f *fakeMountManager) UnmountAll(_ context.Context, root string, mounts []jail.Mount) error {
	f.calls++
	f.lastRoot = root
	f.lastList = append([]jail.Mount(nil), mounts...)
	return f.err
}

func TestLifecycleFallbackMounts(t *testing.T) {
	ctx := context.Background()
	mounts := []jail.Mount{{Source: "data", Destination: "/data"}}
	boom := errors.New("boom")
	for name, call := range map[string]func(*lifecycleFallbackMounts) error{
		"validate":    func(m *lifecycleFallbackMounts) error { return m.Validate(ctx, mounts) },
		"mount-all":   func(m *lifecycleFallbackMounts) error { return m.MountAll(ctx, "/root", mounts) },
		"unmount-all": func(m *lifecycleFallbackMounts) error { return m.UnmountAll(ctx, "/root", mounts) },
	} {
		t.Run(name, func(t *testing.T) {
			helper := &fakeMountManager{}
			legacy := &fakeMountManager{}
			fallback := &lifecycleFallbackMounts{helper: helper, legacy: legacy}
			if err := call(fallback); err != nil || helper.calls != 1 || legacy.calls != 0 {
				t.Fatalf("helper mount = %v helper=%d legacy=%d", err, helper.calls, legacy.calls)
			}
			helper.err = volume.ErrNotFound
			if err := call(fallback); err != nil || helper.calls != 2 || legacy.calls != 1 {
				t.Fatalf("fallback mount = %v helper=%d legacy=%d", err, helper.calls, legacy.calls)
			}
			helper.err = boom
			if err := call(fallback); !errors.Is(err, boom) || helper.calls != 3 || legacy.calls != 1 {
				t.Fatalf("hard mount error = %v helper=%d legacy=%d", err, helper.calls, legacy.calls)
			}
		})
	}
}

type fakeLegacyVolumeZFS struct {
	zfs.Manager
	ensureName string
	setKey     string
}

func (f *fakeLegacyVolumeZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	f.ensureName = name
	return true, nil
}

func (f *fakeLegacyVolumeZFS) SetProperty(_ context.Context, _ string, key, _ string) error {
	f.setKey = key
	return nil
}

func TestLifecycleVolumeDatasetsKeepVolumeWritesLocal(t *testing.T) {
	ctx := context.Background()
	client, err := helper.NewZFSClient(&helper.Client{})
	if err != nil {
		t.Fatalf("NewZFSClient = %v", err)
	}
	legacy := &fakeLegacyVolumeZFS{}
	wrapped := &lifecycleVolumeDatasets{ClientZFS: client, legacy: legacy}
	if created, err := wrapped.EnsureDataset(ctx, "zroot/harry/volumes/volume-a1"); err != nil ||
		!created || legacy.ensureName != "zroot/harry/volumes/volume-a1" {
		t.Fatalf("volume EnsureDataset = %v %v legacy=%q", created, err, legacy.ensureName)
	}
	if err := wrapped.SetProperty(ctx, "zroot/harry/volumes/volume-a1", "mountpoint", "/x"); err != nil ||
		legacy.setKey != "mountpoint" {
		t.Fatalf("volume SetProperty = %v key=%q", err, legacy.setKey)
	}
	if _, err := wrapped.EnsureDataset(ctx, "zroot/harry/jails/a1"); err == nil {
		t.Fatal("jail EnsureDataset bypassed the helper client")
	}
	if err := wrapped.SetProperty(ctx, "zroot/harry/jails/a1", "harry:identity", "x"); err == nil {
		t.Fatal("jail SetProperty bypassed the helper client")
	}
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
