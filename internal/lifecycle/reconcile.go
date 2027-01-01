package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// Reconciler corrects durable jail records against jls and zfs list.
type Reconciler struct {
	jails            jail.Manager
	datasets         zfs.Manager
	store            state.Store
	redirects        redirectPruner
	readFile         func(string) ([]byte, error)
	readDir          func(string) ([]os.DirEntry, error)
	removeFile       func(string) error
	now              func() time.Time
	sleep            func(time.Duration)
	attempts         int
	delay            time.Duration
	maxDelay         time.Duration
	buildDatasetRoot string
	buildDataDir     string
	buildInterface   string
	buildSubnet      string
	buildAddresses   buildAddressRemover
}

// redirectPruner flushes pf sub-anchors for jails that no longer run.
type redirectPruner interface {
	PruneRedirects(ctx context.Context, keep map[string]bool) error
}

// NewReconciler returns a reconciler over the jail and dataset adapters.
func NewReconciler(jails jail.Manager, datasets zfs.Manager, store state.Store) *Reconciler {
	return &Reconciler{
		jails:      jails,
		datasets:   datasets,
		store:      store,
		readFile:   os.ReadFile,
		readDir:    os.ReadDir,
		removeFile: os.Remove,
		now:        time.Now,
		sleep:      time.Sleep,
		attempts:   5,
		delay:      100 * time.Millisecond,
		maxDelay:   2 * time.Second,
	}
}

// WithRedirects returns the reconciler configured to prune stale pf anchors.
func (r *Reconciler) WithRedirects(redirects redirectPruner) *Reconciler {
	r.redirects = redirects
	return r
}

// Reconcile loads state, compares every record with the host and records each
// correction in the event log. Records are never deleted silently.
func (r *Reconciler) Reconcile(ctx context.Context) ([]jail.Jail, error) {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return nil, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	if err := state.MigrateJailsSchema(ctx, r.store); err != nil {
		return nil, fmt.Errorf("migrating jail state schema: %w", err)
	}
	if err := state.MigrateImagesSchema(ctx, r.store); err != nil {
		return nil, fmt.Errorf("migrating image state schema: %w", err)
	}
	if err := state.MigrateImages(ctx, r.store, r.datasets, encode.Version, encode.Encode); err != nil {
		return nil, fmt.Errorf("migrating image encodings: %w", err)
	}

	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}

	runtimes, err := r.jails.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing jails: %w", err)
	}

	datasets, err := r.datasets.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing datasets: %w", err)
	}
	present := make(map[string]bool, len(datasets))
	for _, dataset := range datasets {
		present[dataset] = true
	}

	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading allocations: %w", err)
	}

	jailsChanged := false
	events := make([]state.Event, 0)
	buildEvents, err := r.reconcileBuilds(ctx, runtimes, datasets)
	if err != nil {
		return nil, err
	}
	events = append(events, buildEvents...)
	for i := range records.Jails {
		record := &records.Jails[i]
		runtime, jailPresent := matchRuntime(*record, runtimes)
		next, changedState := state.Classify(record.State, jailPresent, present[record.Dataset])
		if record.State == jail.StateRunning && record.RuntimeMode == jail.RuntimeEntryPoint {
			code, err := r.exitCode(ctx, *record)
			if err != nil {
				return nil, err
			}
			if code != nil {
				// The persisted jail has no entry-point process left. Only
				// remove it when the captured runtime identity still matches;
				// VNET memberships must survive until explicit removal.
				if jailPresent && record.JID != 0 && runtime.JID == record.JID &&
					record.NetworkMode != jail.NetworkModeVNET {
					_ = r.jails.Remove(ctx, record.Name)
				}
				next = jail.StateExited
				record.ExitCode = code
				changedState = true
			}
		}
		previous := record.State
		clearedApplied := next != jail.StateRunning && next != jail.StatePaused &&
			record.AppliedResources != (jail.ResourceConfig{})
		if clearedApplied {
			record.AppliedResources = jail.ResourceConfig{}
		}
		if !changedState && !clearedApplied {
			continue
		}
		if changedState {
			if next != jail.StateRunning && next != jail.StatePaused {
				unmountDatasetDevfs(ctx, r.jails, r.datasets, record.Dataset)
			}
			record.State = next
			switch next {
			case jail.StateRunning:
				record.JID = runtime.JID
				record.ExitCode = nil
				record.FinishedAt = nil
				if record.StartedAt == nil {
					started := r.now().UTC()
					record.StartedAt = &started
				}
			case jail.StateExited:
				record.JID = 0
				if record.FinishedAt == nil {
					finished := r.now().UTC()
					record.FinishedAt = &finished
				}
			case jail.StateStopped, jail.StateError:
				record.JID = 0
				record.ExitCode = nil
				if record.FinishedAt == nil {
					finished := r.now().UTC()
					record.FinishedAt = &finished
				}
			case jail.StatePartial:
				record.JID = 0
			}
		}

		detail := map[string]any{"from": string(previous), "to": string(next)}
		if clearedApplied {
			detail["applied_resources"] = "cleared"
		}
		events = append(events, state.Event{
			Action:  "jail.reconcile",
			Subject: record.ID,
			Outcome: state.OutcomeWarning,
			Detail:  detail,
		})
		jailsChanged = true
	}

	known := make(map[string]bool, len(records.Jails))
	for _, record := range records.Jails {
		known[record.ID] = true
	}
	orphanAddresses := 0
	addresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if known[allocation.JailID] {
			addresses = append(addresses, allocation)
			continue
		}
		orphanAddresses++
	}
	ports.Addresses = addresses
	orphanPorts := 0
	allocations := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if known[allocation.JailID] {
			allocations = append(allocations, allocation)
			continue
		}
		orphanPorts++
	}
	ports.Ports = allocations
	portsChanged := orphanAddresses > 0 || orphanPorts > 0
	if portsChanged {
		events = append(events, state.Event{
			Action:  "state.reconcile",
			Subject: "ports.json",
			Outcome: state.OutcomeWarning,
			Detail: map[string]any{
				"orphaned_addresses": orphanAddresses,
				"orphaned_ports":     orphanPorts,
			},
		})
	}

	if jailsChanged {
		if err := r.store.SaveJails(ctx, records); err != nil {
			return nil, fmt.Errorf("saving reconciled jails: %w", err)
		}
	}
	if portsChanged {
		if err := r.store.SavePorts(ctx, ports); err != nil {
			return nil, fmt.Errorf("saving reconciled allocations: %w", err)
		}
	}
	for _, event := range events {
		if err := r.store.AppendEvent(ctx, event); err != nil {
			return nil, fmt.Errorf("recording reconciliation for %s: %w", event.Subject, err)
		}
	}
	if r.redirects != nil {
		if err := r.redirects.PruneRedirects(ctx, runningIDs(records.Jails)); err != nil {
			return nil, fmt.Errorf("pruning pf rules: %w", err)
		}
	}
	return records.Jails, nil
}

func runningIDs(records []jail.Jail) map[string]bool {
	keep := make(map[string]bool, len(records))
	for _, record := range records {
		if record.State == jail.StateRunning {
			keep[record.ID] = true
		}
	}
	return keep
}

// exitCode reads the entry-point exit status left in the jail dataset. A
// missing or malformed file means the jail did not report a normal exit.
func (r *Reconciler) exitCode(ctx context.Context, record jail.Jail) (*int, error) {
	if record.RuntimeMode != jail.RuntimeEntryPoint || record.Dataset == "" {
		return nil, nil
	}
	mountpoint, err := r.datasets.GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		return nil, fmt.Errorf("reading the mountpoint of %s: %w", record.Dataset, err)
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" || !filepath.IsAbs(mountpoint) {
		return nil, nil
	}
	data, err := r.readFile(filepath.Join(mountpoint, strings.TrimPrefix(jail.DefaultExitFile, "/")))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the exit status for %s: %w", record.ID, err)
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || code < 0 || code > 255 {
		return nil, nil
	}
	return &code, nil
}

// matchRuntime finds the running jail for record by name and, when both sides
// know it, JID. The dataset path is never an identity key.
func matchRuntime(record jail.Jail, runtimes []jail.Runtime) (jail.Runtime, bool) {
	for _, runtime := range runtimes {
		if runtime.Name != record.Name {
			continue
		}
		if record.JID != 0 && runtime.JID != 0 && record.JID != runtime.JID {
			continue
		}
		return runtime, true
	}
	return jail.Runtime{}, false
}
