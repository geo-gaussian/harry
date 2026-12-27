package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/state"
)

// jailRenamer is implemented by adapters that can rename a live host jail.
type jailRenamer interface {
	Rename(ctx context.Context, ref, newName string) error
}

// LifecycleService runs rename, pause, unpause, kill and wait operations.
type LifecycleService struct {
	reconciler   ReconcileService
	jails        jail.Manager
	limits       limits.Controller
	store        state.Store
	sleep        func(time.Duration)
	pollInterval time.Duration
	readFile     func(string) ([]byte, error)
	writeFile    func(string, []byte, os.FileMode) error
}

// NewLifecycle returns a lifecycle service over the reconciler, adapter and store.
func NewLifecycle(reconciler ReconcileService, jails jail.Manager, store state.Store) *LifecycleService {
	return &LifecycleService{
		reconciler:   reconciler,
		jails:        jails,
		store:        store,
		sleep:        time.Sleep,
		pollInterval: 100 * time.Millisecond,
		readFile:     os.ReadFile,
		writeFile:    os.WriteFile,
	}
}

// WithLimits configures the resource-limit controller used by update.
func (s *LifecycleService) WithLimits(controller limits.Controller) *LifecycleService {
	s.limits = controller
	return s
}

func (s *LifecycleService) recordEvent(ctx context.Context, event state.Event) error {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state to record %s: %w", event.Action, err)
	}
	defer func() {
		_ = unlock()
	}()
	if err := s.store.AppendEvent(ctx, event); err != nil {
		return fmt.Errorf("recording %s for %s: %w", event.Action, event.Subject, err)
	}
	return nil
}

// Rename changes a persisted jail's name and its live host name atomically.
func (s *LifecycleService) Rename(ctx context.Context, ref, newName string) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("%w: rename needs a jail", ErrInvalidOptions)
	}
	if !jail.ValidName(newName) {
		return fmt.Errorf("%w: name %q is not valid", ErrInvalidOptions, newName)
	}
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return err
	}
	target, err := resolveJail(records, ref)
	if err != nil {
		return err
	}
	if target.Name == newName {
		return nil
	}
	for _, record := range records {
		if record.ID != target.ID && record.Name == newName {
			return fmt.Errorf("%w: %s", ErrNameInUse, newName)
		}
	}
	runtimes, err := s.jails.List(ctx)
	if err != nil {
		return fmt.Errorf("listing jails before rename: %w", err)
	}
	for _, runtime := range runtimes {
		if runtime.Name == newName && !runtimeMatchesTarget(runtime, target) {
			return fmt.Errorf("%w: %s is running", ErrNameInUse, newName)
		}
	}
	return s.renameTarget(ctx, target, runtimes, newName)
}

func runtimeMatchesTarget(runtime jail.Runtime, target jail.Jail) bool {
	if runtime.JID != 0 && target.JID != 0 {
		return runtime.JID == target.JID
	}
	return runtime.Name == target.Name
}

func targetLive(target jail.Jail, runtimes []jail.Runtime) bool {
	if target.State == jail.StateRunning || target.State == jail.StatePaused {
		return true
	}
	for _, runtime := range runtimes {
		if runtimeMatchesTarget(runtime, target) {
			return true
		}
	}
	return false
}

func (s *LifecycleService) renameTarget(
	ctx context.Context,
	target jail.Jail,
	runtimes []jail.Runtime,
	newName string,
) error {
	configPath := target.ConfigPath
	var configOriginal []byte
	configChanged := false
	if configPath != "" {
		data, err := s.readFile(configPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("reading jail config %s: %w", configPath, err)
		}
		if err == nil {
			updated, changed := renameConfigHeader(data, target.Name, newName)
			if changed {
				if err := s.writeFile(configPath, updated, 0o600); err != nil {
					return fmt.Errorf("updating jail config %s: %w", configPath, err)
				}
				configOriginal = data
				configChanged = true
			}
		}
	}

	restoreConfig := func() error {
		if !configChanged {
			return nil
		}
		if err := s.writeFile(configPath, configOriginal, 0o600); err != nil {
			return fmt.Errorf("restoring jail config %s: %w", configPath, err)
		}
		return nil
	}

	renamer, canRename := s.jails.(jailRenamer)
	hostRenamed := false
	if targetLive(target, runtimes) {
		if !canRename {
			return errors.Join(
				fmt.Errorf("renaming jail %s: adapter cannot rename a live jail", target.Name),
				restoreConfig(),
			)
		}
		if err := renamer.Rename(ctx, target.Name, newName); err != nil {
			failure := s.recordEvent(ctx, state.Event{
				Action: "jail.rename", Subject: target.ID, Outcome: state.OutcomeFailure,
				Detail: state.SafeDetail(map[string]any{"from": target.Name, "to": newName}),
			})
			return errors.Join(fmt.Errorf("renaming jail %s: %w", target.Name, err), restoreConfig(), failure)
		}
		hostRenamed = true
	}

	if err := s.renameState(ctx, target.ID, target.Name, newName); err != nil {
		failures := []error{err}
		if hostRenamed {
			if rollbackErr := renamer.Rename(ctx, newName, target.Name); rollbackErr != nil {
				failures = append(failures, fmt.Errorf("restoring jail name %s: %w", target.Name, rollbackErr))
			}
		}
		if configErr := restoreConfig(); configErr != nil {
			failures = append(failures, configErr)
		}
		failure := s.recordEvent(ctx, state.Event{
			Action: "jail.rename", Subject: target.ID, Outcome: state.OutcomeFailure,
			Detail: state.SafeDetail(map[string]any{"from": target.Name, "to": newName}),
		})
		failures = append(failures, failure)
		return errors.Join(failures...)
	}
	return nil
}

func renameConfigHeader(data []byte, oldName, newName string) ([]byte, bool) {
	oldBlock := []byte(oldName + " {")
	newBlock := []byte(newName + " {")
	if bytes.HasPrefix(data, oldBlock) {
		out := append([]byte(nil), newBlock...)
		return append(out, data[len(oldBlock):]...), true
	}
	marker := []byte("\n" + oldName + " {")
	index := bytes.Index(data, marker)
	if index < 0 {
		return data, false
	}
	out := make([]byte, 0, len(data)+len(newName)-len(oldName))
	out = append(out, data[:index+1]...)
	out = append(out, newBlock...)
	out = append(out, data[index+1+len(oldBlock):]...)
	return out, true
}

func (s *LifecycleService) renameState(ctx context.Context, id, oldName, newName string) error {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()
	records, err := s.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails: %w", err)
	}
	for i := range records.Jails {
		record := &records.Jails[i]
		if record.ID != id {
			continue
		}
		for _, other := range records.Jails {
			if other.ID != id && other.Name == newName {
				return fmt.Errorf("%w: %s", ErrNameInUse, newName)
			}
		}
		if record.Name != oldName {
			return fmt.Errorf("%w: %s changed during rename", ErrNameInUse, record.Name)
		}
		record.Name = newName
		if err := s.store.SaveJails(ctx, records); err != nil {
			return fmt.Errorf("saving renamed jail %s: %w", id, err)
		}
		if err := s.store.AppendEvent(ctx, state.Event{
			Action: "jail.rename", Subject: id, Outcome: state.OutcomeSuccess,
			Detail: state.SafeDetail(map[string]any{"old_name": oldName, "new_name": newName}),
		}); err != nil {
			record.Name = oldName
			if restoreErr := s.store.SaveJails(ctx, records); restoreErr != nil {
				return errors.Join(
					fmt.Errorf("recording rename for %s: %w", id, err),
					fmt.Errorf("restoring name of %s: %w", id, restoreErr),
				)
			}
			return fmt.Errorf("recording rename for %s: %w", id, err)
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrJailNotFound, id)
}
