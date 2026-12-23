// Package jailfile implements the pure Phase 2 build-file model: types,
// lexer, parser and validation. It performs no host execution or mutation.
package jailfile

import "github.com/geo-gaussian/harry-potter/internal/jail"

// Mode is the resolved build profile for a build file.
type Mode string

const (
	ModeDocker Mode = "docker"
	ModeBSD    Mode = "bsd"
)

// CommandForm is the Docker form of RUN, ENTRYPOINT and CMD.
type CommandForm string

const (
	CommandExec  CommandForm = "exec"
	CommandShell CommandForm = "shell"
)

// DiscoveryOptions controls deterministic build-file discovery.
type DiscoveryOptions struct {
	ContextDir   string
	FilePath     string // explicit -f path; empty means discover
	FileSet      bool   // whether -f was explicitly provided
	StrictDocker bool
	StrictBSD    bool
}

// Warning records a deferred directive that was skipped during parsing.
type Warning struct {
	Line      int
	Directive string
	Phase     int
	Message   string
}

// Selection is the result of build-file discovery.
type Selection struct {
	Path     string
	Mode     Mode
	Cases    []string // canonical/case-variant candidates when multiple matched
	Warnings []Warning
}

// Instruction is one parsed build-file instruction with its source line and
// normalised form. Shell-form RUN/ENTRYPOINT/CMD keep their command string in
// Command; exec forms keep argv in Args.
type Instruction struct {
	Kind string // FROM, RUN, COPY, ADD, ENV, EXPOSE, WORKDIR, USER, SHELL,
	// LABEL, MAINTAINER, ENTRYPOINT, CMD, VOLUME, STOPSIGNAL or HEALTHCHECK
	Line      int
	Raw       string
	Args      []string
	Command   string
	Form      CommandForm
	Modifiers Modifiers
	// Healthcheck is the normalized active definition for HEALTHCHECK CMD.
	Healthcheck *jail.Healthcheck
	// HealthcheckCleared records HEALTHCHECK NONE.
	HealthcheckCleared bool
	Skipped            bool
	SkipPhase          int
}

// SafeSummary returns an instruction summary that never includes ENV values.
func (i Instruction) SafeSummary() string {
	if i.Kind == "ENV" {
		return "ENV <redacted>"
	}
	return i.String()
}

// CommandSpec keeps the Docker form and payload.
type CommandSpec struct {
	Form    CommandForm
	Args    []string
	Command string
}

// Modifiers carries validated COPY/ADD modifiers.
type Modifiers struct {
	Chown   string
	Chmod   string
	Exclude []string
}

// Plan is the parsed and validated build plan consumed by later phases.
type Plan struct {
	Selection    Selection
	Instructions []Instruction
	Warnings     []Warning
}

// Entry is a directory entry returned by the injectable Directory seam.
type Entry struct {
	Name  string
	IsDir bool
}

// Directory is the injected filesystem seam used by discovery and tests.
type Directory interface {
	ReadDir(name string) ([]Entry, error)
	ReadFile(name string) ([]byte, error)
}
