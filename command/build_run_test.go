package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/build"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type stubBuildService struct {
	result  build.Result
	err     error
	options build.Options
	calls   int
}

func (s *stubBuildService) Build(_ context.Context, options build.Options) (build.Result, error) {
	s.calls++
	s.options = options
	return s.result, s.err
}

func withBuildFactory(t *testing.T, factory func(*cobra.Command, buildRequest) (buildService, build.Options, error)) {
	t.Helper()
	old := buildFactory
	buildFactory = factory
	t.Cleanup(func() { buildFactory = old })
}

func withReconcileFactory(t *testing.T, factory func() (reconcileService, error)) {
	t.Helper()
	old := reconcileFactory
	reconcileFactory = factory
	t.Cleanup(func() { reconcileFactory = old })
}

func TestBuildFactoryUsesConfigurationAndFlags(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldDevfs := devfsRulesetFactory
	t.Cleanup(func() { devfsRulesetFactory = oldDevfs })
	devfsRulesetFactory = func() (string, error) { return "10", nil }

	command := newBuildFlagCommand()
	stderr := &bytes.Buffer{}
	command.SetErr(stderr)
	request := buildRequest{
		contextDir: "ctx", filePath: "Jailfile", fileSet: true,
		tag: "demo:v1", noCache: true,
		discovery: jailfile.DiscoveryOptions{StrictDocker: true},
	}
	service, options, err := buildFactory(command, request)
	if err != nil {
		t.Fatalf("buildFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("buildFactory returned nil service")
	}
	if options.ContextDir != "ctx" || options.FilePath != "Jailfile" || !options.FileSet ||
		options.Tag != "demo:v1" || !options.NoCache || !options.StrictDocker || options.StrictBSD ||
		options.DatasetRoot != "zroot/azkaban" || options.DataDir != "/var/db/harry-potter" ||
		options.Subnet != "10.0.0.0/24" || options.Loopback != "lo1" ||
		options.DevfsRuleset != "10" || options.Progress != command.ErrOrStderr() {
		t.Errorf("options = %+v", options)
	}
}

func TestBuildFactoryReportsConfigAndDevfsErrors(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldDevfs := devfsRulesetFactory
	t.Cleanup(func() { devfsRulesetFactory = oldDevfs })
	boom := errors.New("devfs")
	devfsRulesetFactory = func() (string, error) { return "", boom }
	if _, _, err := buildFactory(newBuildFlagCommand(), buildRequest{}); !errors.Is(err, boom) {
		t.Fatalf("buildFactory devfs error = %v", err)
	}
	devfsRulesetFactory = func() (string, error) { return "10", nil }
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, _, err := buildFactory(newBuildFlagCommand(), buildRequest{}); err == nil {
		t.Fatal("buildFactory returned no error for invalid config")
	}
}

func TestRunBuildRendersStableOutputAndPassesOptions(t *testing.T) {
	reconciler := &stubReconciler{}
	withReconcileFactory(t, func() (reconcileService, error) { return reconciler, nil })
	identity := "demo:latest@sha256:" + strings.Repeat("a", 64)
	service := &stubBuildService{result: build.Result{
		Selection: jailfile.Selection{Path: "ctx/Jailfile", Mode: jailfile.ModeBSD},
		Warnings: []jailfile.Warning{
			{Directive: "Jailfile", Message: "multiple case variants found: Jailfile, jailfile; using Jailfile"},
			{Line: 4, Directive: "VOLUME", Phase: 3,
				Message: "VOLUME is deferred to Phase 3 and was skipped"},
			{Line: 5, Directive: "ADD", Message: "BSD mode stripped implicit setuid/setgid bits"},
		},
		Identity: identity,
	}}
	var seenRequest buildRequest
	withBuildFactory(t, func(_ *cobra.Command, request buildRequest) (buildService, build.Options, error) {
		seenRequest = request
		return service, build.Options{Tag: "factory-options"}, nil
	})
	command := newBuildFlagCommand()
	if err := command.Flags().Set("tag", "demo:v1"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("no-cache", "true"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("strict-bsd-mode", "true"); err != nil {
		t.Fatal(err)
	}
	stdout := &bytes.Buffer{}
	command.SetOut(stdout)
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("runBuild error: %v", err)
	}
	if reconciler.calls != 1 || service.calls != 1 {
		t.Errorf("reconcile calls=%d service calls=%d", reconciler.calls, service.calls)
	}
	if seenRequest.contextDir != "ctx" || seenRequest.tag != "demo:v1" ||
		!seenRequest.noCache || !seenRequest.discovery.StrictBSD {
		t.Errorf("request = %+v", seenRequest)
	}
	if service.options.Tag != "factory-options" {
		t.Errorf("service options = %+v", service.options)
	}
	want := "using ctx/Jailfile (bsd mode)\n" +
		"warning: multiple case variants found: Jailfile, jailfile; using Jailfile\n" +
		"warning: line 4: VOLUME is deferred to Phase 3 and was skipped\n" +
		"warning: line 5: BSD mode stripped implicit setuid/setgid bits\n" +
		"warning: 1 deferred directive(s) were skipped; the resulting image may differ from a Docker build\n" +
		"built " + identity + "\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}

	// Without warnings only the selection and built lines are emitted.
	service.result.Warnings = nil
	stdout.Reset()
	if err := runBuild(command, nil); err != nil {
		t.Fatalf("runBuild no-warning error: %v", err)
	}
	want = "using ctx/Jailfile (bsd mode)\nbuilt " + identity + "\n"
	if stdout.String() != want {
		t.Errorf("stdout no warnings =\n%s\nwant\n%s", stdout.String(), want)
	}
}

func TestRunBuildRejectsInvalidInputBeforeSideEffects(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(*cobra.Command, *[]string)
	}{
		{name: "missing tag", arrange: func(*cobra.Command, *[]string) {}},
		{name: "mode conflict", arrange: func(command *cobra.Command, _ *[]string) {
			_ = command.Flags().Set("strict-docker-mode", "true")
			_ = command.Flags().Set("strict-bsd-mode", "true")
		}},
		{name: "unsupported flag", arrange: func(command *cobra.Command, _ *[]string) {
			_ = command.Flags().Set("target", "stage")
		}},
		{name: "stdin context", arrange: func(_ *cobra.Command, args *[]string) { *args = []string{"-"} }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			reconcileCalls := 0
			factoryCalls := 0
			withReconcileFactory(t, func() (reconcileService, error) {
				reconcileCalls++
				return &stubReconciler{}, nil
			})
			withBuildFactory(t, func(*cobra.Command, buildRequest) (buildService, build.Options, error) {
				factoryCalls++
				return &stubBuildService{}, build.Options{}, nil
			})
			command := newBuildFlagCommand()
			args := []string{"ctx"}
			testCase.arrange(command, &args)
			if err := runBuild(command, args); err == nil {
				t.Fatal("runBuild returned no error")
			}
			if reconcileCalls != 0 || factoryCalls != 0 {
				t.Errorf("side effects occurred: reconcile=%d factory=%d", reconcileCalls, factoryCalls)
			}
		})
	}
}

func TestRunBuildReportsReconcileAndFactoryErrors(t *testing.T) {
	boom := errors.New("boom")
	validCommand := func() *cobra.Command {
		command := newBuildFlagCommand()
		if err := command.Flags().Set("tag", "demo:latest"); err != nil {
			t.Fatal(err)
		}
		return command
	}

	withReconcileFactory(t, func() (reconcileService, error) { return nil, boom })
	if err := runBuild(validCommand(), []string{"ctx"}); !errors.Is(err, boom) {
		t.Fatalf("reconcile factory error = %v", err)
	}

	withReconcileFactory(t, func() (reconcileService, error) {
		return &stubReconciler{err: boom}, nil
	})
	factoryCalls := 0
	withBuildFactory(t, func(*cobra.Command, buildRequest) (buildService, build.Options, error) {
		factoryCalls++
		return &stubBuildService{}, build.Options{}, nil
	})
	if err := runBuild(validCommand(), []string{"ctx"}); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reconciling state") {
		t.Fatalf("reconcile error = %v", err)
	}
	if factoryCalls != 0 {
		t.Error("buildFactory called after reconcile failure")
	}

	withReconcileFactory(t, func() (reconcileService, error) { return &stubReconciler{}, nil })
	withBuildFactory(t, func(*cobra.Command, buildRequest) (buildService, build.Options, error) {
		return nil, build.Options{}, boom
	})
	if err := runBuild(validCommand(), []string{"ctx"}); !errors.Is(err, boom) {
		t.Fatalf("buildFactory error = %v", err)
	}

	service := &stubBuildService{err: boom}
	withBuildFactory(t, func(*cobra.Command, buildRequest) (buildService, build.Options, error) {
		return service, build.Options{}, nil
	})
	if err := runBuild(validCommand(), []string{"ctx"}); !errors.Is(err, boom) {
		t.Fatalf("build service error = %v", err)
	}
	if service.calls != 1 {
		t.Errorf("build service calls = %d, want 1", service.calls)
	}
}
