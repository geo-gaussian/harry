package jail

import (
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalidImageConfig reports image metadata that cannot be validated safely.
var ErrInvalidImageConfig = errors.New("invalid image config")

var (
	configEnvKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	configLabelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// Clone returns a deep copy of config so callers never share mutable metadata.
func (c ImageConfig) Clone() ImageConfig {
	out := c
	out.Env = cloneMap(c.Env)
	out.Labels = cloneMap(c.Labels)
	out.Expose = append([]string(nil), c.Expose...)
	out.Shell = append([]string(nil), c.Shell...)
	out.Entrypoint = cloneCommandSpec(c.Entrypoint)
	out.Cmd = cloneCommandSpec(c.Cmd)
	out.UserID = cloneInt(c.UserID)
	out.GroupID = cloneInt(c.GroupID)
	return out
}

// Validate checks the metadata invariants shared by state, build and run.
func (c ImageConfig) Validate() error {
	for key, value := range c.Env {
		if !configEnvKeyPattern.MatchString(key) {
			return fmt.Errorf("%w: invalid environment variable name %q", ErrInvalidImageConfig, key)
		}
		if !validMetadataText(value) {
			return fmt.Errorf("%w: environment variable %q contains control characters", ErrInvalidImageConfig, key)
		}
	}
	for _, entry := range c.Expose {
		if err := validateExpose(entry); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
		}
	}
	if c.WorkDir != "" {
		if !path.IsAbs(c.WorkDir) || path.Clean(c.WorkDir) != c.WorkDir || !validMetadataText(c.WorkDir) {
			return fmt.Errorf("%w: workdir %q must be an absolute clean path", ErrInvalidImageConfig, c.WorkDir)
		}
	}
	if c.User != "" {
		if err := ValidateUserSpec(c.User); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
		}
	}
	if (c.UserID == nil) != (c.GroupID == nil) {
		return fmt.Errorf("%w: user_id and group_id must be set together", ErrInvalidImageConfig)
	}
	if c.UserID != nil {
		if err := validateResolvedID("user_id", *c.UserID); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
		}
		if err := validateResolvedID("group_id", *c.GroupID); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
		}
	}
	if len(c.Shell) > 0 {
		if !validCommandArgs(c.Shell) {
			return fmt.Errorf("%w: shell must be a non-empty array of safe strings", ErrInvalidImageConfig)
		}
	}
	if err := ValidateCommandSpec("entrypoint", c.Entrypoint); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
	}
	if err := ValidateCommandSpec("cmd", c.Cmd); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidImageConfig, err)
	}
	for key, value := range c.Labels {
		if !configLabelKeyPattern.MatchString(key) {
			return fmt.Errorf("%w: invalid label key %q", ErrInvalidImageConfig, key)
		}
		if !validMetadataText(value) {
			return fmt.Errorf("%w: label %q contains control characters", ErrInvalidImageConfig, key)
		}
	}
	if !validMetadataText(c.Maintainer) {
		return fmt.Errorf("%w: maintainer contains control characters", ErrInvalidImageConfig)
	}
	return nil
}

// ValidateCommandSpec checks one exec or shell CommandSpec.
func ValidateCommandSpec(kind string, spec *CommandSpec) error {
	if spec == nil {
		return nil
	}
	switch spec.Form {
	case CommandExec:
		if len(spec.Args) == 0 || !validCommandArgs(spec.Args) {
			return fmt.Errorf("%s exec form requires non-empty safe arguments", kind)
		}
		if spec.Command != "" {
			return fmt.Errorf("%s exec form cannot also carry a shell command", kind)
		}
	case CommandShell:
		if strings.TrimSpace(spec.Command) == "" || !validMetadataText(spec.Command) {
			return fmt.Errorf("%s shell form requires a non-empty safe command", kind)
		}
		if len(spec.Args) != 0 {
			return fmt.Errorf("%s shell form cannot also carry exec arguments", kind)
		}
	default:
		return fmt.Errorf("%s has unknown form %q", kind, spec.Form)
	}
	return nil
}

// ApplyDefaults fills Phase 2 defaults on a migrated image record in memory.
// Legacy pulled records become kind pulled and keep their labels in config.
func (image *Image) ApplyDefaults() {
	if image.Kind == "" {
		image.Kind = ImagePulled
	}
	if len(image.Config.Labels) == 0 && len(image.Labels) > 0 {
		image.Config.Labels = cloneMap(image.Labels)
	}
}

func validateResolvedID(field string, value int) error {
	if value < 0 || int64(value) > math.MaxUint32 {
		return fmt.Errorf("%s %d is outside the valid range", field, value)
	}
	return nil
}

func validateExpose(entry string) error {
	parts := strings.Split(entry, "/")
	if len(parts) != 2 || (parts[1] != "tcp" && parts[1] != "udp") {
		return fmt.Errorf("expose entry %q must be port[/tcp|udp]", entry)
	}
	port, err := strconv.Atoi(parts[0])
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("expose port %q is outside 1..65535", parts[0])
	}
	if strconv.Itoa(port) != parts[0] {
		return fmt.Errorf("expose port %q must be canonical", parts[0])
	}
	return nil
}

func validCommandArgs(args []string) bool {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return false
	}
	for _, arg := range args {
		if !validMetadataText(arg) {
			return false
		}
	}
	return true
}

func validMetadataText(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

func cloneMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func cloneCommandSpec(spec *CommandSpec) *CommandSpec {
	if spec == nil {
		return nil
	}
	return &CommandSpec{
		Form:    spec.Form,
		Args:    append([]string(nil), spec.Args...),
		Command: spec.Command,
	}
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}
