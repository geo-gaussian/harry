package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubUpdateService struct {
	records []jail.Jail
	err     error
	refs    []string
	options lifecycle.UpdateOptions
	calls   int
}

func (s *stubUpdateService) Update(
	_ context.Context,
	refs []string,
	options lifecycle.UpdateOptions,
) ([]jail.Jail, error) {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.options = options
	return s.records, s.err
}

func resetUpdate(t *testing.T) {
	t.Helper()
	oldFactory := updateFactory
	t.Cleanup(func() {
		updateFactory = oldFactory
		for _, command := range []*cobra.Command{updateCommand, jailUpdateCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(&bytes.Buffer{})
			command.SetErr(nil)
		}
	})
	for _, command := range []*cobra.Command{updateCommand, jailUpdateCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
	}
	updateFactory = func() (updateService, error) { return &stubUpdateService{}, nil }
}

func TestUpdateRegistersAndRuns(t *testing.T) {
	if !hasSubcommand(rootCommand, "update") || !hasSubcommand(jailCommand, "update") {
		t.Fatal("update is not registered on root and jail commands")
	}
	for _, flag := range []string{"cpus", "cpuset-cpus", "memory", "memory-swap", "pids-limit", "restart"} {
		if !hasFlag(updateCommand, flag) || !hasFlag(jailUpdateCommand, flag) {
			t.Errorf("--%s is not registered on both update commands", flag)
		}
	}
	resetUpdate(t)
	service := &stubUpdateService{records: []jail.Jail{{ID: "a1b2c3d4e5", Name: "web", State: jail.StateRunning}}}
	updateFactory = func() (updateService, error) { return service, nil }
	for flag, value := range map[string]string{
		"cpus": "1.5", "cpuset-cpus": "0-1", "memory": "256m", "memory-swap": "512m",
		"pids-limit": "64", "restart": "on-failure:2",
	} {
		if err := updateCommand.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	out := &bytes.Buffer{}
	updateCommand.SetOut(out)
	if err := runUpdate(updateCommand, []string{"web"}); err != nil {
		t.Fatalf("runUpdate error: %v", err)
	}
	if out.String() != "web running\n" {
		t.Errorf("stdout = %q", out.String())
	}
	want := jail.ResourceConfig{CPUs: "1.5", CPUSetCPUs: "0-1", Memory: "256m", MemorySwap: "512m", PidsLimit: 64}
	if service.calls != 1 || strings.Join(service.refs, ",") != "web" ||
		service.options.Resources != want || service.options.RestartPolicy != jail.RestartOnFailure {
		t.Errorf("update call = %+v refs=%v", service.options, service.refs)
	}
}

func TestUpdateJailSubcommandUsesSameHandler(t *testing.T) {
	resetUpdate(t)
	service := &stubUpdateService{records: []jail.Jail{{Name: "web", State: jail.StateRunning}}}
	updateFactory = func() (updateService, error) { return service, nil }
	if err := jailUpdateCommand.Flags().Set("memory", "128m"); err != nil {
		t.Fatal(err)
	}
	jailUpdateCommand.SetOut(&bytes.Buffer{})
	if err := runUpdate(jailUpdateCommand, []string{"web"}); err != nil {
		t.Fatalf("runUpdate error: %v", err)
	}
	if service.calls != 1 || service.options.Resources.Memory != "128m" {
		t.Errorf("service = %+v", service)
	}
}

func TestUpdateValidationsAndErrors(t *testing.T) {
	resetUpdate(t)
	if err := runUpdate(updateCommand, nil); err == nil {
		t.Fatal("runUpdate accepted no jail")
	}
	if err := updateCommand.Flags().Set("pids-limit", "0"); err != nil {
		t.Fatal(err)
	}
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, limits.ErrInvalidLimit) {
		t.Fatalf("zero pids error = %v", err)
	}
	resetUpdate(t)
	if err := updateCommand.Flags().Set("pids-limit", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, limits.ErrInvalidLimit) {
		t.Fatalf("invalid pids error = %v", err)
	}
	resetUpdate(t)
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Fatalf("no changes error = %v", err)
	}
	resetUpdate(t)
	if err := updateCommand.Flags().Set("restart", "bad"); err != nil {
		t.Fatal(err)
	}
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Fatalf("invalid restart error = %v", err)
	}
	resetUpdate(t)
	boom := errors.New("factory")
	updateFactory = func() (updateService, error) { return nil, boom }
	if err := updateCommand.Flags().Set("cpus", "2"); err != nil {
		t.Fatal(err)
	}
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetUpdate(t)
	serviceErr := errors.New("service")
	service := &stubUpdateService{records: []jail.Jail{{Name: "web", State: jail.StateRunning}}, err: serviceErr}
	updateFactory = func() (updateService, error) { return service, nil }
	if err := updateCommand.Flags().Set("cpus", "2"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	updateCommand.SetOut(out)
	if err := runUpdate(updateCommand, []string{"web"}); !errors.Is(err, serviceErr) {
		t.Fatalf("service error = %v", err)
	}
	if out.String() != "web running\n" {
		t.Errorf("partial output = %q", out.String())
	}
}

func TestUpdateFactoryBuildsService(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldReconcile := reconcileFactory
	t.Cleanup(func() { reconcileFactory = oldReconcile })
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }
	service, err := updateFactory()
	if err != nil || service == nil {
		t.Fatalf("updateFactory = %v, %v", service, err)
	}
	boom := errors.New("reconcile")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	if _, err := updateFactory(); !errors.Is(err, boom) {
		t.Fatalf("updateFactory error = %v", err)
	}
}

func TestLimitFlagsOnCreateAndRun(t *testing.T) {
	for _, flag := range []string{"cpus", "cpuset-cpus", "memory", "memory-swap", "pids-limit", "restart"} {
		for _, command := range []*cobra.Command{createCommand, jailCreateCommand, runCommand, jailRunCommand} {
			if !hasFlag(command, flag) {
				t.Errorf("%s is missing --%s", command.Name(), flag)
			}
		}
	}
	resetLifecycle(t)
	createStub := &stubCreateService{record: jail.Jail{ID: "a1b2c3d4e5", Name: "demo"}}
	createFactory = func() (createService, lifecycle.RunOptions, error) {
		return createStub, lifecycle.RunOptions{DatasetRoot: "zroot/harry"}, nil
	}
	for flag, value := range map[string]string{
		"cpus": "0.5", "cpuset-cpus": "0", "memory": "256m", "memory-swap": "512m",
		"pids-limit": "32", "restart": "always",
	} {
		if err := createCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := runCreate(createCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runCreate error: %v", err)
	}
	want := jail.ResourceConfig{CPUs: "0.5", CPUSetCPUs: "0", Memory: "256m", MemorySwap: "512m", PidsLimit: 32}
	if createStub.options.Resources != want || createStub.options.RestartPolicy != jail.RestartAlways {
		t.Errorf("create options = %+v", createStub.options)
	}

	resetRun(t)
	runStub := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return runStub, lifecycle.RunOptions{}, nil }
	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatal(err)
	}
	for flag, value := range map[string]string{
		"cpus": "0.5", "cpuset-cpus": "0", "memory": "256m", "memory-swap": "512m",
		"pids-limit": "32", "restart": "on-failure",
	} {
		if err := runCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if runStub.options.Resources != want || runStub.options.RestartPolicy != jail.RestartOnFailure {
		t.Errorf("run options = %+v", runStub.options)
	}
}

func TestCreateAndRunRejectInvalidLimitFlags(t *testing.T) {
	resetLifecycle(t)
	if err := createCommand.Flags().Set("pids-limit", "0"); err != nil {
		t.Fatal(err)
	}
	if err := runCreate(createCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, limits.ErrInvalidLimit) {
		t.Fatalf("create pids error = %v", err)
	}
	resetLifecycle(t)
	if err := createCommand.Flags().Set("restart", "bad"); err != nil {
		t.Fatal(err)
	}
	if err := runCreate(createCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Fatalf("create restart error = %v", err)
	}
	t.Run("run pids", func(t *testing.T) {
		resetRun(t)
		if err := runCommand.Flags().Set("detach", "true"); err != nil {
			t.Fatal(err)
		}
		if err := runCommand.Flags().Set("pids-limit", "abc"); err != nil {
			t.Fatal(err)
		}
		if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, limits.ErrInvalidLimit) {
			t.Fatalf("run pids error = %v", err)
		}
	})
	t.Run("run restart", func(t *testing.T) {
		resetRun(t)
		if err := runCommand.Flags().Set("detach", "true"); err != nil {
			t.Fatal(err)
		}
		if err := runCommand.Flags().Set("restart", "bad"); err != nil {
			t.Fatal(err)
		}
		if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
			t.Fatalf("run restart error = %v", err)
		}
	})
	if !mutatingCommands["update"] {
		t.Error("update is not marked as a mutating command")
	}
}
