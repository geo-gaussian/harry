package jail

import (
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidImageConfig reports image metadata that cannot be validated safely.
var ErrInvalidImageConfig = errors.New("invalid image config")

// ErrInvalidHealthcheck reports invalid healthcheck command or timing metadata.
var ErrInvalidHealthcheck = errors.New("invalid healthcheck")

// ErrInvalidSignal reports an unknown or non-canonical POSIX signal.
var ErrInvalidSignal = errors.New("invalid signal")

var (
	configEnvKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	configLabelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// posixSignalNumbers lists the FreeBSD/POSIX signal names accepted by the
// Phase 3 signal validators. Numeric signals use the same supported numbers.
var posixSignalNumbers = map[string]int{
	"SIGHUP": 1, "SIGINT": 2, "SIGQUIT": 3, "SIGILL": 4, "SIGTRAP": 5,
	"SIGABRT": 6, "SIGIOT": 6, "SIGEMT": 7, "SIGFPE": 8, "SIGKILL": 9,
	"SIGBUS": 10, "SIGSEGV": 11, "SIGSYS": 12, "SIGPIPE": 13, "SIGALRM": 14,
	"SIGTERM": 15, "SIGURG": 16, "SIGSTOP": 17, "SIGTSTP": 18, "SIGCONT": 19,
	"SIGCHLD": 20, "SIGCLD": 20, "SIGTTIN": 21, "SIGTTOU": 22, "SIGIO": 23,
	"SIGPOLL": 23, "SIGXCPU": 24, "SIGXFSZ": 25, "SIGVTALRM": 26,
	"SIGPROF": 27, "SIGWINCH": 28, "SIGINFO": 29, "SIGUSR1": 30,
	"SIGUSR2": 31, "SIGTHR": 32,
}

// NormalizeSignal returns the canonical POSIX signal spelling: uppercase
// SIG-prefixed names or canonical positive decimal numbers.
func NormalizeSignal(value string) (string, error) {
	if value == "" || strings.TrimSpace(value) != value || !validMetadataText(value) {
		return "", fmt.Errorf("%w: %q is empty or contains whitespace or control characters", ErrInvalidSignal, value)
	}
	if value[0] >= '0' && value[0] <= '9' {
		number, err := strconv.Atoi(value)
		if err != nil || number < 1 || number > 32 || strconv.Itoa(number) != value {
			return "", fmt.Errorf("%w: signal number %q is unsupported or not canonical", ErrInvalidSignal, value)
		}
		return value, nil
	}
	name := strings.ToUpper(value)
	if !strings.HasPrefix(name, "SIG") {
		name = "SIG" + name
	}
	if _, ok := posixSignalNumbers[name]; !ok {
		return "", fmt.Errorf("%w: unknown signal %q", ErrInvalidSignal, value)
	}
	return name, nil
}

// ValidateHealthcheck checks normalized healthcheck metadata.
func ValidateHealthcheck(hc *Healthcheck) error {
	if hc == nil {
		return nil
	}
	if err := ValidateCommandSpec("healthcheck", &CommandSpec{
		Form: hc.Form, Args: hc.Args, Command: hc.Command,
	}); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidHealthcheck, err)
	}
	if err := validateHealthDuration("interval", hc.Interval, true); err != nil {
		return err
	}
	if err := validateHealthDuration("timeout", hc.Timeout, true); err != nil {
		return err
	}
	if err := validateHealthDuration("start_period", hc.StartPeriod, false); err != nil {
		return err
	}
	if hc.Retries < 0 {
		return fmt.Errorf("%w: retries %d cannot be negative", ErrInvalidHealthcheck, hc.Retries)
	}
	return nil
}

func validateHealthDuration(name, value string, positive bool) error {
	if name == "start_period" && value == "" {
		return nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("%w: %s %q is not a duration: %v", ErrInvalidHealthcheck, name, value, err)
	}
	if positive && duration <= 0 {
		return fmt.Errorf("%w: %s %q must be positive", ErrInvalidHealthcheck, name, value)
	}
	if !positive && duration < 0 {
		return fmt.Errorf("%w: %s %q cannot be negative", ErrInvalidHealthcheck, name, value)
	}
	return nil
}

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
	out.Healthcheck = cloneHealthcheck(c.Healthcheck)
	out.Volumes = append([]string(nil), c.Volumes...)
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
	if c.StopSignal != "" {
		normalized, err := NormalizeSignal(c.StopSignal)
		if err != nil {
			return fmt.Errorf("%w: stop_signal: %w", ErrInvalidImageConfig, err)
		}
		if normalized != c.StopSignal {
			return fmt.Errorf("%w: stop_signal %q must be normalized as %q", ErrInvalidImageConfig, c.StopSignal, normalized)
		}
	}
	if c.HealthcheckCleared && c.Healthcheck != nil {
		return fmt.Errorf("%w: healthcheck cannot be active and explicitly cleared", ErrInvalidImageConfig)
	}
	if err := ValidateHealthcheck(c.Healthcheck); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidImageConfig, err)
	}
	seenVolumes := make(map[string]bool, len(c.Volumes))
	for _, volume := range c.Volumes {
		if volume == "" || volume == "/" || !path.IsAbs(volume) || path.Clean(volume) != volume ||
			!validMetadataText(volume) {
			return fmt.Errorf("%w: volume path %q must be a normalized absolute non-root path", ErrInvalidImageConfig, volume)
		}
		if seenVolumes[volume] {
			return fmt.Errorf("%w: volume path %q appears more than once", ErrInvalidImageConfig, volume)
		}
		seenVolumes[volume] = true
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

func cloneHealthcheck(hc *Healthcheck) *Healthcheck {
	if hc == nil {
		return nil
	}
	out := *hc
	out.Args = append([]string(nil), hc.Args...)
	return &out
}
