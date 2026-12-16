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
		for _, flag := range []string{"strict-docker-mode", "strict-bsd-mode"} {
			if !hasFlag(command, flag) {
				t.Errorf("%s: flag --%s not registered", command.Name(), flag)
			}
		}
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

func TestRunBuildRejectsConflictingModeFlagsBeforeExecution(t *testing.T) {
	command := newBuildFlagCommand()
	for _, flag := range []string{"strict-docker-mode", "strict-bsd-mode"} {
		if err := command.Flags().Set(flag, "true"); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	if err := runBuild(command, []string{"."}); !errors.Is(err, jailfile.ErrModeConflict) {
		t.Fatalf("runBuild conflict error = %v", err)
	}
	if err := runBuild(newBuildFlagCommand(), []string{"."}); err == nil ||
		!strings.Contains(err.Error(), "not yet implemented") {
		t.Fatalf("runBuild default error = %v", err)
	}
}
