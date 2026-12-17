package command

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/spf13/cobra"
)

func newBuildFlagCommand() *cobra.Command {
	command := &cobra.Command{Use: "build"}
	addImageBuildFlags(command)
	return command
}

func TestBuildModeFlagsRegistered(t *testing.T) {
	for _, command := range []*cobra.Command{buildCommand, imageBuildCommand} {
		for _, flag := range []string{
			"strict-docker-mode", "strict-bsd-mode", "file", "tag", "no-cache",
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
	request, err := parseBuildRequest(command, []string{"ctx"})
	if err != nil {
		t.Fatalf("parseBuildRequest error: %v", err)
	}
	if request.contextDir != "ctx" || request.filePath != "custom.docker" || !request.fileSet ||
		request.tag != "demo" || !request.noCache || !request.discovery.StrictDocker {
		t.Errorf("request = %+v", request)
	}
	command = newBuildFlagCommand()
	if err := command.Flags().Set("tag", "demo:latest"); err != nil {
		t.Fatal(err)
	}
	request, err = parseBuildRequest(command, nil)
	if err != nil || request.contextDir != "." || request.tag != "demo:latest" {
		t.Errorf("default request = %+v, %v", request, err)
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
		"add-host", "build-arg", "cache-from", "label", "platform", "pull", "quiet", "target",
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
		"strict-docker-mode": "true",
	} {
		if err := command.Flags().Set(name, value); err != nil {
			t.Fatalf("set --%s: %v", name, err)
		}
	}
	if err := rejectBuildFlags(command); err != nil {
		t.Errorf("supported flags rejected: %v", err)
	}
}
