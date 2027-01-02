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

func newRunningFixture(t *testing.T, mutate func(*runFixture)) (*runFixture, jail.Jail) {
	t.Helper()
	fixture, _ := newStartFixture(t, mutate)
	started, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	if len(started) != 1 {
		t.Fatalf("started = %+v", started)
	}
	return fixture, started[0]
}

func TestRestartRunningJailAppliesSignalsAndRestarts(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	restarted, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
	if err != nil {
		t.Fatalf("Restart error: %v", err)
	}
	if len(restarted) != 1 || restarted[0].State != jail.StateRunning || restarted[0].JID != 7 {
		t.Fatalf("restarted = %+v", restarted)
	}
	if fixture.jails.execCalls != 1 || strings.Join(fixture.jails.execCommand, " ") != "/bin/kill -TERM -1" {
		t.Errorf("kill exec = %d %v", fixture.jails.execCalls, fixture.jails.execCommand)
	}
	if fixture.jails.starts != 2 || len(fixture.addresses.adds) != 2 || len(fixture.addresses.removes) != 1 {
		t.Errorf(
			"host operations starts=%d adds=%v removes=%v",
			fixture.jails.starts,
			fixture.addresses.adds,
			fixture.addresses.removes,
		)
	}
	if fixture.redirects.removes != 1 {
		t.Errorf("redirect removes = %d, want 1", fixture.redirects.removes)
	}
	vnet := jail.Jail{ID: "a1b2c3d4e5", NetworkMode: jail.NetworkModeVNET}
	if err := fixture.runner.removeRestartNetwork(context.Background(), vnet); err != nil ||
		fixture.redirects.removes != 1 {
		t.Fatalf("VNET restart network error=%v redirect removes=%d", err, fixture.redirects.removes)
	}
	if fixture.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf("saved state = %+v", fixture.store.savedJails.Jails[0])
	}
	events := fixture.store.events
	if len(events) < 3 {
		t.Fatalf("events = %+v", events)
	}
	last := events[len(events)-3:]
	if last[0].Action != "jail.stop" || last[1].Action != "jail.start" || last[2].Action != "jail.restart" {
		t.Errorf("events = %+v", events)
	}
}

func TestRestartSignalPrecedence(t *testing.T) {
	cases := []struct {
		name       string
		record     string
		image      string
		explicit   string
		wantSignal string
	}{
		{name: "record signal", record: "SIGQUIT", image: "SIGUSR1", wantSignal: "-QUIT"},
		{name: "image signal", image: "SIGUSR1", wantSignal: "-USR1"},
		{name: "default", wantSignal: "-TERM"},
		{name: "explicit", record: "SIGQUIT", image: "SIGUSR1", explicit: "term", wantSignal: "-TERM"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, _ := newRunningFixture(t, nil)
			fixture.store.jails.Jails[0].StopSignal = testCase.record
			fixture.store.images.Images[0].Config.StopSignal = testCase.image
			options := RestartOptions{}
			if testCase.explicit != "" {
				options.Signal = testCase.explicit
			}
			if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, options); err != nil {
				t.Fatalf("Restart error: %v", err)
			}
			if strings.Join(fixture.jails.execCommand, " ") != "/bin/kill "+testCase.wantSignal+" -1" {
				t.Errorf("exec = %v, want %s", fixture.jails.execCommand, testCase.wantSignal)
			}
		})
	}
}

func TestRestartRunControlAndTimeoutRemaining(t *testing.T) {
	fixture, _ := newRunningFixture(t, func(f *runFixture) {
		f.options.RuntimeMode = jail.RuntimeRunControl
		f.options.Command = nil
	})
	if _, err := fixture.runner.Restart(context.Background(), []string{"demo"},
		RestartOptions{Signal: "SIGINT", Timeout: 2 * time.Second}); err != nil {
		t.Fatalf("Restart error: %v", err)
	}
	if fixture.jails.stopCalls != 1 || fixture.jails.stopSignal != "SIGINT" ||
		fixture.jails.stopTimeout != 2*time.Second {
		t.Errorf(
			"stop calls=%d signal=%q timeout=%v",
			fixture.jails.stopCalls,
			fixture.jails.stopSignal,
			fixture.jails.stopTimeout,
		)
	}
	if fixture.jails.execCalls != 0 {
		t.Errorf("run-control used exec kill: %d", fixture.jails.execCalls)
	}

	slow, _ := newRunningFixture(t, func(f *runFixture) {
		f.options.RuntimeMode = jail.RuntimeRunControl
		f.options.Command = nil
	})
	current := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	slow.runner.now = func() time.Time { return current }
	slow.jails.stopFunc = func(context.Context, string, string, time.Duration) error {
		current = current.Add(5 * time.Second)
		return nil
	}
	if _, err := slow.runner.Restart(context.Background(), []string{"demo"},
		RestartOptions{Timeout: 2 * time.Second}); err != nil {
		t.Fatalf("slow Restart error: %v", err)
	}
	if slow.jails.stopCalls != 1 || slow.jails.stopTimeout != 2*time.Second {
		t.Errorf("slow stop calls=%d timeout=%v", slow.jails.stopCalls, slow.jails.stopTimeout)
	}
}

func TestRestartForcesAfterTimeout(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	current := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	fixture.runner.now = func() time.Time { return current }
	fixture.runner.sleep = func(d time.Duration) { current = current.Add(d) }
	fixture.runner.pollInterval = time.Second
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		if fixture.jails.stopCalls == 0 {
			return []jail.Runtime{{JID: 7, Name: "demo"}}, nil
		}
		return nil, nil
	}
	restarted, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{Timeout: time.Second})
	if err != nil {
		t.Fatalf("Restart error: %v", err)
	}
	if len(restarted) != 1 || restarted[0].State != jail.StateRunning {
		t.Errorf("restarted = %+v", restarted)
	}
	if fixture.jails.stopCalls != 1 || fixture.jails.stopSignal != "SIGKILL" || fixture.jails.execCalls != 2 {
		t.Errorf(
			"force stops=%d signal=%q exec=%d",
			fixture.jails.stopCalls,
			fixture.jails.stopSignal,
			fixture.jails.execCalls,
		)
	}
	foundStop := false
	for _, event := range fixture.store.events {
		if event.Action == "jail.stop" {
			foundStop = event.Outcome == state.OutcomeWarning && event.Detail["forced"] == true
		}
	}
	if !foundStop {
		t.Errorf("forced stop event missing: %+v", fixture.store.events)
	}
}

func TestRestartReportsForceTimeout(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	current := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	fixture.runner.now = func() time.Time { return current }
	fixture.runner.sleep = func(d time.Duration) { current = current.Add(d) }
	fixture.runner.pollInterval = time.Second
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 7, Name: "demo"}}, nil
	}
	_, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{Timeout: time.Second})
	if !errors.Is(err, ErrStopTimeout) {
		t.Fatalf("Restart error = %v, want ErrStopTimeout", err)
	}
	if fixture.jails.starts != 1 || fixture.store.jails.Jails[0].State != jail.StateRunning {
		t.Errorf(
			"failed restart mutated state: starts=%d state=%q",
			fixture.jails.starts,
			fixture.store.jails.Jails[0].State,
		)
	}
}

func TestRestartValidationAndEligibility(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	if _, err := fixture.runner.Restart(context.Background(), nil, RestartOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("empty refs error = %v", err)
	}
	if _, err := fixture.runner.Restart(context.Background(), []string{"demo"},
		RestartOptions{Timeout: -time.Second}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("negative timeout error = %v", err)
	}
	if _, err := fixture.runner.Restart(context.Background(), []string{"demo"},
		RestartOptions{Signal: "BOGUS"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid signal error = %v", err)
	}
	if len(fixture.addresses.removes) != 0 || fixture.jails.execCalls != 0 {
		t.Error("validation failure mutated host")
	}
	if _, err := fixture.runner.Restart(context.Background(), []string{"missing"}, RestartOptions{}); !errors.Is(
		err,
		ErrJailNotFound,
	) {
		t.Fatalf("missing error = %v", err)
	}
	duplicate := fixture.store.jails.Jails[0]
	duplicate.ID = "bbbbbbbbbb"
	fixture.store.jails.Jails = append(fixture.store.jails.Jails, duplicate)
	if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
		err,
		ErrJailAmbiguous,
	) {
		t.Fatalf("ambiguous error = %v", err)
	}

	for _, wrong := range []jail.State{
		jail.StatePaused, jail.StateExited, jail.StateError, jail.StatePartial, jail.StateCreating,
	} {
		t.Run(string(wrong), func(t *testing.T) {
			fixture, _ := newStartFixture(t, nil)
			fixture.store.jails.Jails[0].State = wrong
			if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
				err,
				ErrJailNotRestartable,
			) {
				t.Fatalf("Restart error = %v, want ErrJailNotRestartable", err)
			}
			if fixture.jails.starts != 0 || fixture.jails.execCalls != 0 {
				t.Error("ineligible restart mutated host")
			}
		})
	}
}

func TestRestartStoppedTargetStarts(t *testing.T) {
	fixture, _ := newStartFixture(t, nil)
	restarted, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
	if err != nil {
		t.Fatalf("Restart error: %v", err)
	}
	if len(restarted) != 1 || restarted[0].State != jail.StateRunning {
		t.Fatalf("restarted = %+v", restarted)
	}
	if fixture.jails.execCalls != 0 || fixture.jails.stopCalls != 0 {
		t.Errorf("stopped restart sent stop signals: exec=%d stop=%d", fixture.jails.execCalls, fixture.jails.stopCalls)
	}
	if fixture.jails.starts != 1 {
		t.Errorf("starts = %d, want 1", fixture.jails.starts)
	}
}

func TestRestartMultipleTargetsAndContinue(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	restarted, err := fixture.runner.Restart(context.Background(), []string{"demo", "missing"}, RestartOptions{})
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("Restart error = %v, want missing", err)
	}
	if len(restarted) != 1 || restarted[0].State != jail.StateRunning {
		t.Errorf("restarted = %+v", restarted)
	}
}

func TestRestartReportsReconcileAndImageFailuresBeforeStop(t *testing.T) {
	boom := errors.New("boom")
	t.Run("reconcile", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.runner.WithReconciler(&stubReconciler{err: boom})
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			boom,
		) {
			t.Fatalf("Restart error = %v, want boom", err)
		}
	})
	t.Run("missing image", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.store.images.Images = nil
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			ErrImageNotRegistered,
		) {
			t.Fatalf("Restart error = %v, want ErrImageNotRegistered", err)
		}
		if fixture.jails.execCalls != 0 || fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Error("image failure stopped the running jail")
		}
	})
	t.Run("invalid record signal", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.store.jails.Jails[0].StopSignal = "BOGUS"
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Fatalf("Restart error = %v, want ErrInvalidOptions", err)
		}
		if fixture.jails.execCalls != 0 {
			t.Error("invalid signal reached the host")
		}
	})
	t.Run("invalid image signal", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.store.images.Images[0].Config.StopSignal = "BOGUS"
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Fatalf("Restart error = %v, want ErrInvalidOptions", err)
		}
	})
}

func TestRestartStartFailureLeavesStoppedRecord(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	fixture.datasets.mounted = "no"
	_, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
	if err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("Restart error = %v, want not mounted", err)
	}
	if fixture.store.jails.Jails[0].State != jail.StateStopped || fixture.jails.starts != 1 {
		t.Errorf(
			"state=%q starts=%d, want stopped and no restart start",
			fixture.store.jails.Jails[0].State,
			fixture.jails.starts,
		)
	}
}

func TestRestartStopFailureBranches(t *testing.T) {
	boom := errors.New("boom")
	t.Run("list", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.jails.listErr = boom
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			boom,
		) {
			t.Fatalf("Restart error = %v, want boom", err)
		}
		if fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Error("stop list failure changed parked state")
		}
	})
	t.Run("redirects", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.redirects.removeErr = boom
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			boom,
		) {
			t.Fatalf("Restart error = %v, want boom", err)
		}
		if fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Error("redirect cleanup failure changed state")
		}
	})
	t.Run("address", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.addresses.removeErr = boom
		if _, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{}); !errors.Is(
			err,
			boom,
		) {
			t.Fatalf("Restart error = %v, want boom", err)
		}
		if fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Error("address cleanup failure changed state")
		}
	})
	t.Run("network defaults", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		if err := fixture.runner.removeRestartNetwork(context.Background(), jail.Jail{}); err != nil {
			t.Fatalf("empty removeRestartNetwork error: %v", err)
		}
		fixture.runner.addresses = nil
		if err := fixture.runner.removeRestartNetwork(context.Background(), jail.Jail{Address: "10.0.0.2"}); err != nil {
			t.Fatalf("nil address manager error: %v", err)
		}
		fixture, _ = newRunningFixture(t, nil)
		fixture.runner.defaults.Subnet = "bad"
		if err := fixture.runner.removeRestartNetwork(context.Background(), jail.Jail{Address: "10.0.0.2"}); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Fatalf("bad subnet error = %v, want ErrInvalidOptions", err)
		}
	})
}

func TestMarkRestartStoppedBranches(t *testing.T) {
	boom := errors.New("boom")
	target := func(f *runFixture) jail.Jail {
		f.store.jails.Jails[0].State = jail.StateRunning
		return f.store.jails.Jails[0]
	}
	t.Run("lock", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		fixture.store.lockErrAt = fixture.store.lockCalls + 1
		fixture.store.lockErr = boom
		if _, err := fixture.runner.markRestartStopped(context.Background(), rec, false); !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
	})
	t.Run("load", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		fixture.store.loadJailsAt = map[int]error{fixture.store.lockCalls + 1: boom}
		if _, err := fixture.runner.markRestartStopped(context.Background(), rec, false); !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
	})
	t.Run("save", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		fixture.store.saveJailsErr = boom
		if _, err := fixture.runner.markRestartStopped(context.Background(), rec, false); !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
	})
	t.Run("event", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		fixture.store.appendErr = boom
		if _, err := fixture.runner.markRestartStopped(context.Background(), rec, false); !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		fixture.store.jails.Jails = nil
		if _, err := fixture.runner.markRestartStopped(context.Background(), rec, false); !errors.Is(err, ErrJailNotFound) {
			t.Fatalf("error = %v, want ErrJailNotFound", err)
		}
	})
	t.Run("other record untouched", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		rec := target(fixture)
		other := jail.Jail{ID: "ffffffffff", Name: "other", State: jail.StateRunning}
		fixture.store.jails.Jails = []jail.Jail{other, rec}
		stopped, err := fixture.runner.markRestartStopped(context.Background(), rec, true)
		if err != nil || stopped.State != jail.StateStopped {
			t.Fatalf("markRestartStopped = %+v, %v", stopped, err)
		}
		if fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Error("other record changed")
		}
	})
}

func TestEffectiveRestartSignalBranches(t *testing.T) {
	cases := []struct {
		explicit, record, image string
		want                    string
		wantErr                 bool
	}{
		{want: "SIGTERM"},
		{record: "quit", want: "SIGQUIT"},
		{image: "15", want: "15"},
		{explicit: "int", record: "SIGQUIT", want: "SIGINT"},
		{explicit: "BOGUS", wantErr: true},
		{record: "BOGUS", wantErr: true},
		{image: "BOGUS", wantErr: true},
	}
	for _, testCase := range cases {
		got, err := effectiveRestartSignal(testCase.explicit, testCase.record, testCase.image)
		if testCase.wantErr {
			if !errors.Is(err, ErrInvalidOptions) {
				t.Errorf("effectiveRestartSignal(%q,%q,%q) error = %v, want ErrInvalidOptions",
					testCase.explicit, testCase.record, testCase.image, err)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("effectiveRestartSignal(%q,%q,%q) = %q, %v; want %q",
				testCase.explicit, testCase.record, testCase.image, got, err, testCase.want)
		}
	}
}

func TestRestartReportsListFailureAfterForce(t *testing.T) {
	fixture, _ := newRunningFixture(t, nil)
	current := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	fixture.runner.now = func() time.Time { return current }
	fixture.runner.sleep = func(d time.Duration) { current = current.Add(d) }
	fixture.runner.pollInterval = time.Second
	boom := errors.New("list after force")
	fixture.jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		if fixture.jails.stopCalls == 0 {
			return []jail.Runtime{{JID: 7, Name: "demo"}}, nil
		}
		return nil, boom
	}
	if _, err := fixture.runner.Restart(context.Background(), []string{"demo"},
		RestartOptions{Timeout: time.Second}); !errors.Is(err, boom) {
		t.Fatalf("Restart error = %v, want boom", err)
	}
}
