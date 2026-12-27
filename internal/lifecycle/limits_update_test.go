package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/state"
)

func newUpdateService(records ...jail.Jail) (*LifecycleService, *fakeRunStore, *fakeLimitsController) {
	service, store, _, _ := newOpsService(records...)
	controller := &fakeLimitsController{}
	service.WithLimits(controller)
	return service, store, controller
}

func updateLiveRecord(id, name string, resources jail.ResourceConfig) jail.Jail {
	record := opsRecord(id, name, jail.StateRunning)
	record.RestartPolicy = jail.RestartNo
	record.Resources = resources
	record.AppliedResources = resources
	return record
}

func TestUpdateValidationAndOptionErrors(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
	service, store, controller := newUpdateService(record)
	ctx := context.Background()
	if _, err := service.Update(ctx, nil, UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("no refs error = %v", err)
	}
	if _, err := service.Update(ctx, []string{"web"}, UpdateOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("no options error = %v", err)
	}
	if _, err := service.Update(ctx, []string{"web"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "0"}}); !errors.Is(
		err,
		limits.ErrInvalidLimit,
	) {
		t.Errorf("invalid limit error = %v", err)
	}
	if _, err := service.Update(ctx, []string{"web"}, UpdateOptions{RestartPolicy: "bad"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("invalid restart error = %v", err)
	}
	service.limits = nil
	if _, err := service.Update(ctx, []string{"web"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("missing controller error = %v", err)
	}
	service.limits = controller
	boom := errors.New("reconcile")
	service.reconciler = &opsReconciler{err: boom}
	if _, err := service.Update(ctx, []string{"web"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(
		err,
		boom,
	) {
		t.Errorf("reconcile error = %v", err)
	}
	if store.jailsSaves != 0 || controller.applied != nil || len(store.events) != 0 {
		t.Errorf("validation mutated: saves=%d applied=%+v events=%+v", store.jailsSaves, controller.applied, store.events)
	}
}

func TestUpdateValidationFailureAbortsAllTargets(t *testing.T) {
	one := updateLiveRecord("aaaaaaaaaa", "one", jail.ResourceConfig{Memory: "256m"})
	two := updateLiveRecord("bbbbbbbbbb", "two", jail.ResourceConfig{Memory: "2g"})
	service, store, controller := newUpdateService(one, two)
	updated, err := service.Update(context.Background(), []string{"one", "two"},
		UpdateOptions{Resources: jail.ResourceConfig{MemorySwap: "1g"}})
	if !errors.Is(err, limits.ErrInvalidLimit) || len(updated) != 0 {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	if len(controller.applied) != 0 || store.jailsSaves != 0 || len(store.events) != 0 {
		t.Errorf(
			"invalid target mutated: applied=%d saves=%d events=%+v",
			len(controller.applied),
			store.jailsSaves,
			store.events,
		)
	}

	drift := updateLiveRecord("cccccccccc", "drift", jail.ResourceConfig{Memory: "256m"})
	drift.AppliedResources = jail.ResourceConfig{}
	service, store, controller = newUpdateService(drift)
	updated, err = service.Update(context.Background(), []string{"drift"},
		UpdateOptions{Resources: jail.ResourceConfig{MemorySwap: "1g"}})
	if !errors.Is(err, limits.ErrInvalidLimit) || len(updated) != 0 {
		t.Fatalf("applied drift Update = %+v, %v", updated, err)
	}
	if len(controller.applied) != 0 || store.jailsSaves != 0 {
		t.Errorf("drift target mutated: applied=%d saves=%d", len(controller.applied), store.jailsSaves)
	}
}

func TestUpdateResolutionFailurePartialSuccess(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
	service, store, controller := newUpdateService(record)
	updated, err := service.Update(context.Background(), []string{"web", "missing"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}})
	if !errors.Is(err, ErrJailNotFound) || len(updated) != 1 || updated[0].AppliedResources.CPUs != "2" {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	if len(controller.applied) != 1 || store.jails.Jails[0].Resources.CPUs != "2" ||
		store.jails.Jails[0].AppliedResources.CPUs != "2" {
		t.Errorf("applied=%+v state=%+v", controller.applied, store.jails.Jails[0])
	}
	if len(store.events) != 1 || store.events[0].Action != "jail.update" ||
		!reflect.DeepEqual(store.events[0].Detail["fields"], []string{"resources"}) {
		t.Errorf("events = %+v", store.events)
	}
	service, _, _ = newUpdateService(record)
	updated, err = service.Update(
		context.Background(),
		[]string{"missing"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}},
	)
	if !errors.Is(err, ErrJailNotFound) || len(updated) != 0 {
		t.Errorf("missing Update = %+v, %v", updated, err)
	}
	if !isResolutionFailure(fmt.Errorf("wrapped: %w", ErrJailAmbiguous)) ||
		isResolutionFailure(errors.New("other")) {
		t.Error("isResolutionFailure classification is incorrect")
	}
}

func TestUpdateLiveSuccessAndRestartOnly(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1", Memory: "256m"})
	service, store, controller := newUpdateService(record)
	updated, err := service.Update(context.Background(), []string{"web"}, UpdateOptions{
		Resources: jail.ResourceConfig{CPUs: "2"}, RestartPolicy: jail.RestartAlways,
	})
	if err != nil || len(updated) != 1 {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	saved := store.jails.Jails[0]
	if saved.Resources.CPUs != "2" || saved.Resources.Memory != "256m" ||
		saved.AppliedResources.CPUs != "2" || saved.AppliedResources.Memory != "256m" ||
		saved.RestartPolicy != jail.RestartAlways {
		t.Errorf("saved = %+v", saved)
	}
	if len(controller.applied) != 1 ||
		!reflect.DeepEqual(store.events[0].Detail["fields"], []string{"resources", "restart"}) {
		t.Errorf("applied=%+v events=%+v", controller.applied, store.events)
	}

	restartRecord := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{Memory: "256m"})
	service, store, controller = newUpdateService(restartRecord)
	updated, err = service.Update(
		context.Background(),
		[]string{"web"},
		UpdateOptions{RestartPolicy: jail.RestartUnlessStopped},
	)
	if err != nil || len(updated) != 1 {
		t.Fatalf("restart-only Update = %+v, %v", updated, err)
	}
	if len(controller.applied) != 0 || store.jails.Jails[0].AppliedResources.Memory != "256m" ||
		store.jails.Jails[0].RestartPolicy != jail.RestartUnlessStopped ||
		!reflect.DeepEqual(store.events[0].Detail["fields"], []string{"restart"}) {
		t.Errorf(
			"restart-only state=%+v events=%+v applied=%d",
			store.jails.Jails[0],
			store.events,
			len(controller.applied),
		)
	}

	paused := opsRecord("a1b2c3d4e5", "paused", jail.StatePaused)
	paused.RestartPolicy = jail.RestartNo
	paused.Resources = jail.ResourceConfig{CPUs: "1"}
	paused.AppliedResources = paused.Resources
	service, store, controller = newUpdateService(paused)
	if _, err := service.Update(context.Background(), []string{"paused"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "3"}}); err != nil {
		t.Fatalf("paused Update error: %v", err)
	}
	if len(controller.applied) != 1 || store.jails.Jails[0].State != jail.StatePaused ||
		store.jails.Jails[0].AppliedResources.CPUs != "3" {
		t.Errorf("paused applied=%+v state=%+v", controller.applied, store.jails.Jails[0])
	}
}

func TestUpdateSwapOnlyUsesExistingMemory(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{Memory: "256m"})
	service, store, controller := newUpdateService(record)
	updated, err := service.Update(context.Background(), []string{"web"},
		UpdateOptions{Resources: jail.ResourceConfig{MemorySwap: "512m"}})
	if err != nil || len(updated) != 1 {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	saved := store.jails.Jails[0]
	if saved.Resources.Memory != "256m" || saved.Resources.MemorySwap != "512m" ||
		saved.AppliedResources.Memory != "256m" || saved.AppliedResources.MemorySwap != "512m" {
		t.Errorf("saved = %+v", saved)
	}
	if len(controller.applied) != 1 || controller.applied[0].spec.MemorySwap != "512m" ||
		controller.applied[0].spec.Memory != "" {
		t.Errorf("applied = %+v", controller.applied)
	}
}

func TestUpdateStoppedPersistsWithoutHostApply(t *testing.T) {
	record := opsRecord("a1b2c3d4e5", "stopped", jail.StateStopped)
	record.RestartPolicy = jail.RestartNo
	record.Resources = jail.ResourceConfig{CPUs: "1"}
	record.AppliedResources = record.Resources
	service, store, controller := newUpdateService(record)
	updated, err := service.Update(context.Background(), []string{"stopped"}, UpdateOptions{
		Resources: jail.ResourceConfig{Memory: "256m"}, RestartPolicy: jail.RestartAlways,
	})
	if err != nil || len(updated) != 1 {
		t.Fatalf("stopped Update = %+v, %v", updated, err)
	}
	saved := store.jails.Jails[0]
	if len(controller.applied) != 0 || len(controller.cleared) != 0 ||
		saved.Resources.CPUs != "1" || saved.Resources.Memory != "256m" ||
		saved.AppliedResources != (jail.ResourceConfig{}) || saved.RestartPolicy != jail.RestartAlways ||
		!reflect.DeepEqual(store.events[0].Detail["fields"], []string{"resources", "restart"}) {
		t.Errorf("stopped saved=%+v applied=%+v events=%+v", saved, controller.applied, store.events)
	}

	restartOnly := opsRecord("a1b2c3d4e5", "stopped", jail.StateStopped)
	restartOnly.RestartPolicy = jail.RestartAlways
	restartOnly.Resources = jail.ResourceConfig{CPUs: "1"}
	restartOnly.AppliedResources = restartOnly.Resources
	service, store, controller = newUpdateService(restartOnly)
	if _, err := service.Update(context.Background(), []string{"stopped"},
		UpdateOptions{RestartPolicy: jail.RestartNo}); err != nil {
		t.Fatalf("stopped restart-only error: %v", err)
	}
	saved = store.jails.Jails[0]
	if len(controller.applied) != 0 || saved.Resources.CPUs != "1" ||
		saved.AppliedResources != (jail.ResourceConfig{}) || saved.RestartPolicy != jail.RestartNo ||
		!reflect.DeepEqual(store.events[0].Detail["fields"], []string{"restart"}) {
		t.Errorf("stopped restart saved=%+v events=%+v", saved, store.events)
	}
}

func TestUpdateApplyFailureRecordsEventAndContinues(t *testing.T) {
	one := updateLiveRecord("aaaaaaaaaa", "one", jail.ResourceConfig{CPUs: "1"})
	two := updateLiveRecord("bbbbbbbbbb", "two", jail.ResourceConfig{CPUs: "1"})
	service, store, controller := newUpdateService(one, two)
	boom := errors.New("apply failed")
	controller.applyHook = func(_ context.Context, target jail.Jail,
		spec limits.CanonicalLimits) (limits.AppliedLimits, error) {
		if target.Name == "one" {
			return limits.AppliedLimits{}, boom
		}
		return limits.AppliedLimits(overlayResources(target.AppliedResources, spec.ResourceConfig())), nil
	}
	updated, err := service.Update(context.Background(), []string{"one", "two"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}})
	if !errors.Is(err, boom) || len(updated) != 1 || updated[0].Name != "two" {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	if store.jails.Jails[0].Resources.CPUs != "1" || store.jails.Jails[1].Resources.CPUs != "2" {
		t.Errorf("state = %+v", store.jails.Jails)
	}
	if store.events[0].Action != "jail.update" || store.events[0].Outcome != state.OutcomeFailure ||
		store.events[0].Subject != "aaaaaaaaaa" || store.events[1].Outcome != state.OutcomeSuccess {
		t.Errorf("events = %+v", store.events)
	}

	service, store, controller = newUpdateService(one)
	controller.applyHook = func(context.Context, jail.Jail, limits.CanonicalLimits) (limits.AppliedLimits, error) {
		return limits.AppliedLimits{}, boom
	}
	eventErr := errors.New("event failed")
	store.appendErr = eventErr
	if _, err := service.Update(context.Background(), []string{"one"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(err, boom) || !errors.Is(err, eventErr) {
		t.Errorf("apply event error = %v", err)
	}
}

func TestUpdateSaveFailureRestoresHostLimits(t *testing.T) {
	t.Run("restores previous applied limits", func(t *testing.T) {
		record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
		service, store, controller := newUpdateService(record)
		boom := errors.New("save failed")
		store.saveJailsErr = boom
		_, err := service.Update(context.Background(), []string{"web"},
			UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}})
		if !errors.Is(err, boom) {
			t.Fatalf("Update error = %v, want boom", err)
		}
		if len(controller.cleared) != 1 || len(controller.applied) != 2 ||
			controller.applied[1].spec.ResourceConfig().CPUs != "1" {
			t.Errorf("cleared=%+v applied=%+v", controller.cleared, controller.applied)
		}
		if store.jails.Jails[0].Resources.CPUs != "1" || store.events[len(store.events)-1].Outcome != state.OutcomeFailure {
			t.Errorf("state=%+v events=%+v", store.jails.Jails[0], store.events)
		}
	})
	t.Run("joins restore failures", func(t *testing.T) {
		record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
		service, store, controller := newUpdateService(record)
		boom, clearBoom, restoreBoom := errors.New("save failed"), errors.New("clear failed"), errors.New("restore failed")
		store.saveJailsErr = boom
		controller.clearHook = func(context.Context, jail.Jail) error { return clearBoom }
		controller.applyHook = func(_ context.Context, _ jail.Jail,
			spec limits.CanonicalLimits) (limits.AppliedLimits, error) {
			if spec.CPUs == "1" {
				return limits.AppliedLimits{}, restoreBoom
			}
			return limits.AppliedLimits{CPUs: "2"}, nil
		}
		_, err := service.Update(context.Background(), []string{"web"},
			UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}})
		for _, want := range []error{boom, clearBoom, restoreBoom} {
			if !errors.Is(err, want) {
				t.Errorf("error %v missing %v", err, want)
			}
		}
		if len(controller.cleared) != 1 || len(controller.applied) != 2 {
			t.Errorf("cleared=%d applied=%d", len(controller.cleared), len(controller.applied))
		}
	})
	t.Run("clears new limits without previous applied", func(t *testing.T) {
		record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{})
		service, store, controller := newUpdateService(record)
		boom := errors.New("save failed")
		store.saveJailsErr = boom
		if _, err := service.Update(context.Background(), []string{"web"},
			UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(err, boom) {
			t.Fatalf("Update error = %v", err)
		}
		if len(controller.cleared) != 1 || len(controller.applied) != 1 {
			t.Errorf("cleared=%d applied=%d", len(controller.cleared), len(controller.applied))
		}
	})
	t.Run("reports failure event error", func(t *testing.T) {
		record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{})
		service, store, _ := newUpdateService(record)
		saveErr, eventErr := errors.New("save failed"), errors.New("event failed")
		store.saveJailsErr, store.appendErr = saveErr, eventErr
		if _, err := service.Update(context.Background(), []string{"web"},
			UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}}); !errors.Is(err, saveErr) || !errors.Is(err, eventErr) {
			t.Fatalf("Update error = %v", err)
		}
	})
}

func TestUpdateNonLiveSaveFailureRecordsEventError(t *testing.T) {
	record := opsRecord("a1b2c3d4e5", "web", jail.StateStopped)
	record.RestartPolicy = jail.RestartNo
	record.Resources = jail.ResourceConfig{CPUs: "1"}
	service, store, _ := newUpdateService(record)
	saveErr, eventErr := errors.New("save failed"), errors.New("event failed")
	store.saveJailsErr, store.appendErr = saveErr, eventErr
	_, err := service.Update(
		context.Background(),
		[]string{"web"},
		UpdateOptions{Resources: jail.ResourceConfig{CPUs: "2"}},
	)
	if !errors.Is(err, saveErr) || !errors.Is(err, eventErr) {
		t.Fatalf("Update error = %v", err)
	}
}

func TestSaveUpdatedJailBranches(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
	ctx := context.Background()
	service, store, _ := newUpdateService(record)
	boom := errors.New("boom")
	store.lockErrAt, store.lockErr = store.lockCalls+1, boom
	if err := service.saveUpdatedJail(ctx, record.ID, record.Resources, record.AppliedResources,
		jail.RestartNo, true, false); !errors.Is(err, boom) {
		t.Errorf("lock error = %v", err)
	}
	service, store, _ = newUpdateService(record)
	store.loadJailsAt = map[int]error{store.lockCalls + 1: boom}
	if err := service.saveUpdatedJail(ctx, record.ID, record.Resources, record.AppliedResources,
		jail.RestartNo, true, false); !errors.Is(err, boom) {
		t.Errorf("load error = %v", err)
	}
	service, store, _ = newUpdateService(record)
	if err := service.saveUpdatedJail(ctx, "ffffffffff", record.Resources, record.AppliedResources,
		jail.RestartNo, true, false); !errors.Is(err, ErrJailNotFound) {
		t.Errorf("missing error = %v", err)
	}
	service, store, _ = newUpdateService(record)
	store.saveJailsErr = boom
	if err := service.saveUpdatedJail(ctx, record.ID, record.Resources, record.AppliedResources,
		jail.RestartNo, true, false); !errors.Is(err, boom) {
		t.Errorf("save error = %v", err)
	}

	service, store, _ = newUpdateService(record)
	eventErr := errors.New("event")
	store.appendErr = eventErr
	updated := jail.ResourceConfig{CPUs: "2"}
	if err := service.saveUpdatedJail(ctx, record.ID, updated, updated, jail.RestartAlways, true, true); !errors.Is(
		err,
		eventErr,
	) {
		t.Errorf("append error = %v", err)
	}
	if store.jails.Jails[0].Resources.CPUs != "1" || store.jails.Jails[0].RestartPolicy != jail.RestartNo ||
		store.jailsSaves != 2 {
		t.Errorf("restored state=%+v saves=%d", store.jails.Jails[0], store.jailsSaves)
	}

	service, store, _ = newUpdateService(record)
	restoreErr := errors.New("restore")
	store.appendErr, store.saveJailsErr, store.saveJailsAt = eventErr, restoreErr, 2
	err := service.saveUpdatedJail(ctx, record.ID, updated, updated, jail.RestartAlways, true, true)
	if !errors.Is(err, eventErr) || !errors.Is(err, restoreErr) {
		t.Errorf("restore error = %v", err)
	}
}

func TestRecordUpdateEventBranches(t *testing.T) {
	record := updateLiveRecord("a1b2c3d4e5", "web", jail.ResourceConfig{CPUs: "1"})
	service, store, _ := newUpdateService(record)
	if err := service.recordUpdateEvent(context.Background(), record, state.OutcomeSuccess,
		map[string]any{"operation": "restart"}); err != nil {
		t.Fatalf("recordUpdateEvent error: %v", err)
	}
	if len(store.events) != 1 || store.events[0].Detail["operation"] != "restart" {
		t.Errorf("events = %+v", store.events)
	}
	boom := errors.New("event")
	store.appendErr = boom
	if err := service.recordUpdateEvent(context.Background(), record, state.OutcomeFailure, nil); !errors.Is(err, boom) {
		t.Errorf("event error = %v", err)
	}
}
