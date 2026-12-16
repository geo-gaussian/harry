package lifecycle

import (
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

type runRuntime struct {
	command     []string
	launch      jail.LaunchOptions
	startScript []byte
}

// resolveRunRuntime validates the runtime mode and resolves the effective
// command and metadata before any host resource is created.
func resolveRunRuntime(mode jail.RuntimeMode, options RunOptions, image jail.Image) (runRuntime, error) {
	switch mode {
	case jail.RuntimeEntryPoint:
		return resolveEntryPointRuntime(options, image)
	case jail.RuntimeRunControl:
		if len(options.Command) != 0 {
			return runRuntime{}, fmt.Errorf("%w: run-control does not accept a command", ErrInvalidOptions)
		}
		return runRuntime{}, nil
	default:
		return runRuntime{}, fmt.Errorf("%w: unknown runtime mode %q", ErrInvalidOptions, mode)
	}
}

func resolveEntryPointRuntime(options RunOptions, image jail.Image) (runRuntime, error) {
	command := append([]string(nil), options.Command...)
	launch := jail.LaunchOptions{}
	if image.Kind == jail.ImageBuilt {
		effective, err := jailfile.EffectiveCommand(image.Config, options.Command)
		if err != nil {
			return runRuntime{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
		}
		command = effective
		config := image.Config.Clone()
		if config.User != "" && (config.UserID == nil || config.GroupID == nil) {
			return runRuntime{}, fmt.Errorf("%w: image user %q has no resolved IDs", ErrInvalidOptions, config.User)
		}
		launch = jail.LaunchOptions{
			Env:     config.Env,
			WorkDir: config.WorkDir,
			UserID:  config.UserID,
			GroupID: config.GroupID,
		}
	} else if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	if options.Attach {
		if _, err := jail.WrapCommand(command, launch); err != nil {
			return runRuntime{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
		}
		return runRuntime{command: command, launch: launch, startScript: jail.RenderAttachedScript()}, nil
	}
	startScript, err := jail.RenderStartScriptWith(command, launch)
	if err != nil {
		return runRuntime{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	return runRuntime{command: command, launch: launch, startScript: startScript}, nil
}

func applyImageMetadata(record *jail.Jail, image jail.Image) {
	if image.Kind != jail.ImageBuilt {
		return
	}
	config := image.Config.Clone()
	record.User = config.User
	record.WorkDir = config.WorkDir
	record.Env = config.Env
	record.Labels = config.Labels
}

func (plan runPlan) jailParams(mountpoint string) jail.Params {
	return jail.Params{
		ID:           plan.record.ID,
		Name:         plan.record.Name,
		Path:         mountpoint,
		Hostname:     plan.record.Hostname,
		IP4Addr:      plan.record.Address,
		DevfsRuleset: plan.devfsRuleset,
		RuntimeMode:  plan.record.RuntimeMode,
		Command:      plan.record.Command,
		Env:          plan.launch.Env,
		WorkDir:      plan.launch.WorkDir,
		UserID:       plan.launch.UserID,
		GroupID:      plan.launch.GroupID,
		Allow:        plan.allow,
		ConfigPath:   plan.record.ConfigPath,
	}
}

func (plan runPlan) attachCommand(command []string) ([]string, error) {
	wrapped, err := jail.WrapCommand(command, plan.launch)
	if err != nil {
		return nil, fmt.Errorf("wrapping the attached command: %w", err)
	}
	return wrapped, nil
}
