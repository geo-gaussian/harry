package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

const defaultRestartTimeout = 10 * time.Second

// Restart stops eligible jails with the effective signal and timeout, then
// starts them again from persisted configuration.
func (r *Runner) Restart(ctx context.Context, refs []string, options RestartOptions) ([]jail.Jail, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: restart needs a jail", ErrInvalidOptions)
	}
	if options.Timeout < 0 {
		return nil, fmt.Errorf("%w: restart timeout cannot be negative", ErrInvalidOptions)
	}
	explicitSignal := ""
	if options.Signal != "" {
		normalized, err := jail.NormalizeSignal(options.Signal)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid stop signal %q: %v", ErrInvalidOptions, options.Signal, err)
		}
		explicitSignal = normalized
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultRestartTimeout
	}
	restarted := make([]jail.Jail, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := r.restartRef(ctx, ref, explicitSignal, timeout)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		restarted = append(restarted, record)
	}
	return restarted, errors.Join(failures...)
}

func (r *Runner) restartRef(ctx context.Context, ref, explicitSignal string, timeout time.Duration) (jail.Jail, error) {
	records, err := r.reconcileRecords(ctx)
	if err != nil {
		return jail.Jail{}, err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return jail.Jail{}, err
	}
	if _, err := validatedCapabilities(target.Capabilities); err != nil {
		return jail.Jail{}, fmt.Errorf("jail %s: %w", target.Name, err)
	}
	switch target.State {
	case jail.StateStopped:
	case jail.StateRunning:
		recordImage, err := r.lookupRecordImage(ctx, target)
		if err != nil {
			return jail.Jail{}, err
		}
		signal, err := effectiveRestartSignal(explicitSignal, target.StopSignal, recordImage.Config.StopSignal)
		if err != nil {
			return jail.Jail{}, err
		}
		stopped, err := r.stopForRestart(ctx, target, signal, timeout)
		if err != nil {
			return jail.Jail{}, fmt.Errorf("stopping before restart: %w", err)
		}
		target = stopped
	default:
		return jail.Jail{}, fmt.Errorf("%w: %s is %s", ErrJailNotRestartable, ref, target.State)
	}
	return r.startRecord(ctx, target, false, []string{"jail.start", "jail.restart"})
}

func effectiveRestartSignal(explicit, recordSignal, imageSignal string) (string, error) {
	signal := explicit
	switch {
	case signal != "":
	case recordSignal != "":
		signal = recordSignal
	case imageSignal != "":
		signal = imageSignal
	default:
		signal = "SIGTERM"
	}
	normalized, err := jail.NormalizeSignal(signal)
	if err != nil {
		return "", fmt.Errorf("%w: invalid stop signal %q: %v", ErrInvalidOptions, signal, err)
	}
	return normalized, nil
}

func (r *Runner) stopForRestart(
	ctx context.Context,
	target jail.Jail,
	signal string,
	timeout time.Duration,
) (jail.Jail, error) {
	var stopErr error
	remaining := timeout
	if target.RuntimeMode == jail.RuntimeRunControl {
		started := r.now()
		stopErr = r.jails.Stop(ctx, target.Name, signal, timeout)
		remaining = timeout - r.now().Sub(started)
		if remaining < 0 {
			remaining = 0
		}
	} else {
		_, _ = r.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-" + signalName(signal), "-1"}, false)
	}
	gone, err := r.waitGoneForRestart(ctx, target.Name, remaining)
	if err != nil {
		return jail.Jail{}, err
	}
	forced := false
	if !gone {
		forced = true
		_, _ = r.jails.Exec(ctx, target.Name, []string{"/bin/kill", "-KILL", "-1"}, false)
		forceErr := r.jails.Stop(ctx, target.Name, "SIGKILL", timeout)
		gone, err = r.waitGoneForRestart(ctx, target.Name, timeout)
		if err != nil {
			return jail.Jail{}, err
		}
		if !gone {
			return jail.Jail{}, errors.Join(stopErr, forceErr,
				fmt.Errorf("%w: %s", ErrStopTimeout, target.Name))
		}
	}
	if target.NetworkMode == jail.NetworkModeVNET && target.RuntimeMode != jail.RuntimeRunControl {
		if err := r.jails.Stop(ctx, target.Name, signal, 0); err != nil && !errors.Is(err, jail.ErrNotFound) {
			return jail.Jail{}, fmt.Errorf("detaching networks for %s: %w", target.Name, err)
		}
	}
	unmountDatasetDevfs(ctx, r.jails, r.datasets, target.Dataset)
	if err := r.removeRestartNetwork(ctx, target); err != nil {
		return jail.Jail{}, err
	}
	return r.markRestartStopped(ctx, target, forced)
}

func (r *Runner) removeRestartNetwork(ctx context.Context, target jail.Jail) error {
	if r.redirects != nil && (target.NetworkMode != jail.NetworkModeVNET || len(target.Ports) > 0) {
		if err := r.redirects.RemoveRedirects(ctx, target.ID); err != nil {
			return fmt.Errorf("removing pf rules: %w", err)
		}
	}
	if target.NetworkMode == jail.NetworkModeVNET || target.Address == "" || r.addresses == nil {
		return nil
	}
	prefix, err := parseSubnet(r.defaults.Subnet)
	if err != nil {
		return err
	}
	cidr := target.Address + "/" + strconv.Itoa(prefix.Bits())
	if err := r.addresses.RemoveAddress(ctx, r.defaults.Interface, cidr); err != nil {
		return fmt.Errorf("removing %s from %s: %w", cidr, r.defaults.Interface, err)
	}
	return nil
}

func (r *Runner) waitGoneForRestart(ctx context.Context, name string, timeout time.Duration) (bool, error) {
	deadline := r.now().Add(timeout)
	for {
		runtimes, err := r.jails.List(ctx)
		if err != nil {
			return false, err
		}
		if !hasRuntime(runtimes, name) {
			return true, nil
		}
		if !r.now().Before(deadline) {
			return false, nil
		}
		r.sleep(r.pollInterval)
	}
}

func (r *Runner) markRestartStopped(ctx context.Context, target jail.Jail, forced bool) (jail.Jail, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	for i := range records.Jails {
		record := &records.Jails[i]
		if record.ID != target.ID {
			continue
		}
		record.State = jail.StateStopped
		record.JID = 0
		record.AppliedResources = jail.ResourceConfig{}
		finished := r.now().UTC()
		record.FinishedAt = &finished
		if err := r.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("saving stopped jail: %w", err)
		}
		outcome := state.OutcomeSuccess
		if forced {
			outcome = state.OutcomeWarning
		}
		if err := r.store.AppendEvent(ctx, state.Event{
			Action: "jail.stop", Subject: record.ID, Outcome: outcome,
			Detail: map[string]any{"forced": forced},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording stop for %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}
