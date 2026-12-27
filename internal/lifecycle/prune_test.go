package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

type fakePruneRemover struct {
	byID    map[string]jail.Jail
	failIDs map[string]error
	calls   []string
}

func (f *fakePruneRemover) Remove(_ context.Context, ref string) (jail.Jail, error) {
	f.calls = append(f.calls, ref)
	if err := f.failIDs[ref]; err != nil {
		return jail.Jail{}, err
	}
	return f.byID[ref], nil
}

type actionPruneRemover struct {
	*fakePruneRemover
	action string
}

func (f *actionPruneRemover) removeWithAction(_ context.Context, ref, action string) (jail.Jail, error) {
	f.action = action
	f.calls = append(f.calls, ref)
	return f.byID[ref], nil
}

func pruneTestNow() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }

func pruneJail(id, name string, state jail.State, created time.Time, started bool, labels map[string]string) jail.Jail {
	record := jail.Jail{ID: id, Name: name, State: state, CreatedAt: created, Labels: labels}
	if started {
		when := created.Add(time.Minute)
		record.StartedAt = &when
	}
	return record
}

func newPruneFixture(records []jail.Jail) (*PruneService, *fakePruneRemover) {
	remover := &fakePruneRemover{byID: map[string]jail.Jail{}, failIDs: map[string]error{}}
	for _, record := range records {
		remover.byID[record.ID] = record
	}
	service := NewPrune(&opsReconciler{records: records}, remover)
	service.now = pruneTestNow
	return service, remover
}

func TestPruneSelectsEligibleStoppedJails(t *testing.T) {
	now := pruneTestNow()
	created := pruneJail("aaaaaaaaaa", "created", jail.StateStopped, now.Add(-2*time.Hour), false, nil)
	stopped := pruneJail("bbbbbbbbbb", "stopped", jail.StateStopped, now.Add(-time.Hour), true, nil)
	running := pruneJail("cccccccccc", "running", jail.StateRunning, now.Add(-3*time.Hour), true, nil)
	paused := pruneJail("dddddddddd", "paused", jail.StatePaused, now.Add(-3*time.Hour), true, nil)
	exited := pruneJail("eeeeeeeeee", "exited", jail.StateExited, now.Add(-3*time.Hour), true, nil)
	partial := pruneJail("ffffffffff", "partial", jail.StatePartial, now.Add(-3*time.Hour), false, nil)
	service, remover := newPruneFixture([]jail.Jail{created, stopped, running, paused, exited, partial})
	report, err := service.Prune(context.Background(), PruneOptions{Force: true})
	if err != nil {
		t.Fatalf("Prune error: %v", err)
	}
	if len(report.Removed) != 2 || report.Removed[0].ID != created.ID || report.Removed[1].ID != stopped.ID ||
		len(report.Failed) != 0 || strings.Join(remover.calls, ",") != created.ID+","+stopped.ID {
		t.Errorf("report=%+v calls=%v", report, remover.calls)
	}

	actionRemover := &actionPruneRemover{fakePruneRemover: remover}
	actionService := NewPrune(&opsReconciler{records: []jail.Jail{created}}, actionRemover)
	if _, err := actionService.Prune(context.Background(), PruneOptions{Force: true}); err != nil {
		t.Fatalf("action prune error: %v", err)
	}
	if actionRemover.action != "jail.prune" {
		t.Errorf("prune action = %q", actionRemover.action)
	}
}

func TestPruneRemoverUsesPruneEventAction(t *testing.T) {
	record := removeJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, _, _ := newRemoveFixture(record)
	if _, err := service.removeWithAction(context.Background(), record.ID, "jail.prune"); err != nil {
		t.Fatalf("removeWithAction error: %v", err)
	}
	if len(store.events) != 1 || store.events[0].Action != "jail.prune" {
		t.Errorf("events = %+v", store.events)
	}
}

func TestPrunePlanSelectsAndValidates(t *testing.T) {
	now := pruneTestNow()
	created := pruneJail("aaaaaaaaaa", "created", jail.StateStopped, now.Add(-2*time.Hour), false, nil)
	stopped := pruneJail("bbbbbbbbbb", "stopped", jail.StateStopped, now.Add(-time.Hour), true, nil)
	service, remover := newPruneFixture([]jail.Jail{created, stopped})
	planned, err := service.Plan(context.Background(), PruneOptions{Filter: "name=created"})
	if err != nil || len(planned) != 1 || planned[0].ID != created.ID || len(remover.calls) != 0 {
		t.Fatalf("Plan = %+v, %v calls=%v", planned, err, remover.calls)
	}
	if _, err := service.Plan(context.Background(), PruneOptions{Filter: "bad"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("Plan invalid filter error = %v", err)
	}
	boom := errors.New("reconcile")
	failing := NewPrune(&opsReconciler{err: boom}, remover)
	if _, err := failing.Plan(context.Background(), PruneOptions{}); !errors.Is(err, boom) {
		t.Errorf("Plan reconcile error = %v", err)
	}
}

func TestPruneFilters(t *testing.T) {
	now := pruneTestNow()
	created := pruneJail(
		"aaaaaaaaaa",
		"created",
		jail.StateStopped,
		now.Add(-2*time.Hour),
		false,
		map[string]string{"env": "dev", "role": "web"},
	)
	stopped := pruneJail(
		"bbbbbbbbbb",
		"stopped",
		jail.StateStopped,
		now.Add(-time.Hour),
		true,
		map[string]string{"env": "prod"},
	)
	records := []jail.Jail{created, stopped}
	cases := []struct {
		filter string
		want   []string
	}{
		{"", []string{created.ID, stopped.ID}},
		{"until=90m", []string{created.ID}},
		{"until=2026-12-24T10:30:00Z", []string{created.ID}},
		{"until=2026-12-24", []string{}},
		{"name=created", []string{created.ID}},
		{"state=created", []string{created.ID}},
		{"state=stopped", []string{stopped.ID}},
		{"label=env=dev", []string{created.ID}},
		{"label=env", []string{created.ID, stopped.ID}},
		{"label=missing", []string{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.filter, func(t *testing.T) {
			service, remover := newPruneFixture(records)
			report, err := service.Prune(context.Background(), PruneOptions{Force: true, Filter: testCase.filter})
			if err != nil {
				t.Fatalf("Prune error: %v", err)
			}
			got := make([]string, 0, len(report.Removed))
			for _, record := range report.Removed {
				got = append(got, record.ID)
			}
			if strings.Join(got, ",") != strings.Join(testCase.want, ",") {
				t.Errorf("removed = %v, want %v", got, testCase.want)
			}
			if len(remover.calls) != len(testCase.want) {
				t.Errorf("calls = %v", remover.calls)
			}
		})
	}

	invalid := []string{
		" env=dev", "env=dev\n", "env", "=dev", "env=", "unknown=dev", "until=nope",
		"until=0s", "until=-1h", "name=bad name", "state=running", "label=", "label==dev",
	}
	for _, filter := range invalid {
		service, _ := newPruneFixture(records)
		if _, err := service.Prune(context.Background(), PruneOptions{Force: true, Filter: filter}); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Errorf("filter %q error = %v, want ErrInvalidOptions", filter, err)
		}
	}
	for _, input := range []string{"2026-12-24T12:00:00Z", "2026-12-24T12:00:00.5Z", "2026-12-24", "1h"} {
		if _, err := parsePruneUntil(input, now); err != nil {
			t.Errorf("parsePruneUntil(%q) error: %v", input, err)
		}
	}
	if _, err := parsePruneUntil("bad", now); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("parsePruneUntil bad error = %v", err)
	}
}

func TestPruneConfirmationAndErrors(t *testing.T) {
	now := pruneTestNow()
	created := pruneJail("aaaaaaaaaa", "created", jail.StateStopped, now.Add(-2*time.Hour), false, nil)
	stopped := pruneJail("bbbbbbbbbb", "stopped", jail.StateStopped, now.Add(-time.Hour), true, nil)
	service, remover := newPruneFixture([]jail.Jail{created, stopped})
	if _, err := service.Prune(context.Background(), PruneOptions{Filter: "bad"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid non-interactive filter error = %v", err)
	}
	if _, err := service.Prune(context.Background(), PruneOptions{}); !errors.Is(err, ErrPruneConfirmationRequired) {
		t.Fatalf("non-interactive prune error = %v", err)
	}
	if _, err := service.Prune(context.Background(), PruneOptions{Interactive: true}); !errors.Is(
		err,
		ErrPruneConfirmationRequired,
	) {
		t.Fatalf("missing confirm error = %v", err)
	}
	boom := errors.New("boom")
	service, remover = newPruneFixture([]jail.Jail{created})
	if _, err := service.Prune(context.Background(), PruneOptions{
		Interactive: true,
		Confirm:     func(context.Context, []jail.Jail) (bool, error) { return false, boom },
	}); !errors.Is(err, boom) || len(remover.calls) != 0 {
		t.Fatalf("confirm error = %v calls=%v", err, remover.calls)
	}
	var confirmed []jail.Jail
	report, err := service.Prune(context.Background(), PruneOptions{
		Interactive: true,
		Confirm: func(_ context.Context, targets []jail.Jail) (bool, error) {
			confirmed = append([]jail.Jail(nil), targets...)
			return false, nil
		},
	})
	if err != nil || len(report.Removed) != 0 || len(confirmed) != 1 || len(remover.calls) != 0 {
		t.Errorf("declined report=%+v confirmed=%v calls=%v err=%v", report, confirmed, remover.calls, err)
	}
	confirmed = nil
	report, err = service.Prune(context.Background(), PruneOptions{
		Interactive: true,
		Confirm: func(_ context.Context, targets []jail.Jail) (bool, error) {
			confirmed = append([]jail.Jail(nil), targets...)
			return true, nil
		},
	})
	if err != nil || len(report.Removed) != 1 || len(confirmed) != 1 {
		t.Errorf("confirmed report=%+v confirmed=%v err=%v", report, confirmed, err)
	}

	service, remover = newPruneFixture([]jail.Jail{created, stopped})
	remover.failIDs[created.ID] = boom
	report, err = service.Prune(context.Background(), PruneOptions{Force: true})
	if !errors.Is(err, boom) || len(report.Removed) != 1 || report.Removed[0].ID != stopped.ID ||
		len(report.Failed) != 1 || report.Failed[0] != created.ID || len(remover.calls) != 2 {
		t.Errorf("partial report=%+v calls=%v err=%v", report, remover.calls, err)
	}

	service, remover = newPruneFixture([]jail.Jail{pruneJail("cccccccccc", "running", jail.StateRunning, now, true, nil)})
	report, err = service.Prune(context.Background(), PruneOptions{Force: true})
	if err != nil || len(report.Removed) != 0 || len(remover.calls) != 0 {
		t.Errorf("empty prune report=%+v calls=%v err=%v", report, remover.calls, err)
	}
	service = NewPrune(&opsReconciler{err: boom}, remover)
	if _, err := service.Prune(context.Background(), PruneOptions{Force: true}); !errors.Is(err, boom) {
		t.Errorf("reconcile error = %v", err)
	}
}
