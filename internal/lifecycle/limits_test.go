package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/state"
)

type limitApplyCall struct {
	target jail.Jail
	spec   limits.CanonicalLimits
}

type fakeLimitsController struct {
	validateHook func(jail.ResourceConfig) (limits.CanonicalLimits, error)
	applyHook    func(context.Context, jail.Jail, limits.CanonicalLimits) (limits.AppliedLimits, error)
	clearHook    func(context.Context, jail.Jail) error
	validated    []jail.ResourceConfig
	applied      []limitApplyCall
	cleared      []jail.Jail
}

func (f *fakeLimitsController) Validate(spec jail.ResourceConfig) (limits.CanonicalLimits, error) {
	f.validated = append(f.validated, spec)
	if f.validateHook != nil {
		return f.validateHook(spec)
	}
	return limits.Validate(spec)
}

func (f *fakeLimitsController) Apply(
	ctx context.Context,
	target jail.Jail,
	spec limits.CanonicalLimits,
) (limits.AppliedLimits, error) {
	f.applied = append(f.applied, limitApplyCall{target: target, spec: spec})
	if f.applyHook != nil {
		return f.applyHook(ctx, target, spec)
	}
	return limits.AppliedLimits(overlayResources(target.AppliedResources, spec.ResourceConfig())), nil
}

func (f *fakeLimitsController) Clear(ctx context.Context, target jail.Jail) error {
	f.cleared = append(f.cleared, target)
	if f.clearHook != nil {
		return f.clearHook(ctx, target)
	}
	return nil
}

func limitRecord(id, name string, current jail.State) jail.Jail {
	record := opsRecord(id, name, current)
	record.Resources = jail.ResourceConfig{CPUs: "1", Memory: "256m", PidsLimit: 64}
	if current == jail.StateRunning || current == jail.StatePaused {
		record.AppliedResources = record.Resources
	}
	return record
}

func TestParseRestartPolicy(t *testing.T) {
	for value, want := range map[string]jail.RestartPolicy{
		"no":             jail.RestartNo,
		"always":         jail.RestartAlways,
		"unless-stopped": jail.RestartUnlessStopped,
		"on-failure":     jail.RestartOnFailure,
		"on-failure:1":   jail.RestartOnFailure,
		"on-failure:12":  jail.RestartOnFailure,
	} {
		got, err := ParseRestartPolicy(value)
		if err != nil || got != want {
			t.Errorf("ParseRestartPolicy(%q) = %q, %v; want %q", value, got, err, want)
		}
	}
	for _, value := range []string{"", "bad", "on-failure:", "on-failure:0", "on-failure:-1",
		"on-failure:x", "always:1", "on-failure:999999999999999999999999"} {
		if _, err := ParseRestartPolicy(value); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("ParseRestartPolicy(%q) error = %v, want ErrInvalidOptions", value, err)
		}
	}
}

func TestCreatePersistsValidatedLimitsAndRestart(t *testing.T) {
	fixture := newRunFixture(t)
	controller := &fakeLimitsController{}
	fixture.runner.WithLimits(controller)
	fixture.options.Resources = jail.ResourceConfig{
		CPUs: "01.50", CPUSetCPUs: "2,0-1", Memory: "262144k", MemorySwap: "1GiB", PidsLimit: 64,
	}
	fixture.options.RestartPolicy = jail.RestartPolicy("on-failure:3")
	record, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	want := jail.ResourceConfig{CPUs: "1.5", CPUSetCPUs: "0-2", Memory: "256m", MemorySwap: "1g", PidsLimit: 64}
	if record.Resources != want || record.AppliedResources != (jail.ResourceConfig{}) {
		t.Errorf("record resources = %+v applied = %+v", record.Resources, record.AppliedResources)
	}
	if record.RestartPolicy != jail.RestartOnFailure {
		t.Errorf("RestartPolicy = %q, want on-failure", record.RestartPolicy)
	}
	if len(controller.validated) != 1 || len(controller.applied) != 0 {
		t.Errorf("validated=%d applied=%d", len(controller.validated), len(controller.applied))
	}
}

func TestCreateRejectsInvalidLimitOptionsBeforeMutation(t *testing.T) {
	cases := []struct {
		name   string
		limits limits.Controller
		spec   jail.ResourceConfig
		policy jail.RestartPolicy
		want   error
	}{
		{
			name:   "invalid limit",
			limits: &fakeLimitsController{},
			spec:   jail.ResourceConfig{CPUs: "0"},
			want:   limits.ErrInvalidLimit,
		},
		{name: "missing controller", spec: jail.ResourceConfig{Memory: "256m"}, want: ErrInvalidOptions},
		{name: "invalid restart", limits: &fakeLimitsController{}, policy: "bogus", want: ErrInvalidOptions},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newRunFixture(t)
			if testCase.limits != nil {
				fixture.runner.WithLimits(testCase.limits)
			}
			fixture.options.Resources = testCase.spec
			fixture.options.RestartPolicy = testCase.policy
			_, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("Create error = %v, want %v", err, testCase.want)
			}
			if len(fixture.datasets.clones) != 0 || fixture.store.jailsSaves != 0 || fixture.jails.starts != 0 {
				t.Errorf("mutation happened: clones=%v saves=%d starts=%d",
					fixture.datasets.clones, fixture.store.jailsSaves, fixture.jails.starts)
			}
		})
	}
}

func TestRunAppliesLimits(t *testing.T) {
	fixture := newRunFixture(t)
	controller := &fakeLimitsController{}
	fixture.runner.WithLimits(controller)
	fixture.options.Resources = jail.ResourceConfig{CPUs: "0.50", Memory: "256m", PidsLimit: 32}
	fixture.options.RestartPolicy = jail.RestartAlways
	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	want := jail.ResourceConfig{CPUs: "0.5", Memory: "256m", PidsLimit: 32}
	if record.Resources != want || record.AppliedResources != want || record.RestartPolicy != jail.RestartAlways {
		t.Errorf("record = %+v", record)
	}
	if len(controller.applied) != 1 || controller.applied[0].target.Name != record.Name ||
		controller.applied[0].spec.ResourceConfig() != want {
		t.Errorf("applied calls = %+v", controller.applied)
	}
}

func TestRunLimitApplyFailureRollsBackAndRecordsEvent(t *testing.T) {
	fixture := newRunFixture(t)
	boom := errors.New("control failed")
	controller := &fakeLimitsController{
		applyHook: func(context.Context, jail.Jail, limits.CanonicalLimits) (limits.AppliedLimits, error) {
			return limits.AppliedLimits{}, boom
		},
	}
	fixture.runner.WithLimits(controller)
	fixture.options.Resources = jail.ResourceConfig{CPUs: "1"}
	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want boom", err)
	}
	if fixture.jails.removeCalls == 0 || len(fixture.datasets.destroyed) == 0 || len(fixture.addresses.removes) == 0 {
		t.Errorf("rollback incomplete: remove=%d destroyed=%v removes=%v", fixture.jails.removeCalls,
			fixture.datasets.destroyed, fixture.addresses.removes)
	}
	if len(fixture.store.jails.Jails) != 0 || len(fixture.store.ports.Addresses) != 0 {
		t.Errorf("state remains: %+v %+v", fixture.store.jails, fixture.store.ports)
	}
	if len(controller.cleared) != 0 {
		t.Errorf("cleared failed apply: %+v", controller.cleared)
	}
	event := fixture.store.events[len(fixture.store.events)-1]
	if event.Action != "jail.limit" || event.Outcome != state.OutcomeFailure || event.Detail["operation"] != "apply" {
		t.Errorf("event = %+v", event)
	}
}

func TestRunRollbackClearsAppliedLimits(t *testing.T) {
	for _, clearErr := range []error{nil, errors.New("clear failed")} {
		fixture := newRunFixture(t)
		boom := errors.New("publish failed")
		controller := &fakeLimitsController{}
		if clearErr != nil {
			controller.clearHook = func(context.Context, jail.Jail) error { return clearErr }
		}
		fixture.runner.WithLimits(controller)
		fixture.options.Name = "demo"
		fixture.options.Publish = []string{"8080:80"}
		fixture.options.Resources = jail.ResourceConfig{CPUs: "1"}
		fixture.redirects.applyErr = boom
		_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
		if !errors.Is(err, boom) {
			t.Fatalf("Run error = %v, want boom", err)
		}
		if len(controller.cleared) != 1 || controller.cleared[0].Name != "demo" {
			t.Errorf("cleared = %+v", controller.cleared)
		}
		if clearErr != nil && (!errors.Is(err, clearErr) || !strings.Contains(err.Error(), "clearing resource limits")) {
			t.Errorf("clear error = %v, want wrapped %v", err, clearErr)
		}
	}
}

func TestStartAppliesLimitsAndRollsBackFailures(t *testing.T) {
	fixture := newRunFixture(t)
	controller := &fakeLimitsController{}
	fixture.runner.WithLimits(controller)
	fixture.options.Name = "demo"
	fixture.options.Resources = jail.ResourceConfig{CPUs: "1", Memory: "256m"}
	fixture.runner.WithDefaults(fixture.options)
	record, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	started, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
	if err != nil || len(started) != 1 {
		t.Fatalf("Start = %+v, %v", started, err)
	}
	want := jail.ResourceConfig{CPUs: "1", Memory: "256m"}
	if started[0].State != jail.StateRunning || started[0].AppliedResources != want || record.Resources != want {
		t.Errorf("started = %+v", started[0])
	}
	if len(controller.applied) != 1 || controller.applied[0].target.Name != "demo" {
		t.Errorf("applied = %+v", controller.applied)
	}
}

func TestStartLimitFailures(t *testing.T) {
	t.Run("apply failure records event and keeps jail stopped", func(t *testing.T) {
		fixture := newRunFixture(t)
		controller := &fakeLimitsController{}
		fixture.runner.WithLimits(controller)
		fixture.options.Name = "demo"
		fixture.options.Resources = jail.ResourceConfig{CPUs: "1"}
		fixture.runner.WithDefaults(fixture.options)
		if _, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
			t.Fatalf("Create error: %v", err)
		}
		boom := errors.New("apply failed")
		controller.applyHook = func(context.Context, jail.Jail, limits.CanonicalLimits) (limits.AppliedLimits, error) {
			return limits.AppliedLimits{}, boom
		}
		_, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
		if !errors.Is(err, boom) {
			t.Fatalf("Start error = %v, want boom", err)
		}
		if len(fixture.store.jails.Jails) != 1 || fixture.store.jails.Jails[0].State != jail.StateStopped ||
			fixture.store.jails.Jails[0].AppliedResources != (jail.ResourceConfig{}) {
			t.Errorf("state = %+v", fixture.store.jails.Jails)
		}
		last := fixture.store.events[len(fixture.store.events)-1]
		if last.Action != "jail.limit" || last.Outcome != state.OutcomeFailure {
			t.Errorf("last event = %+v", last)
		}
	})
	t.Run("validation requires controller", func(t *testing.T) {
		fixture := newRunFixture(t)
		fixture.runner.WithLimits(&fakeLimitsController{})
		fixture.options.Name = "demo"
		fixture.options.Resources = jail.ResourceConfig{CPUs: "1"}
		fixture.runner.WithDefaults(fixture.options)
		if _, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
			t.Fatalf("Create error: %v", err)
		}
		fixture.runner.limits = nil
		_, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
		if !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("Start error = %v, want ErrInvalidOptions", err)
		}
		if fixture.jails.starts != 0 || len(fixture.addresses.adds) != 0 {
			t.Errorf("start mutated host: starts=%d adds=%v", fixture.jails.starts, fixture.addresses.adds)
		}
	})
	t.Run("applied limits cleared when mark running fails", func(t *testing.T) {
		fixture := newRunFixture(t)
		controller := &fakeLimitsController{}
		fixture.runner.WithLimits(controller)
		fixture.options.Name = "demo"
		fixture.options.Resources = jail.ResourceConfig{CPUs: "1"}
		fixture.runner.WithDefaults(fixture.options)
		if _, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err != nil {
			t.Fatalf("Create error: %v", err)
		}
		fixture.store.appendErr = errors.New("event failed")
		if _, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err == nil {
			t.Fatal("Start returned no error")
		}
		if len(controller.cleared) != 1 || fixture.store.jails.Jails[0].State != jail.StateStopped {
			t.Errorf("cleared=%d state=%+v", len(controller.cleared), fixture.store.jails.Jails[0])
		}
	})
}

func TestStopAndRestartClearAppliedResources(t *testing.T) {
	record := limitRecord("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if store.jails.Jails[0].AppliedResources != (jail.ResourceConfig{}) {
		t.Errorf("stopped applied = %+v", store.jails.Jails[0].AppliedResources)
	}
	fixture, _ := newStartFixture(t, nil)
	fixture.store.jails.Jails[0].State = jail.StateRunning
	fixture.store.jails.Jails[0].AppliedResources = jail.ResourceConfig{CPUs: "1"}
	stopped, err := fixture.runner.markRestartStopped(context.Background(), fixture.store.jails.Jails[0], false)
	if err != nil || stopped.AppliedResources != (jail.ResourceConfig{}) {
		t.Errorf("restart stopped = %+v, %v", stopped, err)
	}
}

func TestReconcileClearsAppliedLimits(t *testing.T) {
	record := runningRecord()
	record.AppliedResources = jail.ResourceConfig{CPUs: "1"}
	reconciler, store, _, datasets := newReconcileFixture(record)
	datasets.datasets = []string{"zroot/harry/jails/a1b2c3d4e5"}
	records, err := reconciler.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile error: %v", err)
	}
	if records[0].State != jail.StateStopped || records[0].AppliedResources != (jail.ResourceConfig{}) {
		t.Errorf("record = %+v", records[0])
	}
	if store.events[0].Detail["applied_resources"] != "cleared" {
		t.Errorf("event detail = %+v", store.events[0].Detail)
	}

	stale := stopJail("a1b2c3d4e5", "demo", jail.StateStopped)
	stale.AppliedResources = jail.ResourceConfig{Memory: "256m"}
	reconciler, store, _, datasets = newReconcileFixture(stale)
	datasets.datasets = []string{"zroot/harry/jails/a1b2c3d4e5"}
	records, err = reconciler.Reconcile(context.Background())
	if err != nil || records[0].AppliedResources != (jail.ResourceConfig{}) || store.jailsSaves != 1 {
		t.Errorf("stale reconcile records=%+v saves=%d err=%v", records, store.jailsSaves, err)
	}
}

func TestRemoveClearsLimits(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.Resources = jail.ResourceConfig{CPUs: "1"}
	service, store, _, _ := newRemoveFixture(record)
	controller := &fakeLimitsController{}
	service.WithLimits(controller)
	if _, err := service.Remove(context.Background(), "demo"); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if len(controller.cleared) != 1 || controller.cleared[0].Name != "demo" || len(store.jails.Jails) != 0 {
		t.Errorf("cleared=%+v jails=%+v", controller.cleared, store.jails.Jails)
	}

	record = removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.AppliedResources = jail.ResourceConfig{Memory: "256m"}
	service, store, _, _ = newRemoveFixture(record)
	boom := errors.New("clear failed")
	service.WithLimits(&fakeLimitsController{clearHook: func(context.Context, jail.Jail) error { return boom }})
	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, boom) || len(store.jails.Jails) != 1 {
		t.Fatalf("clear failure error=%v jails=%+v", err, store.jails.Jails)
	}

	record = removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	record.Resources = jail.ResourceConfig{CPUs: "1"}
	service, store, _, _ = newRemoveFixture(record)
	if _, err := service.Remove(context.Background(), "demo"); !errors.Is(err, ErrInvalidOptions) ||
		len(store.jails.Jails) != 1 {
		t.Fatalf("missing controller error=%v jails=%+v", err, store.jails.Jails)
	}
}

func TestRecordLimitFailureErrors(t *testing.T) {
	fixture := newRunFixture(t)
	boom := errors.New("boom")
	fixture.store.lockErr, fixture.store.lockErrAt = boom, 1
	if err := fixture.runner.recordLimitFailure(context.Background(), "a1b2c3d4e5", "apply"); !errors.Is(err, boom) {
		t.Fatalf("lock error = %v, want boom", err)
	}
	fixture = newRunFixture(t)
	fixture.store.appendErr = boom
	if err := fixture.runner.recordLimitFailure(context.Background(), "a1b2c3d4e5", "apply"); !errors.Is(err, boom) {
		t.Fatalf("append error = %v, want boom", err)
	}
	fixture = newRunFixture(t)
	if err := fixture.runner.recordLimitFailure(context.Background(), "a1b2c3d4e5", "apply"); err != nil {
		t.Fatalf("recordLimitFailure error: %v", err)
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "jail.limit" {
		t.Errorf("events = %+v", fixture.store.events)
	}
}

func TestLimitHelpers(t *testing.T) {
	if got := overlayResources(jail.ResourceConfig{CPUs: "1"},
		jail.ResourceConfig{CPUs: "2", CPUSetCPUs: "0", Memory: "256m", MemorySwap: "512m", PidsLimit: 8}); got !=
		(jail.ResourceConfig{CPUs: "2", CPUSetCPUs: "0", Memory: "256m", MemorySwap: "512m", PidsLimit: 8}) {
		t.Errorf("overlayResources = %+v", got)
	}
	base := jail.ResourceConfig{CPUs: "1"}
	if got := overlayResources(base, jail.ResourceConfig{}); got != base {
		t.Errorf("empty overlay = %+v", got)
	}
	if canonical, err := validateResourceLimits(nil, jail.ResourceConfig{}); err != nil ||
		canonical != (limits.CanonicalLimits{}) {
		t.Errorf("empty validate = %+v, %v", canonical, err)
	}
	if _, err := validateResourceLimits(nil, jail.ResourceConfig{CPUs: "1"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("nil controller error = %v", err)
	}
	boom := errors.New("validate failed")
	controller := &fakeLimitsController{validateHook: func(jail.ResourceConfig) (limits.CanonicalLimits, error) {
		return limits.CanonicalLimits{}, boom
	}}
	if _, err := validateResourceLimits(controller, jail.ResourceConfig{CPUs: "1"}); !errors.Is(err, boom) {
		t.Errorf("validate hook error = %v", err)
	}
	_, _, err := prepareRunLimits(&fakeLimitsController{},
		RunOptions{Resources: jail.ResourceConfig{CPUs: "0"}})
	if !errors.Is(err, limits.ErrInvalidLimit) {
		t.Errorf("prepareRunLimits resource error = %v", err)
	}
	if _, _, err := prepareRunLimits(nil, RunOptions{RestartPolicy: "bad"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("prepareRunLimits restart error = %v", err)
	}
	if canonical, policy, err := prepareRunLimits(nil, RunOptions{}); err != nil ||
		canonical != (limits.CanonicalLimits{}) || policy != jail.RestartNo {
		t.Errorf("prepareRunLimits empty = %+v, %q, %v", canonical, policy, err)
	}
	fixture := newRunFixture(t)
	if err := fixture.runner.applyStartLimits(context.Background(), &runPlan{}); err != nil {
		t.Errorf("empty applyStartLimits error = %v", err)
	}
	plan := runPlan{resourceLimits: limits.CanonicalLimits{CPUs: "1"}}
	if err := fixture.runner.applyStartLimits(context.Background(), &plan); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("nil controller applyStartLimits error = %v", err)
	}
}

func TestWithLimitsConfiguresServices(t *testing.T) {
	controller := &fakeLimitsController{}
	fixture := newRunFixture(t)
	if fixture.runner.WithLimits(controller).limits != controller {
		t.Error("Runner.WithLimits did not store the controller")
	}
	service := NewLifecycle(&stubReconciler{}, &fakeRunJail{}, &fakeRunStore{})
	if service.WithLimits(controller).limits != controller {
		t.Error("LifecycleService.WithLimits did not store the controller")
	}
}

func TestMarkExitedClearsAppliedLimits(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.jails.Jails = []jail.Jail{{ID: "a1b2c3d4e5", Name: "demo", State: jail.StateRunning,
		AppliedResources: jail.ResourceConfig{CPUs: "1"}}}
	record, err := fixture.runner.markExited(context.Background(), fixture.store.jails.Jails[0], 0)
	if err != nil || record.AppliedResources != (jail.ResourceConfig{}) {
		t.Errorf("markExited = %+v, %v", record, err)
	}
}
