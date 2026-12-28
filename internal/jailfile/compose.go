package jailfile

import (
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
)

// ErrNoCommand reports an image with no entrypoint, command or runtime args.
var ErrNoCommand = errors.New("no command to run")

// Compose applies supported metadata instructions to a copy of base. Named
// users remain unresolved here; use ComposeWithDatabases or ResolveUserIDs
// once the image passwd and group databases are available.
func Compose(base jail.ImageConfig, instructions []Instruction) (jail.ImageConfig, error) {
	return compose(base, instructions, nil, nil, false)
}

// ComposeWithDatabases applies metadata instructions and resolves USER names
// against the supplied image /etc/passwd and /etc/group contents.
func ComposeWithDatabases(
	base jail.ImageConfig,
	instructions []Instruction,
	passwd, group []byte,
) (jail.ImageConfig, error) {
	return compose(base, instructions, passwd, group, true)
}

func compose(
	base jail.ImageConfig,
	instructions []Instruction,
	passwd, group []byte,
	resolveUsers bool,
) (jail.ImageConfig, error) {
	config := base.Clone()
	cmdInChild := false

	for _, instruction := range instructions {
		if instruction.Skipped {
			continue
		}
		switch instruction.Kind {
		case "FROM", "RUN", "COPY", "ADD":
			continue
		case "ENV":
			entries, err := parseComposeAssignments(instruction)
			if err != nil {
				return jail.ImageConfig{}, err
			}
			if config.Env == nil {
				config.Env = make(map[string]string, len(entries))
			}
			for _, entry := range entries {
				key, value, _ := strings.Cut(entry, "=")
				config.Env[key] = value
			}
		case "EXPOSE":
			for _, entry := range instruction.Args {
				if !containsString(config.Expose, entry) {
					config.Expose = append(config.Expose, entry)
				}
			}
		case "WORKDIR":
			if len(instruction.Args) != 1 || instruction.Args[0] == "" {
				return jail.ImageConfig{}, errorAt(instruction.Line, "WORKDIR", "requires one resolved path")
			}
			config.WorkDir = instruction.Args[0]
		case "USER":
			if len(instruction.Args) != 1 {
				return jail.ImageConfig{}, errorAt(instruction.Line, "USER", "requires one user[:group] specification")
			}
			raw := instruction.Args[0]
			config.User = raw
			config.UserID = nil
			config.GroupID = nil
			resolved, err := jail.ResolveUserSpec(raw, passwd, group)
			switch {
			case err == nil:
				uid, gid := resolved.UID, resolved.GID
				config.UserID = &uid
				config.GroupID = &gid
			case resolveUsers:
				return jail.ImageConfig{}, errorAt(instruction.Line, "USER", err.Error())
			case errors.Is(err, jail.ErrUnknownUser), errors.Is(err, jail.ErrUnknownGroup):
				// Resolution happens when the build step reads the image databases.
			default:
				return jail.ImageConfig{}, errorAt(instruction.Line, "USER", err.Error())
			}
		case "SHELL":
			if len(instruction.Args) == 0 {
				return jail.ImageConfig{}, errorAt(instruction.Line, "SHELL", "requires a non-empty JSON array")
			}
			config.Shell = append([]string(nil), instruction.Args...)
		case "LABEL":
			entries, err := parseComposeAssignments(instruction)
			if err != nil {
				return jail.ImageConfig{}, err
			}
			if config.Labels == nil {
				config.Labels = make(map[string]string, len(entries))
			}
			for _, entry := range entries {
				key, value, _ := strings.Cut(entry, "=")
				config.Labels[key] = value
			}
		case "MAINTAINER":
			if len(instruction.Args) != 1 {
				return jail.ImageConfig{}, errorAt(instruction.Line, "MAINTAINER", "requires an author string")
			}
			config.Maintainer = instruction.Args[0]
		case "ENTRYPOINT":
			spec, err := composeCommandSpec(instruction)
			if err != nil {
				return jail.ImageConfig{}, err
			}
			config.Entrypoint = spec
			if !cmdInChild {
				config.Cmd = nil
			}
		case "VOLUME":
			for _, volume := range instruction.Args {
				if !containsString(config.Volumes, volume) {
					config.Volumes = append(config.Volumes, volume)
				}
			}
		case "STOPSIGNAL":
			if len(instruction.Args) != 1 || instruction.Args[0] == "" {
				return jail.ImageConfig{}, errorAt(instruction.Line, "STOPSIGNAL", "requires one normalized signal")
			}
			config.StopSignal = instruction.Args[0]
		case "HEALTHCHECK":
			switch {
			case instruction.HealthcheckCleared && instruction.Healthcheck == nil:
				config.Healthcheck = nil
				config.HealthcheckCleared = true
			case instruction.Healthcheck != nil && !instruction.HealthcheckCleared:
				health := *instruction.Healthcheck
				health.Args = append([]string(nil), instruction.Healthcheck.Args...)
				config.Healthcheck = &health
				config.HealthcheckCleared = false
			default:
				return jail.ImageConfig{}, errorAt(
					instruction.Line,
					"HEALTHCHECK",
					"requires normalized active or cleared metadata",
				)
			}
		case "CMD":
			spec, err := composeCommandSpec(instruction)
			if err != nil {
				return jail.ImageConfig{}, err
			}
			config.Cmd = spec
			cmdInChild = true
		default:
			return jail.ImageConfig{}, errorf(instruction.Line, instruction.Kind, "unknown metadata instruction")
		}
	}
	if err := config.Validate(); err != nil {
		return jail.ImageConfig{}, err
	}
	return config, nil
}

// EffectiveCommand resolves the Docker ENTRYPOINT/CMD matrix and runtime
// arguments into the argv passed to the jail adapter.
func EffectiveCommand(config jail.ImageConfig, runtimeArgs []string) ([]string, error) {
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("effective command: %w", err)
	}
	shell := append([]string(nil), config.Shell...)
	if len(shell) == 0 {
		shell = []string{"/bin/sh", "-c"}
	}
	entrypoint := config.Entrypoint
	cmd := config.Cmd

	if entrypoint != nil && entrypoint.Form == jail.CommandShell {
		return append(shell, entrypoint.Command), nil
	}
	if entrypoint != nil {
		base := append([]string(nil), entrypoint.Args...)
		if len(runtimeArgs) > 0 {
			return append(base, runtimeArgs...), nil
		}
		if cmd == nil {
			return base, nil
		}
		if cmd.Form == jail.CommandExec {
			return append(base, cmd.Args...), nil
		}
		base = append(base, shell...)
		return append(base, cmd.Command), nil
	}
	if len(runtimeArgs) > 0 {
		return append([]string(nil), runtimeArgs...), nil
	}
	if cmd == nil {
		return nil, ErrNoCommand
	}
	if cmd.Form == jail.CommandExec {
		return append([]string(nil), cmd.Args...), nil
	}
	return append(shell, cmd.Command), nil
}

func parseComposeAssignments(instruction Instruction) ([]string, error) {
	if len(instruction.Args) == 0 {
		return nil, errorf(instruction.Line, instruction.Kind, "requires at least one key/value pair")
	}
	entries := make([]string, 0, len(instruction.Args))
	for _, entry := range instruction.Args {
		key, _, found := strings.Cut(entry, "=")
		if !found || key == "" {
			return nil, errorAt(instruction.Line, instruction.Kind, "requires KEY=value pairs")
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func composeCommandSpec(instruction Instruction) (*jail.CommandSpec, error) {
	var spec jail.CommandSpec
	switch instruction.Form {
	case CommandExec:
		spec.Form = jail.CommandExec
		spec.Args = append([]string(nil), instruction.Args...)
	case CommandShell:
		spec.Form = jail.CommandShell
		spec.Command = instruction.Command
	default:
		return nil, errorAt(instruction.Line, instruction.Kind, "requires exec or shell form")
	}
	if err := jail.ValidateCommandSpec(instruction.Kind, &spec); err != nil {
		return nil, errorAt(instruction.Line, instruction.Kind, err.Error())
	}
	return &spec, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
