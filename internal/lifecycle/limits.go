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

// UpdateOptions describes resource-limit and restart changes for update.
type UpdateOptions struct {
	Resources     jail.ResourceConfig
	RestartPolicy jail.RestartPolicy
}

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

func prepareRunLimits(
	controller limits.Controller,
	options RunOptions,
) (limits.CanonicalLimits, jail.RestartPolicy, error) {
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
		return jail.Jail{}, errors.Join(r.rollback(ctx, *plan, !plan.vnet, true, true, err),
			r.recordLimitFailure(ctx, plan.record.ID, "apply"))
	}
	running, err := r.markRunning(ctx, plan.record.ID, jid, plan.record.AppliedResources, "jail.create", "jail.start")
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, *plan, !plan.vnet, true, true, err)
	}
	return running, nil
}

func (r *Runner) finishStart(ctx context.Context, plan *runPlan, jid int, actions []string) (jail.Jail, error) {
	if err := r.applyStartLimits(ctx, plan); err != nil {
		return jail.Jail{}, errors.Join(r.rollbackStart(ctx, *plan, !plan.vnet, true, err),
			r.recordLimitFailure(ctx, plan.record.ID, "apply"))
	}
	running, err := r.markRunning(ctx, plan.record.ID, jid, plan.record.AppliedResources, actions...)
	if err != nil {
		return jail.Jail{}, r.rollbackStart(ctx, *plan, !plan.vnet, true, err)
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

// Update validates and applies resource limits and restart policies to jails.
func (s *LifecycleService) Update(ctx context.Context, refs []string, options UpdateOptions) ([]jail.Jail, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: update needs a jail", ErrInvalidOptions)
	}
	requestedLimits := hasResourceLimits(options.Resources)
	if !requestedLimits && options.RestartPolicy == "" {
		return nil, fmt.Errorf("%w: update needs at least one limit or --restart", ErrInvalidOptions)
	}
	validationSpec := options.Resources
	if validationSpec.Memory == "" && validationSpec.MemorySwap != "" {
		validationSpec.Memory = "1b"
	}
	requested, err := validateResourceLimits(s.limits, validationSpec)
	if err != nil {
		return nil, err
	}
	if options.Resources.Memory == "" && options.Resources.MemorySwap != "" {
		canonical := requested.ResourceConfig()
		canonical.Memory = ""
		requested = limits.CanonicalLimits(canonical)
	}
	restart := options.RestartPolicy
	if restart != "" {
		restart, err = ParseRestartPolicy(string(restart))
		if err != nil {
			return nil, err
		}
	}
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return nil, err
	}

	type targetUpdate struct {
		ref           string
		record        jail.Jail
		desiredConfig jail.ResourceConfig
	}
	failures := make([]error, 0)
	resolved := make([]targetUpdate, 0, len(refs))
	for _, ref := range refs {
		record, err := resolveJail(records, ref)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		desired := record.Resources
		if requestedLimits {
			desired = overlayResources(record.Resources, requested.ResourceConfig())
			if _, err := validateResourceLimits(s.limits, desired); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", ref, err))
				continue
			}
			if isLiveState(record.State) {
				appliedSpec := overlayResources(record.AppliedResources, requested.ResourceConfig())
				if _, err := validateResourceLimits(s.limits, appliedSpec); err != nil {
					failures = append(failures, fmt.Errorf("%s: %w", ref, err))
					continue
				}
			}
		}
		resolved = append(resolved, targetUpdate{ref: ref, record: record, desiredConfig: desired})
	}
	if requestedLimits {
		for _, failure := range failures {
			if !isResolutionFailure(failure) {
				return nil, errors.Join(failures...)
			}
		}
	}

	updated := make([]jail.Jail, 0, len(resolved))
	for _, item := range resolved {
		record := item.record
		wantRestart := record.RestartPolicy
		if restart != "" {
			wantRestart = restart
		}
		desiredApplied := record.AppliedResources
		if requestedLimits && isLiveState(record.State) {
			applied, err := s.limits.Apply(ctx, record, requested)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", item.ref, err))
				if eventErr := s.recordUpdateEvent(ctx, record, state.OutcomeFailure, nil); eventErr != nil {
					failures = append(failures, eventErr)
				}
				continue
			}
			desiredApplied = applied.ResourceConfig()
			if err := s.saveUpdatedJail(ctx, record.ID, item.desiredConfig, desiredApplied, wantRestart,
				requestedLimits, restart != ""); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", item.ref, err))
				if rollbackErr := restoreHostLimits(ctx, s.limits, record, desiredApplied); rollbackErr != nil {
					failures = append(failures, fmt.Errorf("%s: restoring limits: %w", item.ref, rollbackErr))
				}
				if eventErr := s.recordUpdateEvent(ctx, record, state.OutcomeFailure, nil); eventErr != nil {
					failures = append(failures, eventErr)
				}
				continue
			}
			record.Resources, record.AppliedResources, record.RestartPolicy = item.desiredConfig, desiredApplied, wantRestart
			updated = append(updated, record)
			continue
		}
		if requestedLimits || !isLiveState(record.State) {
			desiredApplied = jail.ResourceConfig{}
		}
		if err := s.saveUpdatedJail(ctx, record.ID, item.desiredConfig, desiredApplied, wantRestart,
			requestedLimits, restart != ""); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", item.ref, err))
			if eventErr := s.recordUpdateEvent(ctx, record, state.OutcomeFailure, nil); eventErr != nil {
				failures = append(failures, eventErr)
			}
			continue
		}
		record.Resources, record.AppliedResources, record.RestartPolicy = item.desiredConfig, desiredApplied, wantRestart
		updated = append(updated, record)
	}
	return updated, errors.Join(failures...)
}

func isLiveState(current jail.State) bool {
	return current == jail.StateRunning || current == jail.StatePaused
}

func isResolutionFailure(err error) bool {
	return errors.Is(err, ErrJailNotFound) || errors.Is(err, ErrJailAmbiguous)
}

func (s *LifecycleService) saveUpdatedJail(ctx context.Context, id string, resources, applied jail.ResourceConfig,
	restart jail.RestartPolicy, updateResources, updateRestart bool) error {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails: %w", err)
	}
	fields := make([]string, 0, 2)
	if updateResources {
		fields = append(fields, "resources")
	}
	if updateRestart {
		fields = append(fields, "restart")
	}
	for i := range file.Jails {
		record := &file.Jails[i]
		if record.ID != id {
			continue
		}
		previous := *record
		record.Resources = resources
		record.AppliedResources = applied
		record.RestartPolicy = restart
		if err := s.store.SaveJails(ctx, file); err != nil {
			return fmt.Errorf("saving jail %s: %w", id, err)
		}
		if err := s.store.AppendEvent(ctx, state.Event{
			Action:  "jail.update",
			Subject: id,
			Outcome: state.OutcomeSuccess,
			Detail:  state.SafeDetail(map[string]any{"fields": fields}),
		}); err != nil {
			file.Jails[i] = previous
			failures := []error{fmt.Errorf("recording update for %s: %w", id, err)}
			if restoreErr := s.store.SaveJails(ctx, file); restoreErr != nil {
				failures = append(failures, fmt.Errorf("restoring jail %s: %w", id, restoreErr))
			}
			return errors.Join(failures...)
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrJailNotFound, id)
}

func (s *LifecycleService) recordUpdateEvent(
	ctx context.Context,
	target jail.Jail,
	outcome string,
	detail map[string]any,
) error {
	if detail == nil {
		detail = map[string]any{"operation": "update"}
	}
	if err := s.recordEvent(ctx, state.Event{
		Action:  "jail.update",
		Subject: target.ID,
		Outcome: outcome,
		Detail:  state.SafeDetail(detail),
	}); err != nil {
		return fmt.Errorf("%s: %w", target.Name, err)
	}
	return nil
}

func restoreHostLimits(
	ctx context.Context,
	controller limits.Controller,
	target jail.Jail,
	current jail.ResourceConfig,
) error {
	all := overlayResources(overlayResources(target.Resources, target.AppliedResources), current)
	clearTarget := jail.Jail{Name: target.Name, Resources: all, AppliedResources: all}
	failures := make([]error, 0, 2)
	if err := controller.Clear(ctx, clearTarget); err != nil {
		failures = append(failures, fmt.Errorf("clearing changed limits: %w", err))
	}
	if hasResourceLimits(target.AppliedResources) {
		previous := limits.CanonicalLimits(target.AppliedResources)
		if _, err := controller.Apply(ctx, jail.Jail{Name: target.Name}, previous); err != nil {
			failures = append(failures, fmt.Errorf("reapplying previous limits: %w", err))
		}
	}
	return errors.Join(failures...)
}
