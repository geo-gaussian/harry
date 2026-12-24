package jail

import (
	_ "embed"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

//go:embed templates/exec.sh.in
var execScriptTemplate string

// LaunchOptions is the runtime metadata applied to an entry-point command.
type LaunchOptions struct {
	Env     map[string]string
	WorkDir string
	UserID  *int
	GroupID *int
}

// Launch returns the launch options carried by params.
func (params Params) Launch() LaunchOptions {
	return LaunchOptions{
		Env:     cloneMap(params.Env),
		WorkDir: params.WorkDir,
		UserID:  cloneInt(params.UserID),
		GroupID: cloneInt(params.GroupID),
	}
}

// WrapCommand applies environment, working directory and resolved user IDs to
// a command without host shell interpolation. Values are passed as separate
// arguments or shell-quoted through the embedded helper template.
func WrapCommand(command []string, options LaunchOptions) ([]string, error) {
	if len(command) == 0 {
		return nil, fmt.Errorf("%w: command is empty", ErrInvalidParams)
	}
	for _, argument := range command {
		if hasControl(argument) {
			return nil, fmt.Errorf("%w: command arguments cannot contain control characters", ErrInvalidParams)
		}
	}
	if err := validateLaunchOptions(options); err != nil {
		return nil, err
	}

	uid, gid, hasIDs := resolvedLaunchIDs(options)
	workDir := options.WorkDir
	needsWorkDir := workDir != "" && workDir != "/"
	rootUser := !hasIDs || (uid == 0 && gid == 0)

	launch := append([]string(nil), command...)
	if needsWorkDir {
		launch = wrapWorkDir(workDir, launch)
	}
	if !rootUser {
		inner := launch
		chroot := []string{
			"/usr/sbin/chroot",
			"-u", strconv.Itoa(uid),
			"-g", strconv.Itoa(gid),
			"/",
		}
		launch = append(chroot, inner...)
	}
	if len(options.Env) > 0 {
		keys := make([]string, 0, len(options.Env))
		for key := range options.Env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		env := make([]string, 0, len(keys)+1)
		env = append(env, "/usr/bin/env")
		for _, key := range keys {
			env = append(env, key+"="+options.Env[key])
		}
		launch = append(env, launch...)
	}
	return launch, nil
}

// RenderStartScriptWith renders the entry-point launcher with launch metadata
// applied to command. A nil command keeps the historical /bin/sh default.
func RenderStartScriptWith(command []string, options LaunchOptions) ([]byte, error) {
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	wrapped, err := WrapCommand(command, options)
	if err != nil {
		return nil, err
	}
	inner := strings.Join(shellQuoteAll(wrapped), " ") +
		"; status=$?; echo \"$status\" > " + DefaultExitFile + "; exit \"$status\""
	script := strings.Replace(startScriptTemplate, "{{EXIT_FILE}}", DefaultExitFile, -1)
	script = strings.Replace(script, "{{COMMAND}}", shellQuote(inner), 1)
	return []byte(script), nil
}

func validateLaunchOptions(options LaunchOptions) error {
	for key, value := range options.Env {
		if !configEnvKeyPattern.MatchString(key) {
			return fmt.Errorf("%w: invalid environment variable name %q", ErrInvalidParams, key)
		}
		if !validMetadataText(value) {
			return fmt.Errorf("%w: environment variable %q contains control characters", ErrInvalidParams, key)
		}
	}
	if options.WorkDir != "" {
		if !path.IsAbs(options.WorkDir) || path.Clean(options.WorkDir) != options.WorkDir ||
			!validMetadataText(options.WorkDir) {
			return fmt.Errorf("%w: workdir %q must be an absolute clean path", ErrInvalidParams, options.WorkDir)
		}
	}
	if (options.UserID == nil) != (options.GroupID == nil) {
		return fmt.Errorf("%w: user and group IDs must be set together", ErrInvalidParams)
	}
	if options.UserID != nil {
		if err := validateResolvedID("user_id", *options.UserID); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidParams, err)
		}
		if err := validateResolvedID("group_id", *options.GroupID); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidParams, err)
		}
	}
	return nil
}

func resolvedLaunchIDs(options LaunchOptions) (int, int, bool) {
	if options.UserID == nil || options.GroupID == nil {
		return 0, 0, false
	}
	return *options.UserID, *options.GroupID, true
}

func wrapWorkDir(workDir string, command []string) []string {
	script := strings.TrimSpace(execScriptTemplate)
	wrapped := []string{"/bin/sh", "-c", script, "harry-potter", workDir}
	return append(wrapped, command...)
}
