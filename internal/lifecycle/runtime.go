package lifecycle

import (
	"fmt"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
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

// resolveStartRuntime reconstructs the saved runtime configuration for start.
func resolveStartRuntime(record jail.Jail, mountpoint string, attach bool,
	readFile func(string) ([]byte, error)) (runRuntime, error) {
	switch record.RuntimeMode {
	case jail.RuntimeEntryPoint:
		command := append([]string(nil), record.Command...)
		if len(command) == 0 {
			command = []string{"/bin/sh"}
		}
		launch, err := resolveRecordLaunch(record, mountpoint, readFile)
		if err != nil {
			return runRuntime{}, err
		}
		if attach {
			if _, err := jail.WrapCommand(command, launch); err != nil {
				return runRuntime{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
			}
			return runRuntime{command: command, launch: launch, startScript: jail.RenderAttachedScript()}, nil
		}
		script, err := jail.RenderStartScriptWith(command, launch)
		if err != nil {
			return runRuntime{}, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
		}
		return runRuntime{command: command, launch: launch, startScript: script}, nil
	case jail.RuntimeRunControl:
		if len(record.Command) != 0 {
			return runRuntime{}, fmt.Errorf("%w: run-control does not accept a command", ErrInvalidOptions)
		}
		return runRuntime{}, nil
	default:
		return runRuntime{}, fmt.Errorf("%w: unknown runtime mode %q", ErrInvalidOptions, record.RuntimeMode)
	}
}

func resolveRecordLaunch(record jail.Jail, mountpoint string,
	readFile func(string) ([]byte, error)) (jail.LaunchOptions, error) {
	launch := jail.LaunchOptions{Env: cloneEnv(record.Env), WorkDir: record.WorkDir}
	if record.User == "" {
		return launch, nil
	}
	passwdFile := filepath.Join(mountpoint, "etc", "passwd")
	passwd, err := readFile(passwdFile)
	if err != nil {
		return jail.LaunchOptions{}, fmt.Errorf("reading %s for %s: %w", passwdFile, record.Name, err)
	}
	groupFile := filepath.Join(mountpoint, "etc", "group")
	group, err := readFile(groupFile)
	if err != nil {
		return jail.LaunchOptions{}, fmt.Errorf("reading %s for %s: %w", groupFile, record.Name, err)
	}
	config := jail.ImageConfig{User: record.User}
	if err := jail.ResolveUserIDs(&config, passwd, group); err != nil {
		return jail.LaunchOptions{}, fmt.Errorf("%w: resolving user %q for %s: %v",
			ErrInvalidOptions, record.User, record.Name, err)
	}
	launch.UserID = config.UserID
	launch.GroupID = config.GroupID
	return launch, nil
}

func cloneEnv(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func validatedCapabilities(capabilities []jail.Capability) ([]jail.Capability, error) {
	if err := jail.ValidateCapabilities(capabilities); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidOptions, err)
	}
	if len(capabilities) == 0 {
		return nil, nil
	}
	return append([]jail.Capability(nil), capabilities...), nil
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
	record.StopSignal = config.StopSignal
}

func (plan runPlan) jailParams(mountpoint string) jail.Params {
	return jail.Params{
		ID:               plan.record.ID,
		Name:             plan.record.Name,
		Path:             mountpoint,
		Hostname:         plan.record.Hostname,
		IP4Addr:          plan.record.Address,
		NetworkMode:      plan.record.NetworkMode,
		Networks:         plan.record.Networks,
		PublishedPorts:   len(plan.record.Ports) > 0,
		PrimaryNetworkID: primaryNetworkID(plan.record),
		DevfsRuleset:     plan.devfsRuleset,
		Capabilities:     plan.record.Capabilities,
		RuntimeMode:      plan.record.RuntimeMode,
		Command:          plan.record.Command,
		Env:              plan.launch.Env,
		WorkDir:          plan.launch.WorkDir,
		UserID:           plan.launch.UserID,
		GroupID:          plan.launch.GroupID,
		Allow:            plan.allow,
		Dataset:          plan.record.Dataset,
		ConfigPath:       plan.record.ConfigPath,
		LogPath:          plan.record.LogPath,
		Attach:           plan.attach,
	}
}

func (plan runPlan) attachCommand(command []string) ([]string, error) {
	wrapped, err := jail.WrapCommand(command, plan.launch)
	if err != nil {
		return nil, fmt.Errorf("wrapping the attached command: %w", err)
	}
	return wrapped, nil
}
