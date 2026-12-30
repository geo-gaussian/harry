package ops

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/runner"
)

type fakeLimitsController struct {
	validateResult limits.CanonicalLimits
	validateErr    error
	applyTarget    jail.Jail
	applySpec      limits.CanonicalLimits
	applyResult    limits.AppliedLimits
	applyErr       error
	applyCalls     int
	clearTarget    jail.Jail
	clearErr       error
	clearCalls     int
}

func (f *fakeLimitsController) Validate(spec jail.ResourceConfig) (limits.CanonicalLimits, error) {
	if f.validateErr != nil {
		return limits.CanonicalLimits{}, f.validateErr
	}
	return f.validateResult, nil
}

func (f *fakeLimitsController) Apply(
	_ context.Context, target jail.Jail, spec limits.CanonicalLimits,
) (limits.AppliedLimits, error) {
	f.applyCalls++
	f.applyTarget, f.applySpec = target, spec
	return f.applyResult, f.applyErr
}

func (f *fakeLimitsController) Clear(_ context.Context, target jail.Jail) error {
	f.clearCalls++
	f.clearTarget = target
	return f.clearErr
}

func limitsHandlerFixture(
	t *testing.T, controller limits.Controller,
) (*Registry, *Framework) {
	t.Helper()
	framework, _, _ := testFramework(t)
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &LimitsHandler{controller: controller}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry, framework
}

func saveLimitsJailOwnership(t *testing.T, framework *Framework, record helper.OwnershipRecord) {
	t.Helper()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	record.CreatedAt, record.UpdatedAt = now, now
	if err := framework.State().SaveOwnership(helper.OwnershipFile{
		SchemaVersion: helper.HelperStateVersion,
		Records:       []helper.OwnershipRecord{record},
	}); err != nil {
		t.Fatal(err)
	}
}

func limitsDispatch(
	t *testing.T, registry *Registry, ctx context.Context, uid uint32, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: uid, GID: 1001},
		registryRequest(operation, string(raw)))
}

func TestLimitsHandlerConstructionAndRegistration(t *testing.T) {
	if _, err := NewLimitsHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewLimitsHandler(runner.NewFake())
	if err != nil || handler == nil || handler.controller == nil {
		t.Fatalf("NewLimitsHandler = %+v, %v", handler, err)
	}
	var nilHandler *LimitsHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&LimitsHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	registry, _, _ := testFramework(t)
	registryObj, err := NewRegistry(registry)
	if err != nil {
		t.Fatal(err)
	}
	handler = &LimitsHandler{controller: &fakeLimitsController{}}
	if err := handler.Register(registryObj); err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(registryObj); err == nil {
		t.Fatal("duplicate registration accepted")
	}
}

func TestLimitsHandlerApplyAndClear(t *testing.T) {
	ctx := context.Background()
	controller := &fakeLimitsController{
		applyResult: limits.AppliedLimits{CPUs: "1.5", Memory: "256m", PidsLimit: 16},
	}
	registry, framework := limitsHandlerFixture(t, controller)
	target := jail.Jail{ID: "abcdef0123", Name: "web", Resources: jail.ResourceConfig{CPUs: "1"}}
	result, err := limitsDispatch(t, registry, ctx, 1000, "limits.apply", helper.LimitsApplyParams{
		Jail: target, Spec: jail.ResourceConfig{CPUs: "1.5", Memory: "256m", PidsLimit: 16},
	})
	if err != nil || result.(helper.LimitsApplyResult).Applied != (jail.ResourceConfig{
		CPUs: "1.5", Memory: "256m", PidsLimit: 16,
	}) || controller.applyCalls != 1 || controller.applyTarget.Name != "web" ||
		controller.applySpec.CPUs != "1.5" {
		t.Fatalf("apply = %+v, %v controller=%+v", result, err, controller)
	}
	if _, err := limitsDispatch(t, registry, ctx, 1000, "limits.clear", helper.LimitsClearParams{
		Jail: target,
	}); err != nil || controller.clearCalls != 1 || controller.clearTarget.Name != "web" {
		t.Fatalf("clear = %v controller=%+v", err, controller)
	}
	saveLimitsJailOwnership(t, framework, helper.OwnershipRecord{
		ID: "abcdef0123", Kind: "jail", Name: "web", OwnerUID: 1000, State: "active",
	})
	if _, err := limitsDispatch(t, registry, ctx, 2000, "limits.apply", helper.LimitsApplyParams{
		Jail: target,
	}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign apply = %v", err)
	}
	if _, err := limitsDispatch(t, registry, ctx, 2000, "limits.clear", helper.LimitsClearParams{
		Jail: target,
	}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign clear = %v", err)
	}
	invalid := []struct {
		operation string
		params    any
		code      protocol.ErrorCode
	}{
		{"limits.apply", helper.LimitsApplyParams{Jail: jail.Jail{Name: "bad name"}},
			protocol.CodeInvalidArgument},
		{"limits.clear", helper.LimitsClearParams{Jail: jail.Jail{}}, protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		if _, err := limitsDispatch(t, registry, ctx, 1000, tc.operation, tc.params); errorCodeOf(
			err,
		) != tc.code {
			t.Fatalf("invalid %s = %v", tc.operation, err)
		}
	}
	for _, operation := range []string{"limits.apply", "limits.clear"} {
		if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
			registryRequest(operation, `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
			t.Fatalf("%s decode error = %v", operation, err)
		}
	}
	unlock, err := framework.Locks().Acquire(ctx, "jail:web")
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := limitsDispatch(t, registry, canceled, 1000, "limits.apply", helper.LimitsApplyParams{
		Jail: target,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled apply = %v", err)
	}
	unlock()
}

func TestLimitsOperationErrorMapping(t *testing.T) {
	ctx := context.Background()
	controller := &fakeLimitsController{}
	registry, _ := limitsHandlerFixture(t, controller)
	cases := []struct {
		err  error
		code protocol.ErrorCode
	}{
		{limits.ErrInvalidLimit, protocol.CodeInvalidArgument},
		{limits.ErrInvalidJail, protocol.CodeInvalidArgument},
		{limits.ErrUnsupportedControl, protocol.CodeUnavailable},
		{limits.ErrControlFailed, protocol.CodeInternal},
		{errors.New("plain"), protocol.CodeInternal},
	}
	for _, tc := range cases {
		controller.applyErr = tc.err
		controller.clearErr = tc.err
		for _, operation := range []string{"limits.apply", "limits.clear"} {
			params := any(helper.LimitsApplyParams{Jail: jail.Jail{Name: "web"}})
			if operation == "limits.clear" {
				params = helper.LimitsClearParams{Jail: jail.Jail{Name: "web"}}
			}
			if _, err := limitsDispatch(t, registry, ctx, 1000, operation, params); errorCodeOf(
				err,
			) != tc.code {
				t.Fatalf("%s error %v = %v, want %s", operation, tc.err, err, tc.code)
			}
		}
	}
	controller.applyErr = context.Canceled
	controller.clearErr = context.Canceled
	for _, operation := range []string{"limits.apply", "limits.clear"} {
		params := any(helper.LimitsApplyParams{Jail: jail.Jail{Name: "web"}})
		if operation == "limits.clear" {
			params = helper.LimitsClearParams{Jail: jail.Jail{Name: "web"}}
		}
		if _, err := limitsDispatch(t, registry, ctx, 1000, operation, params); !errors.Is(
			err, context.Canceled,
		) {
			t.Fatalf("%s context error = %v", operation, err)
		}
	}
	if limitsOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if limitsOperationError(detail) != detail {
		t.Fatal("detail passthrough failed")
	}
	if got := limitsOperationError(context.DeadlineExceeded); !errors.Is(
		got, context.DeadlineExceeded,
	) {
		t.Fatalf("deadline mapping = %v", got)
	}
}
