package command

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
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
	oldSetup, oldServe, oldConfig, oldInit, oldRoot, oldOsArgs, oldExit :=
		helperSetupFactory, helperServeFactory, configFile, initErr, isRoot, os.Args, exitProcess
	t.Cleanup(func() {
		helperSetupFactory, helperServeFactory = oldSetup, oldServe
		configFile, initErr, isRoot, os.Args, exitProcess = oldConfig, oldInit, oldRoot, oldOsArgs, oldExit
		helperSetupCommand.SetOut(nil)
		_ = helperSetupCommand.Flags().Set("dry-run", "false")
		_ = helperSetupCommand.Flags().Set("yes", "false")
	})
	initErr = nil
	isRoot = func() bool { return true }
}

func TestHelperCommandsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "helper") || !hasSubcommand(helperCommand, "setup") ||
		!hasSubcommand(helperCommand, "serve") {
		t.Fatal("helper commands are not registered")
	}
	if !helperServeCommand.Hidden {
		t.Fatal("helper serve must be hidden")
	}
	if !hasFlag(helperSetupCommand, "dry-run") || !hasFlag(helperSetupCommand, "yes") ||
		helperSetupCommand.Flags().ShorthandLookup("y") == nil {
		t.Fatal("helper setup flags are missing")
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
