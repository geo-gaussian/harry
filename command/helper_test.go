package command

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/ops"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/spf13/cobra"
)

type stubHelperSetup struct {
	report  helper.BootstrapReport
	options helper.BootstrapOptions
	calls   int
	err     error
}

func (s *stubHelperSetup) Setup(_ context.Context, options helper.BootstrapOptions) (helper.BootstrapReport, error) {
	s.calls++
	s.options = options
	return s.report, s.err
}

type stubHelperServe struct {
	path string
	ctx  context.Context
	err  error
}

func (s *stubHelperServe) Run(ctx context.Context, path string) error {
	s.ctx, s.path = ctx, path
	return s.err
}

func resetHelperCommand(t *testing.T) {
	t.Helper()
	oldSetup, oldRepair, oldServe, oldConfig, oldInit, oldRoot, oldOsArgs, oldExit :=
		helperSetupFactory, helperRepairFactory, helperServeFactory,
		configFile, initErr, isRoot, os.Args, exitProcess
	t.Cleanup(func() {
		helperSetupFactory, helperRepairFactory, helperServeFactory = oldSetup, oldRepair, oldServe
		configFile, initErr, isRoot, os.Args, exitProcess = oldConfig, oldInit, oldRoot, oldOsArgs, oldExit
		helperSetupCommand.SetOut(nil)
		_ = helperSetupCommand.Flags().Set("dry-run", "false")
		_ = helperSetupCommand.Flags().Set("yes", "false")
		helperRepairCommand.SetOut(nil)
		_ = helperRepairCommand.Flags().Set("dry-run", "false")
		_ = helperRepairCommand.Flags().Set("yes", "false")
		if flag := helperRepairCommand.Flags().Lookup("transfer"); flag != nil {
			if slice, ok := flag.Value.(interface{ Replace([]string) error }); ok {
				_ = slice.Replace(nil)
			}
			flag.Changed = false
		}
	})
	initErr = nil
	isRoot = func() bool { return true }
}

func TestHelperCommandsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "helper") || !hasSubcommand(helperCommand, "setup") ||
		!hasSubcommand(helperCommand, "repair") || !hasSubcommand(helperCommand, "serve") {
		t.Fatal("helper commands are not registered")
	}
	if !helperServeCommand.Hidden {
		t.Fatal("helper serve must be hidden")
	}
	for _, command := range []*cobra.Command{helperSetupCommand, helperRepairCommand} {
		if !hasFlag(command, "dry-run") || !hasFlag(command, "yes") ||
			command.Flags().ShorthandLookup("y") == nil {
			t.Fatalf("%s flags are missing", command.Name())
		}
	}
	if !hasFlag(helperRepairCommand, "transfer") {
		t.Fatal("helper repair transfer flag is missing")
	}
}

func TestHelperPreRunRootCheck(t *testing.T) {
	resetHelperCommand(t)
	initErr = errors.New("user config ignored")
	if err := helperPreRun(helperSetupCommand, nil); err != nil || initErr != nil {
		t.Fatalf("root pre-run = %v initErr=%v", err, initErr)
	}
	isRoot = func() bool { return false }
	if err := helperPreRun(helperSetupCommand, nil); !errors.Is(err, ErrRootRequired) {
		t.Fatalf("non-root pre-run = %v", err)
	}
}

func TestHelperSetupCommand(t *testing.T) {
	resetHelperCommand(t)
	service := &stubHelperSetup{report: helper.BootstrapReport{
		Checks: []string{"group: harry"}, Changes: []string{"create policy /p"},
	}}
	helperSetupFactory = func(*cobra.Command) (helperSetupService, helper.BootstrapOptions, error) {
		return service, helper.BootstrapOptions{DryRun: true}, nil
	}
	buffer := &bytes.Buffer{}
	helperSetupCommand.SetOut(buffer)
	if err := helperSetupCommand.Flags().Set("dry-run", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runHelperSetup(helperSetupCommand, nil); err != nil {
		t.Fatal(err)
	}
	if service.calls != 1 || !service.options.DryRun ||
		!strings.Contains(buffer.String(), "check: group: harry\n") ||
		!strings.Contains(buffer.String(), "would change: create policy /p\n") {
		t.Fatalf("setup output=%q options=%+v calls=%d", buffer.String(), service.options, service.calls)
	}
	buffer.Reset()
	helperSetupFactory = func(*cobra.Command) (helperSetupService, helper.BootstrapOptions, error) {
		return service, helper.BootstrapOptions{Yes: true}, nil
	}
	if err := runHelperSetup(helperSetupCommand, nil); err != nil ||
		!strings.Contains(buffer.String(), "change: create policy /p\n") {
		t.Fatalf("yes output=%q err=%v", buffer.String(), err)
	}
	service.err = errors.New("setup failed")
	if err := runHelperSetup(helperSetupCommand, nil); err == nil {
		t.Fatal("setup error ignored")
	}
	helperSetupFactory = func(*cobra.Command) (helperSetupService, helper.BootstrapOptions, error) {
		return nil, helper.BootstrapOptions{}, errors.New("factory failed")
	}
	if err := runHelperSetup(helperSetupCommand, nil); err == nil {
		t.Fatal("factory error ignored")
	}
}

func TestHelperSetupFactoryUsesFlags(t *testing.T) {
	resetHelperCommand(t)
	if err := helperSetupCommand.Flags().Set("dry-run", "true"); err != nil {
		t.Fatal(err)
	}
	if err := helperSetupCommand.Flags().Set("yes", "true"); err != nil {
		t.Fatal(err)
	}
	service, options, err := helperSetupFactory(helperSetupCommand)
	if err != nil || service == nil || !options.DryRun || !options.Yes {
		t.Fatalf("helperSetupFactory() = %v, %+v, %v", service, options, err)
	}
}

type stubHelperRepair struct {
	options helper.RepairOptions
	report  helper.RepairReport
	calls   int
	err     error
}

func (s *stubHelperRepair) Run(_ context.Context, options helper.RepairOptions) (helper.RepairReport, error) {
	s.calls++
	s.options = options
	return s.report, s.err
}

func TestHelperRepairCommandAndFactory(t *testing.T) {
	resetHelperCommand(t)
	defaultRepairFactory := helperRepairFactory
	service := &stubHelperRepair{report: helper.RepairReport{
		Checks: []string{"managed dataset: zroot/harry"}, Changes: []string{"transfer jail ownership aaaaaaaaaa"},
	}}
	helperRepairFactory = func(*cobra.Command) (helperRepairService, helper.RepairOptions, error) {
		return service, helper.RepairOptions{DryRun: true}, nil
	}
	buffer := &bytes.Buffer{}
	helperRepairCommand.SetOut(buffer)
	if err := runHelperRepair(helperRepairCommand, nil); err != nil {
		t.Fatal(err)
	}
	if service.calls != 1 || !service.options.DryRun ||
		!strings.Contains(buffer.String(), "check: managed dataset: zroot/harry\n") ||
		!strings.Contains(buffer.String(), "would change: transfer jail ownership aaaaaaaaaa\n") {
		t.Fatalf("repair output=%q options=%+v calls=%d", buffer.String(), service.options, service.calls)
	}
	buffer.Reset()
	helperRepairFactory = func(*cobra.Command) (helperRepairService, helper.RepairOptions, error) {
		return service, helper.RepairOptions{Yes: true}, nil
	}
	if err := runHelperRepair(helperRepairCommand, nil); err != nil ||
		!strings.Contains(buffer.String(), "change: transfer jail ownership aaaaaaaaaa\n") {
		t.Fatalf("yes output=%q err=%v", buffer.String(), err)
	}
	service.err = errors.New("repair failed")
	if err := runHelperRepair(helperRepairCommand, nil); err == nil {
		t.Fatal("repair error ignored")
	}
	helperRepairFactory = func(*cobra.Command) (helperRepairService, helper.RepairOptions, error) {
		return nil, helper.RepairOptions{}, errors.New("factory failed")
	}
	if err := runHelperRepair(helperRepairCommand, nil); err == nil {
		t.Fatal("repair factory error ignored")
	}
	helperRepairFactory = defaultRepairFactory
	if err := helperRepairCommand.Flags().Set("dry-run", "true"); err != nil {
		t.Fatal(err)
	}
	if err := helperRepairCommand.Flags().Set("yes", "true"); err != nil {
		t.Fatal(err)
	}
	if err := helperRepairCommand.Flags().Set("transfer", "jail:aaaaaaaaaa=2000"); err != nil {
		t.Fatal(err)
	}
	repairService, options, err := helperRepairFactory(helperRepairCommand)
	if err != nil || repairService == nil || !options.DryRun || !options.Yes ||
		len(options.Transfers) != 1 || options.Transfers[0].OwnerUID != 2000 {
		t.Fatalf("helperRepairFactory() = %v, %+v, %v", repairService, options, err)
	}
	_ = helperRepairCommand.Flags().Set("transfer", "bad")
	if _, _, err := helperRepairFactory(helperRepairCommand); err == nil {
		t.Fatal("invalid transfer accepted")
	}
}

func TestHelperServeCommandAndFactory(t *testing.T) {
	resetHelperCommand(t)
	defaultServe := helperServeFactory
	service := &stubHelperServe{err: errors.New("serve failed")}
	helperServeFactory = func(*cobra.Command) (helperServeService, string, error) {
		return service, "/etc/harry/potter.yaml", nil
	}
	if err := runHelperServe(helperServeCommand, nil); !errors.Is(err, service.err) || service.ctx == nil ||
		service.path != "/etc/harry/potter.yaml" {
		t.Fatalf("serve err=%v path=%q", err, service.path)
	}
	helperServeFactory = func(*cobra.Command) (helperServeService, string, error) {
		return nil, "", errors.New("factory failed")
	}
	if err := runHelperServe(helperServeCommand, nil); err == nil {
		t.Fatal("serve factory error ignored")
	}
	configFile = "/tmp/potter.yaml"
	if service, path, err := defaultServe(helperServeCommand); err != nil || service == nil ||
		path != "/tmp/potter.yaml" {
		t.Fatalf("default serve factory = %v, %q, %v", service, path, err)
	}
}

func TestHelperServeCommandPersistentConfig(t *testing.T) {
	resetRootState(t)
	resetHelperCommand(t)
	t.Cleanup(func() { rootCommand.SetArgs(nil) })
	t.Setenv("HOME", t.TempDir())
	service := &stubHelperServe{err: errors.New("stop after capture")}
	helperServeFactory = func(*cobra.Command) (helperServeService, string, error) {
		return service, configFile, nil
	}
	rootCommand.SetArgs([]string{"helper", "serve", "--config", "/etc/harry/potter.yaml"})
	if err := rootCommand.Execute(); !errors.Is(err, service.err) {
		t.Fatalf("root helper serve = %v", err)
	}
	if service.path != "/etc/harry/potter.yaml" || service.ctx == nil {
		t.Fatalf("captured path=%q ctx=%v", service.path, service.ctx != nil)
	}
}

func TestHelperOperationBinder(t *testing.T) {
	dir := t.TempDir()
	state, err := helper.OpenHelperState(dir, filepath.Join(dir, "audit.jsonl"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	policy := &helper.Policy{
		Version: helper.PolicyVersion,
		State:   helper.StatePolicy{Dir: dir, AuditLog: filepath.Join(dir, "audit.jsonl"), MaxAuditBytes: 1 << 20},
		Managed: helper.ManagedRoots{Datasets: []string{"zroot/harry"}},
	}
	binder := helperOperationBinder(runner.NewFake())
	dispatcher := helper.NewDispatcher()
	if err := binder(policy, state, dispatcher); err != nil {
		t.Fatalf("binder success = %v", err)
	}
	if err := binder(policy, nil, helper.NewDispatcher()); err == nil {
		t.Fatal("binder accepted nil state")
	}
	oldRegistry, oldHost, oldZFS, oldImage, oldBuild, oldBuildJail, oldJail, oldVolume, oldLimits,
		oldNetwork, oldObserve :=
		newHelperRegistry, newHelperHostHandler, newHelperZFSHandler,
		newHelperImageHandler, newHelperBuildHandler, newHelperBuildJailHandler,
		newHelperJailHandler, newHelperVolumeHandler, newHelperLimitsHandler,
		newHelperNetworkHandler, newHelperObserveHandler
	t.Cleanup(func() {
		newHelperRegistry, newHelperHostHandler, newHelperZFSHandler,
			newHelperImageHandler, newHelperBuildHandler, newHelperBuildJailHandler,
			newHelperJailHandler, newHelperVolumeHandler, newHelperLimitsHandler,
			newHelperNetworkHandler, newHelperObserveHandler =
			oldRegistry, oldHost, oldZFS, oldImage, oldBuild, oldBuildJail, oldJail, oldVolume, oldLimits,
			oldNetwork, oldObserve
	})
	newHelperRegistry = func(*ops.Framework) (*ops.Registry, error) { return nil, errors.New("registry") }
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored registry error")
	}
	newHelperRegistry = oldRegistry
	newHelperHostHandler = func(runner.CommandRunner) (*ops.HostHandler, error) {
		return nil, errors.New("host factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored host factory error")
	}
	newHelperHostHandler = func(runner.CommandRunner) (*ops.HostHandler, error) {
		return &ops.HostHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored host registration error")
	}
	newHelperHostHandler = oldHost
	newHelperZFSHandler = func(runner.CommandRunner) (*ops.ZFSHandler, error) {
		return nil, errors.New("zfs factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored zfs factory error")
	}
	newHelperZFSHandler = func(runner.CommandRunner) (*ops.ZFSHandler, error) {
		return &ops.ZFSHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored zfs registration error")
	}
	newHelperZFSHandler = oldZFS
	newHelperImageHandler = func(runner.CommandRunner) (*ops.ImageHandler, error) {
		return nil, errors.New("image factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored image factory error")
	}
	newHelperImageHandler = func(runner.CommandRunner) (*ops.ImageHandler, error) {
		return &ops.ImageHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored image registration error")
	}
	newHelperImageHandler = oldImage
	newHelperBuildHandler = func(runner.CommandRunner) (*ops.BuildHandler, error) {
		return nil, errors.New("build factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored build factory error")
	}
	newHelperBuildHandler = func(runner.CommandRunner) (*ops.BuildHandler, error) {
		return &ops.BuildHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored build registration error")
	}
	newHelperBuildHandler = oldBuild
	newHelperBuildJailHandler = func(runner.CommandRunner) (*ops.BuildJailHandler, error) {
		return nil, errors.New("build jail factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored build jail factory error")
	}
	newHelperBuildJailHandler = func(runner.CommandRunner) (*ops.BuildJailHandler, error) {
		return &ops.BuildJailHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored build jail registration error")
	}
	newHelperBuildJailHandler = oldBuildJail
	newHelperJailHandler = func(runner.CommandRunner) (*ops.JailHandler, error) {
		return nil, errors.New("jail factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored jail factory error")
	}
	newHelperJailHandler = func(runner.CommandRunner) (*ops.JailHandler, error) {
		return &ops.JailHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored jail registration error")
	}
	newHelperJailHandler = oldJail
	newHelperVolumeHandler = func(runner.CommandRunner) (*ops.VolumeHandler, error) {
		return nil, errors.New("volume factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored volume factory error")
	}
	newHelperVolumeHandler = func(runner.CommandRunner) (*ops.VolumeHandler, error) {
		return &ops.VolumeHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored volume registration error")
	}
	newHelperVolumeHandler = oldVolume
	newHelperLimitsHandler = func(runner.CommandRunner) (*ops.LimitsHandler, error) {
		return nil, errors.New("limits factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored limits factory error")
	}
	newHelperLimitsHandler = func(runner.CommandRunner) (*ops.LimitsHandler, error) {
		return &ops.LimitsHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored limits registration error")
	}
	newHelperLimitsHandler = oldLimits
	newHelperNetworkHandler = func(runner.CommandRunner) (*ops.NetworkHandler, error) {
		return nil, errors.New("network factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored network factory error")
	}
	newHelperNetworkHandler = func(runner.CommandRunner) (*ops.NetworkHandler, error) {
		return &ops.NetworkHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored network registration error")
	}
	newHelperNetworkHandler = oldNetwork
	newHelperObserveHandler = func(runner.CommandRunner) (*ops.ObserveHandler, error) {
		return nil, errors.New("observe factory")
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored observe factory error")
	}
	newHelperObserveHandler = func(runner.CommandRunner) (*ops.ObserveHandler, error) {
		return &ops.ObserveHandler{}, nil
	}
	if err := binder(policy, state, helper.NewDispatcher()); err == nil {
		t.Fatal("binder ignored observe registration error")
	}
	newHelperObserveHandler = oldObserve
	occupied := helper.NewDispatcher()
	if err := occupied.Register("zfs.exists", helper.HandlerFunc(func(context.Context, helper.PeerIdentity,
		protocol.Request) (any, error) {
		return nil, nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := binder(policy, state, occupied); err == nil {
		t.Fatal("binder ignored bind error")
	}
}
