package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

var stopNow = time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)

func stopJail(id, name string, state jail.State) jail.Jail {
	return jail.Jail{ID: id, Name: name, State: state, JID: 4, RuntimeMode: jail.RuntimeEntryPoint}
}

func newStopFixture(record jail.Jail) (*StopService, *fakeRunStore, *fakeRunJail, *stubReconciler) {
	store := &fakeRunStore{jails: state.JailsFile{
		SchemaVersion: state.SchemaVersion,
		Jails:         []jail.Jail{record},
	}}
	jails := &fakeRunJail{}
	reconciler := &stubReconciler{records: []jail.Jail{record}}
	service := NewStop(reconciler, jails, &fakeRunZFS{}, store, &fakeNetworkRelease{})
	service.now = func() time.Time { return stopNow }
	service.sleep = func(time.Duration) {}
	return service, store, jails, reconciler
}

func TestStopStopsRunningJail(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, jails, _ := newStopFixture(record)

	stopped, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "SIGTERM", Timeout: time.Second})
	if err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if stopped.State != jail.StateStopped || stopped.JID != 0 {
		t.Errorf("stopped = %+v", stopped)
	}
	if jails.stopCalls != 0 {
		t.Errorf("stop calls = %d, want 0 for an entry-point signal", jails.stopCalls)
	}
	if jails.execCalls != 1 || strings.Join(jails.execCommand, " ") != "/bin/kill -TERM -1" {
		t.Errorf("graceful signal = %d %v", jails.execCalls, jails.execCommand)
	}
	if store.jailsSaves != 1 || store.appends != 1 {
		t.Errorf("saves=%d appends=%d", store.jailsSaves, store.appends)
	}
	if store.events[0].Action != "jail.stop" || store.events[0].Outcome != state.OutcomeSuccess {
		t.Errorf("event = %+v", store.events[0])
	}
	if store.events[0].Detail["forced"] != false {
		t.Errorf("forced = %v", store.events[0].Detail["forced"])
	}
}

func TestStopUsesDefaults(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, _ := newStopFixture(record)

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if jails.execCalls != 1 || strings.Join(jails.execCommand, " ") != "/bin/kill -TERM -1" {
		t.Errorf("graceful signal = %d %v", jails.execCalls, jails.execCommand)
	}
}

func TestStopIsIdempotentForStoppedJail(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateStopped)
	service, store, jails, _ := newStopFixture(record)

	got, err := service.Stop(context.Background(), "demo", StopOptions{})
	if err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if got.State != jail.StateStopped {
		t.Errorf("state = %q", got.State)
	}
	if jails.stopCalls != 0 || store.jailsSaves != 0 || store.appends != 0 {
		t.Errorf(
			"unexpected host/save work: stops=%d saves=%d appends=%d",
			jails.stopCalls,
			store.jailsSaves,
			store.appends,
		)
	}
}

func TestStopIsIdempotentForExitedJail(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateExited)
	service, _, jails, _ := newStopFixture(record)

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if jails.stopCalls != 0 {
		t.Errorf("stop calls = %d, want 0", jails.stopCalls)
	}
}

func TestStopRejectsNonRunningJail(t *testing.T) {
	for _, current := range []jail.State{jail.StatePartial, jail.StateError, jail.StateCreating} {
		t.Run(string(current), func(t *testing.T) {
			record := stopJail("a1b2c3d4e5", "demo", current)
			service, _, jails, _ := newStopFixture(record)

			if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, ErrJailNotRunning) {
				t.Fatalf("Stop error = %v, want ErrJailNotRunning", err)
			}
			if jails.stopCalls != 0 {
				t.Errorf("stop calls = %d, want 0", jails.stopCalls)
			}
		})
	}
}

func TestStopRejectsUnknownJail(t *testing.T) {
	service, _, _, _ := newStopFixture(stopJail("a1b2c3d4e5", "demo", jail.StateRunning))

	if _, err := service.Stop(context.Background(), "missing", StopOptions{}); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("Stop error = %v, want ErrJailNotFound", err)
	}
}

func TestStopRejectsAmbiguousReference(t *testing.T) {
	records := []jail.Jail{
		stopJail("same", "first", jail.StateRunning),
		stopJail("second", "same", jail.StateRunning),
	}
	store := &fakeRunStore{jails: state.JailsFile{SchemaVersion: state.SchemaVersion, Jails: records}}
	service := NewStop(&stubReconciler{records: records}, &fakeRunJail{}, &fakeRunZFS{}, store, &fakeNetworkRelease{})

	if _, err := service.Stop(context.Background(), "same", StopOptions{}); !errors.Is(err, ErrJailAmbiguous) {
		t.Fatalf("Stop error = %v, want ErrJailAmbiguous", err)
	}
}

func TestStopUnmountsEntryPointDevfs(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.Dataset = "zroot/harry/jails/a1b2c3d4e5"
	store := &fakeRunStore{jails: state.JailsFile{SchemaVersion: state.SchemaVersion, Jails: []jail.Jail{record}}}
	jails := &fakeRunJail{}
	datasets := &fakeRunZFS{mountpoint: "/zroot/harry/jails/a1b2c3d4e5"}
	service := NewStop(&stubReconciler{records: []jail.Jail{record}}, jails, datasets, store, &fakeNetworkRelease{})
	service.now = func() time.Time { return stopNow }
	service.sleep = func(time.Duration) {}

	if _, err := service.Stop(context.Background(), "demo",
		StopOptions{Signal: "SIGTERM", Timeout: time.Second}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if len(jails.unmounted) != 2 || jails.unmounted[0] != "/zroot/harry/jails/a1b2c3d4e5/dev" {
		t.Errorf("unmounted = %v, want stale devfs cleared", jails.unmounted)
	}
}

func TestStopReportsReconcileFailure(t *testing.T) {
	boom := errors.New("reconcile")
	service := NewStop(&stubReconciler{err: boom}, &fakeRunJail{}, &fakeRunZFS{}, &fakeRunStore{}, &fakeNetworkRelease{})

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, boom) {
		t.Fatalf("Stop error = %v, want boom", err)
	}
}

func TestStopReportsListFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, _ := newStopFixture(record)
	jails.listErr = errors.New("jls")

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("Stop returned no error")
	}
}

func TestStopIgnoresStopErrorWhenTheJailIsGone(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.RuntimeMode = jail.RuntimeRunControl
	service, _, jails, _ := newStopFixture(record)
	jails.stopErr = errors.New("already gone")

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
}

func TestStopForcesAfterTimeout(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, jails, _ := newStopFixture(record)
	service.pollInterval = time.Second
	now, sleep := stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		if jails.stopCalls < 1 {
			return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
		}
		return nil, nil
	}

	stopped, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "SIGTERM", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if stopped.State != jail.StateStopped {
		t.Errorf("state = %q", stopped.State)
	}
	if jails.stopCalls != 1 || jails.stopSignal != "SIGKILL" {
		t.Errorf("stop calls=%d signal=%q", jails.stopCalls, jails.stopSignal)
	}
	if jails.execCalls != 2 || strings.Join(jails.execCommand, " ") != "/bin/kill -KILL -1" {
		t.Errorf("exec calls=%d command=%v", jails.execCalls, jails.execCommand)
	}
	if store.events[0].Outcome != state.OutcomeWarning || store.events[0].Detail["forced"] != true {
		t.Errorf("event = %+v", store.events[0])
	}
}

func TestStopRunControlUsesTheRemainingWindow(t *testing.T) {
	for _, clean := range []time.Duration{4 * time.Second, 12 * time.Second} {
		t.Run(clean.String(), func(t *testing.T) {
			record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
			record.RuntimeMode = jail.RuntimeRunControl
			service, store, jails, _ := newStopFixture(record)
			service.pollInterval = time.Second
			clock := stopNow
			service.now = func() time.Time { return clock }
			service.sleep = func(duration time.Duration) { clock = clock.Add(duration) }
			jails.stopFunc = func(context.Context, string, string, time.Duration) error {
				if jails.stopCalls == 1 {
					clock = clock.Add(clean)
				}
				return nil
			}
			jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
				if clock.Before(stopNow.Add(14 * time.Second)) {
					return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
				}
				return nil, nil
			}

			stopped, err := service.Stop(
				context.Background(),
				"demo",
				StopOptions{Signal: "SIGTERM", Timeout: 10 * time.Second},
			)
			if err != nil {
				t.Fatalf("Stop error: %v", err)
			}
			if stopped.State != jail.StateStopped {
				t.Errorf("state = %q", stopped.State)
			}
			if jails.stopCalls != 2 {
				t.Errorf("stop calls = %d, want clean plus forced", jails.stopCalls)
			}
			if store.events[0].Detail["forced"] != true {
				t.Errorf("event = %+v, want forced", store.events[0])
			}
		})
	}
}

func TestStopReportsTimeout(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, _ := newStopFixture(record)
	service.pollInterval = time.Second
	now, sleep := stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
	}

	_, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "SIGTERM", Timeout: 2 * time.Second})
	if !errors.Is(err, ErrStopTimeout) {
		t.Fatalf("Stop error = %v, want ErrStopTimeout", err)
	}
}

func TestStopReportsLockFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.lockErr = errors.New("lock")

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("Stop returned no error")
	}
}

func TestStopReportsLoadFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.loadJailsAt = map[int]error{1: errors.New("load")}

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("Stop returned no error")
	}
}

func TestStopReportsSaveFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.saveJailsErr = errors.New("save")

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("Stop returned no error")
	}
}

func TestStopReportsEventFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.appendErr = errors.New("event")

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("Stop returned no error")
	}
}

func TestStopReportsMissingStateRecord(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.jails.Jails = nil

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("Stop error = %v, want ErrJailNotFound", err)
	}
}

func TestStopAllAttemptsEveryReference(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, _ := newStopFixture(record)

	err := service.StopAll(context.Background(), []string{"demo", "missing"}, StopOptions{})
	if err == nil {
		t.Fatal("StopAll returned no error")
	}
	if jails.execCalls != 1 {
		t.Errorf("signal calls = %d, want 1", jails.execCalls)
	}
}

func TestStopAllSucceeds(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, _, _ := newStopFixture(record)

	if err := service.StopAll(context.Background(), []string{"demo"}, StopOptions{}); err != nil {
		t.Fatalf("StopAll error: %v", err)
	}
}

func stopClock(start time.Time, step time.Duration) (func() time.Time, func(time.Duration)) {
	current := start
	return func() time.Time {
			now := current
			current = current.Add(step)
			return now
		}, func(duration time.Duration) {
			current = current.Add(duration)
		}
}

func TestStopSkipsOtherStateRecords(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	store.jails.Jails = []jail.Jail{
		stopJail("ffffffffff", "other", jail.StateRunning),
		record,
	}

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if store.jails.Jails[1].State != jail.StateStopped {
		t.Errorf("target state = %q, want stopped", store.jails.Jails[1].State)
	}
}

func TestStopReportsListFailureAfterForcing(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, jails, _ := newStopFixture(record)
	service.pollInterval = time.Second
	now, sleep := stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	boom := errors.New("jls")
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		if jails.stopCalls < 1 {
			return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
		}
		return nil, boom
	}

	_, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "SIGTERM", Timeout: 2 * time.Second})
	if !errors.Is(err, boom) {
		t.Fatalf("Stop error = %v, want boom", err)
	}
}

func TestSignalName(t *testing.T) {
	cases := map[string]string{
		"SIGTERM": "TERM",
		"sigint":  "INT",
		"KILL":    "KILL",
		"":        "TERM",
	}
	for input, want := range cases {
		if got := signalName(input); got != want {
			t.Errorf("signalName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestStopRunControlUsesJailStop(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.RuntimeMode = jail.RuntimeRunControl
	service, _, jails, _ := newStopFixture(record)

	if _, err := service.Stop(context.Background(), "demo",
		StopOptions{Signal: "SIGTERM", Timeout: time.Second}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if jails.stopCalls != 1 || jails.stopSignal != "SIGTERM" {
		t.Errorf("stop calls=%d signal=%q", jails.stopCalls, jails.stopSignal)
	}
	if jails.execCalls != 0 {
		t.Errorf("exec calls = %d, want 0", jails.execCalls)
	}
}

func TestStopReleasesNetwork(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, _, _, _ := newStopFixture(record)
	release := &fakeNetworkRelease{}
	service.release = release

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if release.calls != 1 || release.targets[0].ID != record.ID {
		t.Errorf("release calls=%d targets=%+v", release.calls, release.targets)
	}
}

func TestStopReportsReleaseFailure(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	service, store, _, _ := newStopFixture(record)
	boom := errors.New("release")
	service.release = &fakeNetworkRelease{err: boom}

	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, boom) {
		t.Fatalf("Stop error = %v, want boom", err)
	}
	if store.jails.Jails[0].State != jail.StateRunning {
		t.Errorf("state = %q, want running", store.jails.Jails[0].State)
	}
}
