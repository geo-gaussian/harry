package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

func (r *Runner) start(ctx context.Context, plan runPlan) (jail.Jail, error) {
	record := plan.record
	snapshot := plan.image.Dataset + "@" + plan.image.Snapshot

	if err := r.addresses.AddAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, false, false, false,
			fmt.Errorf("adding %s to %s: %w", plan.addressCIDR, plan.interfaceName, err))
	}
	if err := r.datasets.Clone(ctx, snapshot, record.Dataset); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, false, false,
			fmt.Errorf("cloning %s: %w", snapshot, err))
	}
	if err := r.checkMounted(ctx, record.Dataset); err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false, err)
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err))
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("dataset %s has an unusable mountpoint %q", record.Dataset, mountpoint))
	}
	plan.mountpoint = mountpoint
	if len(plan.startScript) > 0 {
		path := filepath.Join(mountpoint, strings.TrimPrefix(jail.DefaultStartScript, "/"))
		if err := r.writeFile(path, plan.startScript, 0o700); err != nil {
			return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
				fmt.Errorf("writing the start script: %w", err))
		}
	}

	params := plan.jailParams(mountpoint)
	jid, err := r.jails.Start(ctx, params)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, false,
			fmt.Errorf("starting jail %s: %w", record.Name, err))
	}

	running, err := r.markRunning(ctx, record.ID, jid)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, true, err)
	}
	if len(plan.redirects) > 0 {
		if _, err := r.redirects.ApplyRedirects(ctx, record.ID, plan.redirects); err != nil {
			return jail.Jail{}, r.rollback(ctx, plan, true, true, true,
				fmt.Errorf("publishing ports: %w", err))
		}
	}
	if plan.attach {
		return r.attach(ctx, plan, running)
	}
	return running, nil
}

func (r *Runner) attach(ctx context.Context, plan runPlan, running jail.Jail) (jail.Jail, error) {
	stop := holdInterrupts()
	defer stop()
	execCommand, err := plan.attachCommand(running.Command)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, true, err)
	}
	result, err := r.jails.Exec(ctx, running.Name, execCommand, true)
	if err != nil {
		return jail.Jail{}, r.rollback(ctx, plan, true, true, true,
			fmt.Errorf("running the command: %w", err))
	}

	var failures []error
	if err := r.writeExitStatus(plan, result.ExitCode); err != nil {
		failures = append(failures, err)
	}
	_, removeErr := r.removeAttachedJail(ctx, running)
	if removeErr != nil {
		failures = append(failures, removeErr)
		return jail.Jail{}, errors.Join(failures...)
	}
	if r.release != nil {
		if err := r.release.Release(ctx, running); err != nil {
			failures = append(failures, fmt.Errorf("releasing network resources: %w", err))
		}
	}
	record, markErr := r.markExited(ctx, running, result.ExitCode)
	if markErr != nil {
		failures = append(failures, markErr)
	}
	if len(failures) > 0 {
		return jail.Jail{}, errors.Join(failures...)
	}
	return record, nil
}

func (r *Runner) writeExitStatus(plan runPlan, code int) error {
	if plan.mountpoint == "" {
		return fmt.Errorf("recording the exit status: no mountpoint")
	}
	path := filepath.Join(plan.mountpoint, strings.TrimPrefix(jail.DefaultExitFile, "/"))
	if err := r.writeFile(path, []byte(strconv.Itoa(code)+"\n"), 0o600); err != nil {
		return fmt.Errorf("recording the exit status: %w", err)
	}
	return nil
}

// removeAttachedJail removes the original jail only when the captured runtime
// JID and the running state record still match. A replacement with the same
// name is left alone, and an already-absent original counts as cleaned up.
func (r *Runner) removeAttachedJail(ctx context.Context, target jail.Jail) (bool, error) {
	runtimes, err := r.jails.List(ctx)
	if err != nil {
		return false, fmt.Errorf("listing jails before cleanup: %w", err)
	}
	if !hasRuntimeJID(runtimes, target.Name, target.JID) {
		return false, nil
	}
	matches, err := r.attachedRecordMatches(ctx, target)
	if err != nil {
		return false, err
	}
	if !matches {
		return false, nil
	}
	if err := r.jails.Remove(ctx, target.Name); err != nil {
		return false, fmt.Errorf("stopping the jail after the command: %w", err)
	}
	return true, nil
}

func (r *Runner) attachedRecordMatches(ctx context.Context, target jail.Jail) (bool, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return false, fmt.Errorf("locking state before cleanup: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return false, fmt.Errorf("loading jails before cleanup: %w", err)
	}
	for _, record := range records.Jails {
		if record.ID == target.ID {
			return record.Name == target.Name &&
				record.JID == target.JID &&
				record.State == jail.StateRunning, nil
		}
	}
	return false, nil
}

func hasRuntimeJID(runtimes []jail.Runtime, name string, jid int) bool {
	for _, runtime := range runtimes {
		if runtime.Name == name && runtime.JID == jid {
			return true
		}
	}
	return false
}

func (r *Runner) markExited(ctx context.Context, target jail.Jail, code int) (jail.Jail, error) {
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
		record.State = jail.StateExited
		record.JID = 0
		record.ExitCode = &code
		finished := r.now().UTC()
		record.FinishedAt = &finished
		if err := r.store.SaveJails(ctx, records); err != nil {
			return jail.Jail{}, fmt.Errorf("saving exited jail: %w", err)
		}
		outcome := state.OutcomeSuccess
		if code != 0 {
			outcome = state.OutcomeWarning
		}
		if err := r.store.AppendEvent(ctx, state.Event{
			Action:  "jail.exit",
			Subject: record.ID,
			Outcome: outcome,
			Detail:  map[string]any{"exit_code": code},
		}); err != nil {
			return jail.Jail{}, fmt.Errorf("recording exit for %s: %w", record.ID, err)
		}
		return *record, nil
	}
	return jail.Jail{}, fmt.Errorf("%w: %s", ErrJailNotFound, target.ID)
}

func (r *Runner) checkMounted(ctx context.Context, dataset string) error {
	mounted, err := r.datasets.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		return fmt.Errorf("checking whether %s is mounted: %w", dataset, err)
	}
	if mounted != "yes" {
		return fmt.Errorf("dataset %s is not mounted", dataset)
	}
	return nil
}

func (r *Runner) markRunning(ctx context.Context, id string, jid int) (jail.Jail, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return jail.Jail{}, fmt.Errorf("loading jails: %w", err)
	}
	for i := range jails.Jails {
		if jails.Jails[i].ID != id {
			continue
		}
		started := r.now().UTC()
		jails.Jails[i].State = jail.StateRunning
		jails.Jails[i].JID = jid
		jails.Jails[i].StartedAt = &started
		if err := r.store.SaveJails(ctx, jails); err != nil {
			return jail.Jail{}, fmt.Errorf("marking jail %s running: %w", id, err)
		}
		return jails.Jails[i], nil
	}
	return jail.Jail{}, fmt.Errorf("jail %s disappeared from state", id)
}

func (r *Runner) rollback(ctx context.Context, plan runPlan, aliasAdded, cloned, started bool, cause error) error {
	record := plan.record
	failures := []error{cause}
	if started {
		if err := r.jails.Remove(ctx, record.Name); err != nil {
			failures = append(failures, fmt.Errorf("removing jail %s: %w", record.Name, err))
		}
	}
	if len(plan.redirects) > 0 && r.redirects != nil {
		if err := r.redirects.RemoveRedirects(ctx, record.ID); err != nil {
			failures = append(failures, fmt.Errorf("removing pf rules for %s: %w", record.ID, err))
		}
	}
	if cloned {
		if runtimes, err := r.jails.List(ctx); err != nil {
			failures = append(failures, fmt.Errorf("listing jails for rollback: %w", err))
		} else if hasRuntime(runtimes, record.Name) {
			if err := r.jails.Remove(ctx, record.Name); err != nil {
				failures = append(failures, fmt.Errorf("removing jail %s: %w", record.Name, err))
			}
		}
		if mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint"); err == nil && usableMountpoint(mountpoint) {
			_ = r.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
		}
		if err := r.datasets.Destroy(ctx, record.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			failures = append(failures, fmt.Errorf("destroying clone %s: %w", record.Dataset, err))
		}
	}
	if aliasAdded {
		if err := r.addresses.RemoveAddress(ctx, plan.interfaceName, plan.addressCIDR); err != nil {
			failures = append(failures, fmt.Errorf("removing %s from %s: %w",
				plan.addressCIDR, plan.interfaceName, err))
		}
	}
	if err := r.remove(record.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing config %s: %w", record.ConfigPath, err))
	}
	if err := r.removeState(ctx, record.ID); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (r *Runner) removeState(ctx context.Context, id string) error {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state for rollback: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails for rollback: %w", err)
	}
	keptJails := jails.Jails[:0]
	for _, record := range jails.Jails {
		if record.ID != id {
			keptJails = append(keptJails, record)
		}
	}
	jails.Jails = keptJails

	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return fmt.Errorf("loading allocations for rollback: %w", err)
	}
	keptAddresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if allocation.JailID != id {
			keptAddresses = append(keptAddresses, allocation)
		}
	}
	ports.Addresses = keptAddresses
	keptPorts := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if allocation.JailID != id {
			keptPorts = append(keptPorts, allocation)
		}
	}
	ports.Ports = keptPorts

	var failures []error
	if err := r.store.SaveJails(ctx, jails); err != nil {
		failures = append(failures, fmt.Errorf("removing the jail record: %w", err))
	}
	if err := r.store.SavePorts(ctx, ports); err != nil {
		failures = append(failures, fmt.Errorf("releasing allocations: %w", err))
	}
	return errors.Join(failures...)
}
