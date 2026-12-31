package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func newBuildFlagCommand() *cobra.Command {
	command := &cobra.Command{Use: "build"}
	addImageBuildFlags(command)
	return command
}

func withStdoutTerminal(t *testing.T, value bool) {
	t.Helper()
	old := stdoutIsTerminal
	stdoutIsTerminal = func() bool { return value }
	t.Cleanup(func() { stdoutIsTerminal = old })
}

func TestBuildModeFlagsRegistered(t *testing.T) {
	for _, command := range []*cobra.Command{buildCommand, imageBuildCommand} {
		for _, flag := range []string{
			"strict-docker-mode", "strict-bsd-mode", "file", "tag", "no-cache",
			"quiet", "keep-run-output", "progress",
		} {
			if !hasFlag(command, flag) {
				t.Errorf("%s: flag --%s not registered", command.Name(), flag)
			}
		}
	}
	if buildCommand.RunE == nil || imageBuildCommand.RunE == nil {
		t.Error("build commands have no RunE handler")
	}
}

func TestBuildModeOptions(t *testing.T) {
	command := newBuildFlagCommand()
	options, err := buildModeOptions(command)
	if err != nil || options.StrictDocker || options.StrictBSD {
		t.Fatalf("default buildModeOptions = %+v, %v", options, err)
	}
	if err := command.Flags().Set("strict-docker-mode", "true"); err != nil {
		t.Fatalf("set strict-docker-mode: %v", err)
	}
	options, err = buildModeOptions(command)
	if err != nil || !options.StrictDocker || options.StrictBSD {
		t.Fatalf("strict Docker options = %+v, %v", options, err)
	}

	command = newBuildFlagCommand()
	if err := command.Flags().Set("strict-bsd-mode", "true"); err != nil {
		t.Fatalf("set strict-bsd-mode: %v", err)
	}
	options, err = buildModeOptions(command)
	if err != nil || options.StrictDocker || !options.StrictBSD {
		t.Fatalf("strict BSD options = %+v, %v", options, err)
	}

	command = newBuildFlagCommand()
	for _, flag := range []string{"strict-docker-mode", "strict-bsd-mode"} {
		if err := command.Flags().Set(flag, "true"); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	if _, err := buildModeOptions(command); !errors.Is(err, jailfile.ErrModeConflict) ||
		!strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("conflict error = %v", err)
	}
}

func TestParseBuildRequestFlagsAndArguments(t *testing.T) {
	command := newBuildFlagCommand()
	if err := command.Flags().Set("tag", "demo"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("file", "custom.docker"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("no-cache", "true"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("strict-docker-mode", "true"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("quiet", "true"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("keep-run-output", "true"); err != nil {
		t.Fatal(err)
	}
	if err := command.Flags().Set("progress", "rawjson"); err != nil {
		t.Fatal(err)
	}
	request, err := parseBuildRequest(command, []string{"ctx"})
	if err != nil {
		t.Fatalf("parseBuildRequest error: %v", err)
	}
	if request.contextDir != "ctx" || request.filePath != "custom.docker" || !request.fileSet ||
		request.tag != "demo" || !request.noCache || !request.quiet || !request.keepRunOutput ||
		request.progress != build.ProgressModeRawJSON || !request.discovery.StrictDocker {
		t.Errorf("request = %+v", request)
	}
	command = newBuildFlagCommand()
	if err := command.Flags().Set("tag", "demo:latest"); err != nil {
		t.Fatal(err)
	}
	request, err = parseBuildRequest(command, nil)
	if err != nil || request.contextDir != "." || request.tag != "demo:latest" ||
		request.quiet || request.keepRunOutput || request.progress != build.ProgressModeAuto {
		t.Errorf("default request = %+v, %v", request, err)
	}
	shorthand := newBuildFlagCommand()
	if err := shorthand.Flags().Parse([]string{
		"-q", "--keep-run-output", "--progress", "rawjson", "-t", "demo:latest",
	}); err != nil {
		t.Fatalf("parse shorthand flags: %v", err)
	}
	request, err = parseBuildRequest(shorthand, []string{"ctx"})
	if err != nil || !request.quiet || !request.keepRunOutput ||
		request.progress != build.ProgressModeRawJSON {
		t.Errorf("shorthand request = %+v, %v", request, err)
	}
}

func TestParseBuildRequestErrors(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(*cobra.Command, *[]string)
		errPart string
	}{
		{
			name: "mode conflict",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("strict-docker-mode", "true")
				_ = command.Flags().Set("strict-bsd-mode", "true")
			},
			errPart: "cannot be combined",
		},
		{
			name: "unsupported flag",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("build-arg", "X=1")
			},
			errPart: "--build-arg is not supported",
		},
		{
			name:    "too many arguments",
			arrange: func(_ *cobra.Command, args *[]string) { *args = []string{"ctx", "extra"} },
			errPart: "at most one local context path",
		},
		{
			name:    "stdin context",
			arrange: func(_ *cobra.Command, args *[]string) { *args = []string{"-"} },
			errPart: "stdin contexts",
		},
		{
			name:    "url context",
			arrange: func(_ *cobra.Command, args *[]string) { *args = []string{"https://example.com/ctx"} },
			errPart: "URL contexts",
		},
		{
			name:    "git context",
			arrange: func(_ *cobra.Command, args *[]string) { *args = []string{"git@example.com:ctx"} },
			errPart: "URL contexts",
		},
		{
			name: "empty file flag",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("file", "")
			},
			errPart: "--file requires a path",
		},
		{
			name:    "missing tag",
			arrange: func(_ *cobra.Command, _ *[]string) {},
			errPart: "exactly one --tag",
		},
		{
			name: "multiple tags",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("tag", "first:latest")
				_ = command.Flags().Set("tag", "second:latest")
			},
			errPart: "exactly one --tag",
		},
		{
			name: "empty tag",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("tag", "  ")
			},
			errPart: "exactly one --tag",
		},
		{
			name: "invalid progress",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("tag", "demo:latest")
				_ = command.Flags().Set("progress", "bogus")
			},
			errPart: "unsupported progress mode",
		},
		{
			name: "empty progress",
			arrange: func(command *cobra.Command, _ *[]string) {
				_ = command.Flags().Set("tag", "demo:latest")
				_ = command.Flags().Set("progress", "")
			},
			errPart: "unsupported progress mode",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			command := newBuildFlagCommand()
			args := []string{"ctx"}
			testCase.arrange(command, &args)
			if _, err := parseBuildRequest(command, args); err == nil || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("parseBuildRequest error = %v, want %q", err, testCase.errPart)
			}
		})
	}
}

func TestRejectBuildFlagsOnlyRejectsChangedUnsupportedFlags(t *testing.T) {
	command := newBuildFlagCommand()
	if err := rejectBuildFlags(command); err != nil {
		t.Errorf("default rejectBuildFlags error = %v", err)
	}
	for _, flag := range []string{
		"add-host", "build-arg", "cache-from", "label", "platform", "pull", "target",
	} {
		command = newBuildFlagCommand()
		value := "true"
		if flag == "build-arg" || flag == "add-host" || flag == "label" {
			value = "X=1"
		}
		if err := command.Flags().Set(flag, value); err != nil {
			t.Fatalf("set --%s: %v", flag, err)
		}
		if err := rejectBuildFlags(command); err == nil || !strings.Contains(err.Error(), flag) {
			t.Errorf("rejectBuildFlags --%s error = %v", flag, err)
		}
	}
	// Supported flags may be changed without rejection.
	command = newBuildFlagCommand()
	for name, value := range map[string]string{
		"file": "Jailfile", "tag": "demo:latest", "no-cache": "true",
		"strict-docker-mode": "true", "quiet": "true", "keep-run-output": "true",
		"progress": "plain",
	} {
		if err := command.Flags().Set(name, value); err != nil {
			t.Fatalf("set --%s: %v", name, err)
		}
	}
	if err := rejectBuildFlags(command); err != nil {
		t.Errorf("supported flags rejected: %v", err)
	}
}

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
	withStdoutTerminal(t, true)

	command := newBuildFlagCommand()
	stdout := &bytes.Buffer{}
	command.SetOut(stdout)
	request := buildRequest{
		contextDir: "ctx", filePath: "Jailfile", fileSet: true,
		tag: "demo:v1", noCache: true, quiet: true, keepRunOutput: true,
		progress:  build.ProgressModeRawJSON,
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
		options.DatasetRoot != "zroot/harry" || options.DataDir != config.Default().DataDir ||
		options.Subnet != "10.0.0.0/24" || options.Loopback != "lo1" ||
		options.DevfsRuleset != "10" || options.Progress != command.OutOrStdout() ||
		options.ProgressMode != build.ProgressModeRawJSON || !options.ProgressTerminal ||
		!options.Quiet || !options.KeepRunOutput {
		t.Errorf("options = %+v", options)
	}
	_, defaultOptions, err := buildFactory(command, buildRequest{})
	if err != nil || defaultOptions.ProgressMode != build.ProgressModeAuto ||
		!defaultOptions.ProgressTerminal || defaultOptions.Quiet || defaultOptions.KeepRunOutput {
		t.Errorf("default options = %+v, %v", defaultOptions, err)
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
	withStdoutTerminal(t, false)
	reconciler := &stubReconciler{}
	withReconcileFactory(t, func() (reconcileService, error) { return reconciler, nil })
	identity := "demo:latest@sha256:" + strings.Repeat("a", 64)
	service := &stubBuildService{result: build.Result{
		Selection: jailfile.Selection{Path: "ctx/Jailfile", Mode: jailfile.ModeBSD},
		Warnings: []jailfile.Warning{
			{Directive: "Jailfile", Message: "multiple case variants found: Jailfile, jailfile; using Jailfile"},
			{Line: 4, Directive: "ARG", Phase: 6,
				Message: "ARG is deferred to Phase 6 and was skipped"},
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
	want := "warning: 1 deferred directive(s) were skipped; the resulting image may differ from a Docker build\n" +
		"built " + identity + "\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}

	// Without deferred warnings only the built line is emitted.
	service.result.Warnings = nil
	stdout.Reset()
	if err := runBuild(command, nil); err != nil {
		t.Fatalf("runBuild no-warning error: %v", err)
	}
	want = "built " + identity + "\n"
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
		{name: "invalid progress", arrange: func(command *cobra.Command, _ *[]string) {
			_ = command.Flags().Set("progress", "verbose")
		}},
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

func TestRunBuildProgressModesQuietStreamingAndFailures(t *testing.T) {
	withStdoutTerminal(t, false)
	reconciler := &stubReconciler{}
	withReconcileFactory(t, func() (reconcileService, error) { return reconciler, nil })
	identity := "demo:latest@sha256:" + strings.Repeat("b", 64)
	result := build.Result{
		Identity: identity,
		Warnings: []jailfile.Warning{{Line: 4, Directive: "ARG", Phase: 6, Message: "deferred"}},
	}
	service := &stubBuildService{result: result}
	withBuildFactory(t, func(_ *cobra.Command, _ buildRequest) (buildService, build.Options, error) {
		return service, build.Options{}, nil
	})
	newCommand := func(extra ...string) (*cobra.Command, *bytes.Buffer) {
		command := newBuildFlagCommand()
		if err := command.Flags().Set("tag", "demo:latest"); err != nil {
			t.Fatal(err)
		}
		for index := 0; index < len(extra); index += 2 {
			if err := command.Flags().Set(extra[index], extra[index+1]); err != nil {
				t.Fatal(err)
			}
		}
		stdout := &bytes.Buffer{}
		command.SetOut(stdout)
		return command, stdout
	}

	command, stdout := newCommand("progress", "rawjson")
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("rawjson runBuild error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("rawjson command output = %q", stdout.String())
	}
	var warningRecord, resultRecord build.ProgressEvent
	if err := json.Unmarshal([]byte(lines[0]), &warningRecord); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &resultRecord); err != nil {
		t.Fatal(err)
	}
	if warningRecord.Type != build.ProgressTypeWarning || resultRecord.Type != build.ProgressTypeResult ||
		resultRecord.Identity != identity {
		t.Errorf("rawjson command records = %+v, %+v", warningRecord, resultRecord)
	}

	command, stdout = newCommand("quiet", "true", "progress", "rawjson")
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("quiet runBuild error: %v", err)
	}
	if stdout.String() != "built "+identity+"\n" {
		t.Errorf("quiet command output = %q", stdout.String())
	}

	withStdoutTerminal(t, true)
	command, stdout = newCommand("progress", "tty")
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("tty runBuild error: %v", err)
	}
	if !strings.Contains(stdout.String(), "\x1b[") || !strings.Contains(stdout.String(), "built "+identity) {
		t.Errorf("tty command output = %q", stdout.String())
	}

	withStdoutTerminal(t, false)
	command, stdout = newCommand("progress", "tty")
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("tty fallback runBuild error: %v", err)
	}
	if strings.Contains(stdout.String(), "\x1b[") || !strings.Contains(stdout.String(), "built "+identity) {
		t.Errorf("tty fallback command output = %q", stdout.String())
	}

	streamed := service.result
	streamed.ProgressStreamed = true
	service.result = streamed
	command, stdout = newCommand()
	if err := runBuild(command, []string{"ctx"}); err != nil {
		t.Fatalf("streamed runBuild error: %v", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("streamed result re-rendered output: %q", stdout.String())
	}

	service.result = result
	for _, extra := range [][]string{nil, {"quiet", "true"}, {"progress", "rawjson"}} {
		command, _ = newCommand(extra...)
		command.SetOut(failingWriter{})
		if err := runBuild(command, []string{"ctx"}); err == nil {
			t.Fatalf("runBuild output failure with %v returned no error", extra)
		}
	}

	if err := renderBuildResult(&bytes.Buffer{}, build.Result{
		Identity: identity,
	}, buildRenderSettings{mode: build.ProgressModePlain}); err != nil {
		t.Errorf("renderBuildResult default settings error: %v", err)
	}
	if err := renderBuildResult(&bytes.Buffer{}, build.Result{
		Identity: identity,
	}); err != nil {
		t.Errorf("renderBuildResult plain error: %v", err)
	}
}
