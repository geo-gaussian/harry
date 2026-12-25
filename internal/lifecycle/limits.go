package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/state"
)

// ParseRestartPolicy validates and normalises a restart policy value.
func ParseRestartPolicy(value string) (jail.RestartPolicy, error) {
	switch value {
	case string(jail.RestartNo):
		return jail.RestartNo, nil
	case string(jail.RestartAlways):
		return jail.RestartAlways, nil
	case string(jail.RestartUnlessStopped):
		return jail.RestartUnlessStopped, nil
	case string(jail.RestartOnFailure):
		return jail.RestartOnFailure, nil
	}
	if rest, ok := strings.CutPrefix(value, "on-failure:"); ok && positiveDecimal(rest) {
		return jail.RestartOnFailure, nil
	}
	return "", fmt.Errorf("%w: restart policy %q must be no, always, on-failure[:retries] or unless-stopped",
		ErrInvalidOptions, value)
}

func positiveDecimal(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	return err == nil && parsed > 0
}

func hasResourceLimits(config jail.ResourceConfig) bool {
	return config != (jail.ResourceConfig{})
}

func validateResourceLimits(controller limits.Controller, spec jail.ResourceConfig) (limits.CanonicalLimits, error) {
	if !hasResourceLimits(spec) {
		return limits.CanonicalLimits{}, nil
	}
	if controller == nil {
		return limits.CanonicalLimits{}, fmt.Errorf("%w: resource limits controller is not configured", ErrInvalidOptions)
	}
	canonical, err := controller.Validate(spec)
	if err != nil {
		return limits.CanonicalLimits{}, fmt.Errorf("validating resource limits: %w", err)
	}
	return canonical, nil
}

func prepareRunLimits(controller limits.Controller, options RunOptions) (limits.CanonicalLimits, jail.RestartPolicy, error) {
	resourceLimits, err := validateResourceLimits(controller, options.Resources)
	if err != nil {
		return limits.CanonicalLimits{}, "", err
	}
	restartPolicy := jail.RestartNo
	if options.RestartPolicy != "" {
		if restartPolicy, err = ParseRestartPolicy(string(options.RestartPolicy)); err != nil {
			return limits.CanonicalLimits{}, "", err
		}
	}
	return resourceLimits, restartPolicy, nil
}

func overlayResources(base, update jail.ResourceConfig) jail.ResourceConfig {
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

func (r *Runner) applyStartLimits(ctx context.Context, plan *runPlan) error {
	if !hasResourceLimits(plan.resourceLimits.ResourceConfig()) {
		return nil
	}
	if r.limits == nil {
		return fmt.Errorf("%w: resource limits controller is not configured", ErrInvalidOptions)
	}
	applied, err := r.limits.Apply(ctx, plan.record, plan.resourceLimits)
	if err != nil {
		return fmt.Errorf("applying resource limits to %s: %w", plan.record.Name, err)
	}
	plan.record.AppliedResources = applied.ResourceConfig()
	plan.limitsApplied = true
	return nil
}

func (r *Runner) finishRunStart(ctx context.Context, plan *runPlan, jid int) (jail.Jail, error) {
	if err := r.applyStartLimits(ctx, plan); err != nil {
		return jail.Jail{}, errors.Join(r.rollback(ctx, *plan, true, true, true, err),
			r.recordLimitFailure(ctx, plan.record.ID, "apply"))
	}
	running, err := r.markRunning(ctx, plan.record.ID, jid, plan.record.AppliedResources, "jail.create", "jail.start")
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, *plan, true, true, true, err)
	}
	return running, nil
}

func (r *Runner) finishStart(ctx context.Context, plan *runPlan, jid int, actions []string) (jail.Jail, error) {
	if err := r.applyStartLimits(ctx, plan); err != nil {
		return jail.Jail{}, errors.Join(r.rollbackStart(ctx, *plan, true, true, err),
			r.recordLimitFailure(ctx, plan.record.ID, "apply"))
	}
	running, err := r.markRunning(ctx, plan.record.ID, jid, plan.record.AppliedResources, actions...)
	if err != nil {
		return jail.Jail{}, r.rollbackStart(ctx, *plan, true, true, err)
	}
	return running, nil
}

func (r *Runner) clearRollbackLimits(ctx context.Context, plan runPlan, failures []error) []error {
	if !plan.limitsApplied || r.limits == nil {
		return failures
	}
	if err := r.limits.Clear(ctx, plan.record); err != nil {
		return append(failures, fmt.Errorf("clearing resource limits for %s: %w", plan.record.Name, err))
	}
	return failures
}

func (r *Runner) recordLimitFailure(ctx context.Context, id, operation string) error {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state to record limit failure: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	if err := r.store.AppendEvent(ctx, state.Event{
		Action:  "jail.limit",
		Subject: id,
		Outcome: state.OutcomeFailure,
		Detail:  state.SafeDetail(map[string]any{"operation": operation}),
	}); err != nil {
		return fmt.Errorf("recording limit failure for %s: %w", id, err)
	}
	return nil
}
