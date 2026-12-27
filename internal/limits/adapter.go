package limits

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

const (
	// DefaultRCTLBinary is the fixed path to rctl(8).
	DefaultRCTLBinary = "/usr/bin/rctl"
	// DefaultCPUSetBinary is the fixed path to cpuset(1).
	DefaultCPUSetBinary = "/usr/bin/cpuset"
)

var (
	errAbsent            = errors.New("resource limit rule or jail is absent")
	unsupportedFragments = []string{
		"not supported", "not implemented", "unsupported", "unknown resource",
		"invalid resource", "kern.racct", "not enabled",
	}
	absentFragments = []string{
		"no matching", "no rules", "no such", "not found", "does not exist", "no jail",
	}
)

// Controller validates, applies and clears resource limits for one jail.
type Controller interface {
	Validate(spec jail.ResourceConfig) (CanonicalLimits, error)
	Apply(ctx context.Context, jail jail.Jail, spec CanonicalLimits) (AppliedLimits, error)
	Clear(ctx context.Context, jail jail.Jail) error
}

// Adapter applies limits through rctl(8) and cpuset(1).
type Adapter struct {
	runner       runner.CommandRunner
	rctlBinary   string
	cpusetBinary string
}

var _ Controller = (*Adapter)(nil)

// New returns a controller that runs the fixed host tools through r.
func New(r runner.CommandRunner) *Adapter {
	return &Adapter{runner: r, rctlBinary: DefaultRCTLBinary, cpusetBinary: DefaultCPUSetBinary}
}

// Validate validates and normalises requested limits.
func (a *Adapter) Validate(spec jail.ResourceConfig) (CanonicalLimits, error) {
	return Validate(spec)
}

// Apply validates the combined requested state and applies supplied fields.
// On failure it restores previously applied fields and joins all errors.
func (a *Adapter) Apply(ctx context.Context, target jail.Jail, spec CanonicalLimits) (AppliedLimits, error) {
	if err := validateTarget(target.Name); err != nil {
		return AppliedLimits{}, err
	}
	previous, err := Validate(target.AppliedResources)
	if err != nil {
		return AppliedLimits{}, fmt.Errorf("applied limits for jail %s: %w", target.Name, err)
	}
	combined, err := Validate(overlay(previous.ResourceConfig(), spec.ResourceConfig()))
	if err != nil {
		return AppliedLimits{}, err
	}
	changes := changesFor(spec, combined, previous)
	applied := make([]change, 0, len(changes))
	for _, item := range changes {
		var applyErr error
		if item.cpuset {
			applyErr = a.setCPUSet(ctx, target.Name, item.amount)
		} else {
			applyErr = a.applyRule(ctx, target.Name, item)
		}
		if applyErr != nil {
			failures := []error{fmt.Errorf("applying %s to jail %s: %w", item.field, target.Name, applyErr)}
			for index := len(applied) - 1; index >= 0; index-- {
				if restoreErr := a.restore(ctx, target.Name, applied[index]); restoreErr != nil {
					failures = append(failures, fmt.Errorf("restoring %s on jail %s: %w",
						applied[index].field, target.Name, restoreErr))
				}
			}
			return AppliedLimits{}, errors.Join(failures...)
		}
		applied = append(applied, item)
	}
	return AppliedLimits(combined), nil
}

// Clear removes every host limit recorded or applied for target. Missing rules
// are treated as already cleared and failures are joined.
func (a *Adapter) Clear(ctx context.Context, target jail.Jail) error {
	if err := validateTarget(target.Name); err != nil {
		return err
	}
	configured := overlay(target.Resources, target.AppliedResources)
	items := []struct {
		field, resource string
		present         bool
	}{
		{cpusField, rctlCPU, configured.CPUs != ""},
		{cpusetField, "", configured.CPUSetCPUs != ""},
		{memoryField, rctlMemory, configured.Memory != ""},
		{swapField, rctlSwap, configured.MemorySwap != ""},
		{pidsField, rctlPids, configured.PidsLimit != 0},
	}
	failures := make([]error, 0)
	for _, item := range items {
		if !item.present {
			continue
		}
		var err error
		if item.resource == "" {
			err = a.setCPUSet(ctx, target.Name, cpusetAll)
		} else {
			err = a.removeRule(ctx, target.Name, item.resource)
		}
		if err != nil && !isAbsent(err) {
			failures = append(failures, fmt.Errorf("clearing %s on jail %s: %w",
				item.field, target.Name, err))
		}
	}
	return errors.Join(failures...)
}

type change struct {
	field, resource, amount, previous string
	cpuset                            bool
}

func changesFor(spec, next, previous CanonicalLimits) []change {
	changes := make([]change, 0, 5)
	if spec.CPUs != "" {
		changes = append(changes, ruleChange(cpusField, rctlCPU, percentAmount(next.CPUs), percentAmount(previous.CPUs)))
	}
	if spec.CPUSetCPUs != "" {
		changes = append(
			changes,
			change{field: cpusetField, amount: next.CPUSetCPUs, previous: previous.CPUSetCPUs, cpuset: true},
		)
	}
	if spec.Memory != "" {
		changes = append(
			changes,
			ruleChange(memoryField, rctlMemory, quantityAmount(next.Memory), quantityAmount(previous.Memory)),
		)
	}
	if spec.MemorySwap != "" || (spec.Memory != "" && previous.MemorySwap != "") {
		changes = append(changes, ruleChange(swapField, rctlSwap, swapAllowance(next), swapAllowance(previous)))
	}
	if spec.PidsLimit != 0 {
		changes = append(changes, ruleChange(pidsField, rctlPids, intAmount(next.PidsLimit), intAmount(previous.PidsLimit)))
	}
	return changes
}

func ruleChange(field, resource, amount, previous string) change {
	return change{field: field, resource: resource, amount: amount, previous: previous}
}

func (a *Adapter) applyRule(ctx context.Context, name string, item change) error {
	if err := a.removeRule(ctx, name, item.resource); err != nil && !isAbsent(err) {
		return fmt.Errorf("removing previous %s rule: %w", item.field, err)
	}
	if err := a.addRule(ctx, name, item.resource, item.amount); err != nil {
		if restoreErr := a.restoreRule(ctx, name, item.resource, item.previous); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restoring previous %s rule: %w", item.field, restoreErr))
		}
		return err
	}
	return nil
}

func (a *Adapter) restore(ctx context.Context, name string, item change) error {
	if item.cpuset {
		value := item.previous
		if value == "" {
			value = cpusetAll
		}
		return a.setCPUSet(ctx, name, value)
	}
	return a.restoreRule(ctx, name, item.resource, item.previous)
}

func (a *Adapter) restoreRule(ctx context.Context, name, resource, amount string) error {
	if err := a.removeRule(ctx, name, resource); err != nil && !isAbsent(err) {
		return err
	}
	if amount == "" {
		return nil
	}
	return a.addRule(ctx, name, resource, amount)
}

func (a *Adapter) removeRule(ctx context.Context, name, resource string) error {
	_, err := a.run(ctx, a.rctlBinary, "-r", ruleFilter(name, resource))
	return err
}

func (a *Adapter) addRule(ctx context.Context, name, resource, amount string) error {
	_, err := a.run(ctx, a.rctlBinary, "-a", ruleFilter(name, resource)+":"+rctlDeny+"="+amount)
	return err
}

func (a *Adapter) setCPUSet(ctx context.Context, name, value string) error {
	_, err := a.run(ctx, a.cpusetBinary, "-j", name, "-l", value)
	return err
}

func (a *Adapter) run(ctx context.Context, binary string, args ...string) (runner.Result, error) {
	result, err := a.runner.Run(ctx, binary, args...)
	if err != nil {
		return result, fmt.Errorf("running %s %s: %w", binary, strings.Join(args, " "), err)
	}
	if result.ExitCode != 0 {
		return result, commandFailure(binary, args, result.Stderr)
	}
	return result, nil
}

func commandFailure(command string, args []string, stderr []byte) error {
	text := strings.TrimSpace(string(stderr))
	if text == "" {
		text = "command failed"
	}
	class := error(ErrControlFailed)
	lower := strings.ToLower(text)
	switch {
	case containsAny(lower, unsupportedFragments):
		class = ErrUnsupportedControl
	case containsAny(lower, absentFragments):
		class = errAbsent
	}
	return fmt.Errorf("%w: %s %s: %s", class, command, strings.Join(args, " "), text)
}

func containsAny(text string, fragments []string) bool {
	for _, fragment := range fragments {
		if strings.Contains(text, fragment) {
			return true
		}
	}
	return false
}

func isAbsent(err error) bool { return errors.Is(err, errAbsent) }

func validateTarget(name string) error {
	if name == "" || !jail.ValidName(name) {
		return fmt.Errorf("%w: %q", ErrInvalidJail, name)
	}
	return nil
}

func ruleFilter(name, resource string) string {
	return "jail:" + name + ":" + resource
}

func overlay(base, update jail.ResourceConfig) jail.ResourceConfig {
	out := base
	if update.CPUs != "" {
		out.CPUs = update.CPUs
	}
	if update.CPUSetCPUs != "" {
		out.CPUSetCPUs = update.CPUSetCPUs
	}
	if update.Memory != "" {
		out.Memory = update.Memory
	}
	if update.MemorySwap != "" {
		out.MemorySwap = update.MemorySwap
	}
	if update.PidsLimit != 0 {
		out.PidsLimit = update.PidsLimit
	}
	return out
}

func percentAmount(value string) string {
	if value == "" {
		return ""
	}
	_, percent, _ := parseCPU(value)
	return strconv.FormatInt(percent, 10)
}

func quantityAmount(value string) string {
	if value == "" {
		return ""
	}
	bytes, _, _ := parseQuantity(memoryField, value)
	return strconv.FormatInt(bytes, 10)
}

func swapAllowance(config CanonicalLimits) string {
	if config.MemorySwap == "" {
		return ""
	}
	memory, _, _ := parseQuantity(memoryField, config.Memory)
	swap, _, _ := parseQuantity(swapField, config.MemorySwap)
	return strconv.FormatInt(swap-memory, 10)
}

func intAmount(value int64) string {
	if value <= 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}
