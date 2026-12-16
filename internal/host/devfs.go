package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// DevfsRulesPath is the file that defines devfs rulesets.
const DevfsRulesPath = "/etc/devfs.rules"

// DevfsRulesetName is the ruleset every jail references.
const DevfsRulesetName = "harry-potter"

// DefaultServiceBinary is the fixed path to service(8).
const DefaultServiceBinary = "/usr/sbin/service"

// ServiceDevfsReloader reloads devfs rules through the service command.
type ServiceDevfsReloader struct {
	runner runner.CommandRunner
	binary string
}

var _ DevfsRulesReloader = (*ServiceDevfsReloader)(nil)

// NewDevfsReloader returns a reloader that runs the fixed service binary.
func NewDevfsReloader(r runner.CommandRunner) *ServiceDevfsReloader {
	return &ServiceDevfsReloader{runner: r, binary: DefaultServiceBinary}
}

// Reload runs service devfs restart.
func (r *ServiceDevfsReloader) Reload(ctx context.Context) error {
	result, err := r.runner.Run(ctx, r.binary, "devfs", "restart")
	if err != nil {
		return fmt.Errorf("reloading devfs: %w", err)
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = strings.TrimSpace(string(result.Stdout))
		}
		return fmt.Errorf("reloading devfs: %s", message)
	}
	return nil
}

// ErrDevfsRulesetMissing reports that the named ruleset is not defined.
var ErrDevfsRulesetMissing = errors.New("devfs ruleset is not defined")

var (
	devfsRulesetPattern       = regexp.MustCompile(`(?m)^\s*\[harry-potter=[0-9]+\]\s*$`)
	devfsRulesetNumberPattern = regexp.MustCompile(`(?m)^\s*\[harry-potter=([0-9]+)\]\s*$`)
)

const devfsRulesetBlock = `[harry-potter=10]
add include $devfsrules_hide_all
add include $devfsrules_unhide_basic
add include $devfsrules_unhide_login`

// CheckDevfsRuleset verifies that /etc/devfs.rules defines the harry-potter
// ruleset. It never edits the file; a missing ruleset returns the exact lines
// to add and the next free set number is the operator's choice.
func CheckDevfsRuleset(path string) error {
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s does not exist; add a set such as:\n\n%s",
			ErrDevfsRulesetMissing, path, devfsRulesetBlock)
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	if devfsRulesetPattern.Match(contents) {
		return nil
	}
	return fmt.Errorf("%w: add a set with an unused number, for example:\n\n%s",
		ErrDevfsRulesetMissing, devfsRulesetBlock)
}

// DevfsRulesetNumber returns the numeric ruleset id of the harry-potter set
// defined in path.
func DevfsRulesetNumber(path string) (string, error) {
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %s does not exist; add a set such as:\n\n%s",
			ErrDevfsRulesetMissing, path, devfsRulesetBlock)
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	match := devfsRulesetNumberPattern.FindSubmatch(contents)
	if match == nil {
		return "", fmt.Errorf("%w: add a set with an unused number, for example:\n\n%s",
			ErrDevfsRulesetMissing, devfsRulesetBlock)
	}
	return string(match[1]), nil
}

var devfsHeaderPattern = regexp.MustCompile(`^\s*\[([^\]\s=]+)\s*=\s*([0-9]+)\]\s*$`)

func parseDevfsHeader(line string) (string, int, bool) {
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return "", 0, false
	}
	match := devfsHeaderPattern.FindStringSubmatch(line)
	if match == nil {
		return "", 0, false
	}
	number, err := strconv.Atoi(match[2])
	if err != nil || number < 1 {
		return "", 0, false
	}
	return match[1], number, true
}
