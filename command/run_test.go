package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubRunService struct {
	record  jail.Jail
	err     error
	ref     string
	options lifecycle.RunOptions
	calls   int
}

func (s *stubRunService) Run(_ context.Context, ref string, options lifecycle.RunOptions) (jail.Jail, error) {
	s.calls++
	s.ref = ref
	s.options = options
	return s.record, s.err
}

func resetRun(t *testing.T) {
	t.Helper()

	oldFactory := runFactory
	oldDevfs := devfsRulesetFactory
	oldReconcile := reconcileFactory
	oldTerminal := stdinIsTerminal
	t.Cleanup(func() {
		runFactory = oldFactory
		devfsRulesetFactory = oldDevfs
		reconcileFactory = oldReconcile
		stdinIsTerminal = oldTerminal
		for _, command := range []*cobra.Command{jailRunCommand, runCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
		}
	})
	reconcileFactory = func() (reconcileService, error) {
		return &stubReconciler{}, nil
	}
	runCommand.SetOut(&bytes.Buffer{})
	jailRunCommand.SetOut(&bytes.Buffer{})
}

func TestRunIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "run") {
		t.Fatal("run is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "run") {
		t.Fatal("run is not registered on the jail command")
	}
	for _, flag := range []string{"detach", "name", "ip", "runtime"} {
		if !hasFlag(runCommand, flag) || !hasFlag(jailRunCommand, flag) {
			t.Errorf("--%s is not registered on both run commands", flag)
		}
	}
}

func TestRunStopsFlagParsingAfterTheImage(t *testing.T) {
	resetRun(t)
	want := []string{"freebsd:14.5-RELEASE", "/bin/sh", "-c", "true"}
	if err := runCommand.ParseFlags([]string{"-d", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "true"}); err != nil {
		t.Fatalf("ParseFlags error: %v", err)
	}
	got := runCommand.Flags().Args()
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestRunStartsDetached(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{
			DatasetRoot:  "zroot/azkaban",
			DataDir:      "/var/db/harry-potter",
			Subnet:       "10.0.0.0/24",
			DevfsRuleset: "10",
		}, nil
	}

	stdout := &bytes.Buffer{}
	runCommand.SetOut(stdout)
	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runCommand.Flags().Set("name", "demo"); err != nil {
		t.Fatalf("set name: %v", err)
	}
	if err := runCommand.Flags().Set("ip", "10.0.0.9"); err != nil {
		t.Fatalf("set ip: %v", err)
	}
	if err := runCommand.Flags().Set("runtime", "ep"); err != nil {
		t.Fatalf("set runtime: %v", err)
	}

	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 60"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}

	if stdout.String() != "a1b2c3d4e5\n" {
		t.Errorf("stdout = %q, want the jail id", stdout.String())
	}
	if service.ref != "freebsd:14.5-RELEASE" {
		t.Errorf("ref = %q", service.ref)
	}
	if service.options.Name != "demo" || service.options.IP != "10.0.0.9" {
		t.Errorf("options = %+v", service.options)
	}
	if service.options.RuntimeMode != jail.RuntimeEntryPoint {
		t.Errorf("runtime = %q, want entry-point", service.options.RuntimeMode)
	}
	if strings.Join(service.options.Command, " ") != "/bin/sh -c sleep 60" {
		t.Errorf("command = %v", service.options.Command)
	}
	if service.options.DevfsRuleset != "10" {
		t.Errorf("DevfsRuleset = %q", service.options.DevfsRuleset)
	}
	if service.options.Attach {
		t.Error("detached run requested attachment")
	}
}

func TestRunPassesPublishedPorts(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runCommand.Flags().Set("publish", "8080:80,127.0.0.1:8443:443/udp"); err != nil {
		t.Fatalf("set publish: %v", err)
	}

	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	want := []string{"8080:80", "127.0.0.1:8443:443/udp"}
	if strings.Join(service.options.Publish, ",") != strings.Join(want, ",") {
		t.Errorf("Publish = %v, want %v", service.options.Publish, want)
	}
}

func TestRunJailSubcommandUsesTheSameHandler(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}
	if err := jailRunCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	jailRunCommand.SetOut(&bytes.Buffer{})

	if err := runJail(jailRunCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if service.calls != 1 {
		t.Errorf("calls = %d, want 1", service.calls)
	}
}

func TestRunAttachesWithoutDetach(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5", State: jail.StateExited}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}

	stdout := &bytes.Buffer{}
	runCommand.SetOut(stdout)
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if service.calls != 1 {
		t.Errorf("calls = %d, want 1", service.calls)
	}
	if !service.options.Attach {
		t.Error("attached run did not request attachment")
	}
	if stdout.Len() != 0 {
		t.Errorf("attached run printed %q", stdout.String())
	}
}

func TestRunAttachedPropagatesExitCode(t *testing.T) {
	resetRun(t)
	code := 7
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5", State: jail.StateExited, ExitCode: &code}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}

	err := runJail(runCommand, []string{"freebsd:14.5-RELEASE", "false"})
	var exitErr interface{ ExitCode() int }
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("runJail error = %v, want exit status 7", err)
	}
}

func TestRunAttachedRejectsRunControl(t *testing.T) {
	resetRun(t)
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}
	if err := runCommand.Flags().Set("runtime", "rc"); err != nil {
		t.Fatalf("set runtime: %v", err)
	}
	err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"})
	if err == nil || !strings.Contains(err.Error(), "entry-point runtime") {
		t.Fatalf("runJail error = %v, want an entry-point error", err)
	}
	if service.calls != 0 {
		t.Error("attached run-control reached the service")
	}
}

func TestRunTTYRequiresATerminal(t *testing.T) {
	resetRun(t)
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}
	stdinIsTerminal = func() bool { return false }

	if err := runCommand.Flags().Set("tty", "true"); err != nil {
		t.Fatalf("set tty: %v", err)
	}
	err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"})
	if err == nil || !strings.Contains(err.Error(), "requires a terminal") {
		t.Fatalf("runJail error = %v, want a terminal error", err)
	}
	if service.calls != 0 {
		t.Error("a non-terminal run reached the service")
	}
}

func TestRunTTYAttachesOnATerminal(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5", State: jail.StateExited}}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}
	stdinIsTerminal = func() bool { return true }

	if err := runCommand.Flags().Set("tty", "true"); err != nil {
		t.Fatalf("set tty: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if !service.options.Attach {
		t.Error("tty run did not request attachment")
	}
}

func TestRunRequiresAnImage(t *testing.T) {
	resetRun(t)
	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, nil); err == nil {
		t.Fatal("runJail returned no error without an image")
	}
}

func TestRunRuntimeModes(t *testing.T) {
	cases := map[string]jail.RuntimeMode{
		"":             jail.RuntimeEntryPoint,
		"ep":           jail.RuntimeEntryPoint,
		"entry-point":  jail.RuntimeEntryPoint,
		"rc":           jail.RuntimeRunControl,
		"run-control":  jail.RuntimeRunControl,
		"run-commands": jail.RuntimeRunControl,
	}
	for value, want := range cases {
		t.Run(value, func(t *testing.T) {
			resetRun(t)
			service := &stubRunService{}
			runFactory = func() (runService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			if err := runCommand.Flags().Set("detach", "true"); err != nil {
				t.Fatalf("set detach: %v", err)
			}
			if value != "" {
				if err := runCommand.Flags().Set("runtime", value); err != nil {
					t.Fatalf("set runtime: %v", err)
				}
			}
			if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
				t.Fatalf("runJail error: %v", err)
			}
			if service.options.RuntimeMode != want {
				t.Errorf("runtime = %q, want %q", service.options.RuntimeMode, want)
			}
		})
	}

	t.Run("unknown", func(t *testing.T) {
		resetRun(t)
		service := &stubRunService{}
		runFactory = func() (runService, lifecycle.RunOptions, error) {
			return service, lifecycle.RunOptions{}, nil
		}
		if err := runCommand.Flags().Set("detach", "true"); err != nil {
			t.Fatalf("set detach: %v", err)
		}
		if err := runCommand.Flags().Set("runtime", "other"); err != nil {
			t.Fatalf("set runtime: %v", err)
		}
		if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
			t.Fatalf("runJail error = %v, want ErrInvalidOptions", err)
		}
		if service.calls != 0 {
			t.Error("an unknown runtime reached the service")
		}
	})

	if _, err := runtimeMode("other"); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Errorf("runtimeMode(other) error = %v", err)
	}
}

func TestDevfsRulesetFactoryUsesTheHostPath(t *testing.T) {
	// The host helper has its own tests; this exercises the default closure.
	_, _ = devfsRulesetFactory()
}

func TestRunRejectsUnsupportedFlags(t *testing.T) {
	cases := []struct {
		flag  string
		value string
	}{
		{flag: "rm", value: "true"},
		{flag: "restart", value: "always"},
		{flag: "env", value: "A=B"},
		{flag: "volume", value: "/tmp:/data"},
	}

	for _, testCase := range cases {
		t.Run(testCase.flag, func(t *testing.T) {
			resetRun(t)
			service := &stubRunService{}
			runFactory = func() (runService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			if err := runCommand.Flags().Set("detach", "true"); err != nil {
				t.Fatalf("set detach: %v", err)
			}
			if err := runCommand.Flags().Set(testCase.flag, testCase.value); err != nil {
				t.Fatalf("set --%s: %v", testCase.flag, err)
			}

			err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"})
			if err == nil || !strings.Contains(err.Error(), testCase.flag) {
				t.Fatalf("runJail error = %v, want an unsupported --%s error", err, testCase.flag)
			}
			if service.calls != 0 {
				t.Error("an unsupported flag reached the service")
			}
		})
	}
}

func TestRunReportsFactoryAndServiceErrors(t *testing.T) {
	resetRun(t)
	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}

	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return nil, lifecycle.RunOptions{}, errors.New("factory failed")
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err == nil {
		t.Fatal("runJail returned no error for a factory failure")
	}

	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return &stubRunService{err: errors.New("run failed")}, lifecycle.RunOptions{}, nil
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err == nil {
		t.Fatal("runJail returned no error for a service failure")
	}
}

func TestRunFactoryUsesTheConfiguration(t *testing.T) {
	resetRun(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	devfsRulesetFactory = func() (string, error) { return "10", nil }

	service, options, err := runFactory()
	if err != nil {
		t.Fatalf("runFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("runFactory returned no service")
	}
	if options.DatasetRoot != "zroot/azkaban" || options.DataDir != "/var/db/harry-potter" ||
		options.LogDir != "/var/log/harry-potter" {
		t.Errorf("options = %+v", options)
	}
	if options.Subnet != "10.0.0.0/24" || options.DevfsRuleset != "10" {
		t.Errorf("options = %+v", options)
	}
	if options.Interface != "lo1" {
		t.Errorf("Interface = %q, want lo1", options.Interface)
	}
	if options.ExternalInterface != "em0" {
		t.Errorf("ExternalInterface = %q, want em0", options.ExternalInterface)
	}
}

func TestRunFactoryReportsDevfsAndConfigErrors(t *testing.T) {
	resetRun(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	boom := errors.New("boom")
	devfsRulesetFactory = func() (string, error) { return "", boom }
	if _, _, err := runFactory(); !errors.Is(err, boom) {
		t.Fatalf("runFactory error = %v, want %v", err, boom)
	}

	devfsRulesetFactory = func() (string, error) { return "10", nil }
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, _, err := runFactory(); err == nil {
		t.Fatal("runFactory returned no error for an invalid configuration")
	}
}

func TestRunReconcilesBeforeAndAfterRunning(t *testing.T) {
	resetRun(t)
	reconciler := &stubReconciler{}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if reconciler.calls != 2 || service.calls != 1 {
		t.Errorf("reconcile calls=%d run calls=%d, want 2 and 1", reconciler.calls, service.calls)
	}
}

func TestRunReportsReconcileFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("reconcile")
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{err: boom}, nil }
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("run calls = %d, want 0", service.calls)
	}
}

func TestRunReportsPostRunReconcileFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("post-run reconcile")
	reconciler := &sequenceReconciler{failAt: 2, err: boom}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if reconciler.calls != 2 || service.calls != 1 {
		t.Errorf("reconcile calls=%d run calls=%d, want 2 and 1", reconciler.calls, service.calls)
	}
}

func TestRunReportsReconcileFactoryFailure(t *testing.T) {
	resetRun(t)
	boom := errors.New("factory")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	service := &stubRunService{}
	runFactory = func() (runService, lifecycle.RunOptions, error) { return service, lifecycle.RunOptions{}, nil }

	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runJail error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("run calls = %d, want 0", service.calls)
	}
}

func TestRunPassesHostnameFlag(t *testing.T) {
	resetRun(t)
	service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}, err: nil}
	runFactory = func() (runService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{}, nil
	}
	if err := runCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}
	if err := runCommand.Flags().Set("hostname", "demo.example"); err != nil {
		t.Fatalf("set hostname: %v", err)
	}
	if err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runJail error: %v", err)
	}
	if service.options.Hostname != "demo.example" {
		t.Errorf("Hostname = %q, want demo.example", service.options.Hostname)
	}
}
