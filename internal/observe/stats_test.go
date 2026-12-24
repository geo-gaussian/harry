package observe

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

type statsFakeJail struct {
	jail.Manager
	list   []jail.Runtime
	err    error
	onList func()
}

func (f *statsFakeJail) List(context.Context) ([]jail.Runtime, error) {
	if f.onList != nil {
		f.onList()
	}
	return f.list, f.err
}

type statsFuncRunner struct {
	runner.CommandRunner
	run func(ctx context.Context, name string, args ...string) (runner.Result, error)
}

func (r statsFuncRunner) Run(ctx context.Context, name string, args ...string) (runner.Result, error) {
	return r.run(ctx, name, args...)
}

func statsRecord(id, name string, current jail.State) jail.Jail {
	return jail.Jail{
		ID: id, Name: name, State: current,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo, JID: 7,
	}
}

func newStatsFixture(t *testing.T, records []jail.Jail, jails *statsFakeJail, responses ...runner.Response) (*StatsReader, *runner.FakeRunner) {
	t.Helper()
	store := &logTestStore{file: state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: records}}
	fake := runner.NewFake(responses...)
	return NewStatsReader(store, jails, fake), fake
}

func TestStatsSelectsOrdersSamplesAndShowsLimits(t *testing.T) {
	web := statsRecord("aaaaaaaaaa", "web", jail.StateRunning)
	web.AppliedResources = jail.ResourceConfig{CPUs: "1.5", Memory: "128m", PidsLimit: 32}
	db := statsRecord("bbbbbbbbbb", "db", jail.StateRunning)
	old := statsRecord("cccccccccc", "old", jail.StateStopped)
	old.Resources = jail.ResourceConfig{CPUs: "2", Memory: "64m", PidsLimit: 10}
	records := []jail.Jail{db, old, web}
	jails := &statsFakeJail{list: []jail.Runtime{{Name: "web", JID: 7}, {Name: "db", JID: 8}}}

	reader, fake := newStatsFixture(t, records, jails,
		runner.Response{Stdout: []byte("1.5 100\n2.5 200\n")},
		runner.Response{Stdout: []byte("0.5 50\n")},
	)
	got, err := reader.Stats(context.Background(), nil, false)
	if err != nil {
		t.Fatalf("Stats error: %v", err)
	}
	if len(got) != 2 || got[0].Name != "web" || got[1].Name != "db" {
		t.Fatalf("running stats = %+v", got)
	}
	wantWeb := StatsRecord{ID: "aaaaaaaaaa", Name: "web", State: "running",
		CPU: ResourceValue{Usage: "4.00%", Limit: "1.5"}, Memory: ResourceValue{Usage: "300K", Limit: "128m"},
		Processes: ResourceValue{Usage: "2", Limit: "32"}}
	if !reflect.DeepEqual(got[0], wantWeb) {
		t.Errorf("web = %+v, want %+v", got[0], wantWeb)
	}
	if got[1].CPU.Usage != "0.50%" || got[1].Memory.Usage != "50K" || got[1].Processes.Usage != "1" ||
		got[1].CPU.Limit != Unavailable || got[1].Memory.Limit != Unavailable || got[1].Processes.Limit != Unavailable {
		t.Errorf("db = %+v", got[1])
	}
	if calls := fake.Calls(); len(calls) != 2 || calls[0].Name != "/bin/ps" ||
		strings.Join(calls[0].Args, " ") != "-J 7 -o %cpu= -o rss=" {
		t.Errorf("ps calls = %+v", calls)
	}

	reader, fake = newStatsFixture(t, records, jails, runner.Response{Stdout: []byte("1 2\n")})
	got, err = reader.Stats(context.Background(), []string{"old", "web"}, false)
	if err != nil {
		t.Fatalf("named Stats error: %v", err)
	}
	if len(got) != 2 || got[0].Name != "old" || got[1].Name != "web" {
		t.Fatalf("named order = %+v", got)
	}
	if got[0].State != "stopped" || got[0].CPU.Usage != Unavailable || got[0].CPU.Limit != "2" ||
		got[0].Memory.Limit != "64m" || got[0].Processes.Limit != "10" {
		t.Errorf("stopped stats = %+v", got[0])
	}
	if len(fake.Calls()) != 1 {
		t.Errorf("stopped target queried the host: %+v", fake.Calls())
	}

	reader, _ = newStatsFixture(t, records, jails,
		runner.Response{Stdout: []byte("1 2\n")}, runner.Response{Stdout: []byte("1 2\n")})
	got, err = reader.Stats(context.Background(), nil, true)
	if err != nil {
		t.Fatalf("all Stats error: %v", err)
	}
	if len(got) != 3 || got[0].ID != "aaaaaaaaaa" || got[1].ID != "bbbbbbbbbb" || got[2].ID != "cccccccccc" {
		t.Fatalf("all stats = %+v", got)
	}
}

func TestStatsHandlesUnavailableDataAndErrors(t *testing.T) {
	record := statsRecord("aaaaaaaaaa", "web", jail.StateRunning)
	storeErr := &logTestStore{file: state.JailsFile{SchemaVersion: state.JailsSchemaVersion}, err: errors.New("load")}
	if _, err := NewStatsReader(storeErr, &statsFakeJail{}, runner.NewFake()).Stats(context.Background(), nil, false); err == nil {
		t.Fatal("store failure returned no error")
	}
	reader, _ := newStatsFixture(t, []jail.Jail{record}, &statsFakeJail{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reader.Stats(ctx, nil, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Stats error = %v", err)
	}
	if _, err := reader.Stats(context.Background(), []string{"missing"}, false); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("missing jail error = %v", err)
	}

	reader, _ = newStatsFixture(t, []jail.Jail{record}, &statsFakeJail{err: errors.New("jls")})
	got, err := reader.Stats(context.Background(), nil, false)
	if err != nil || len(got) != 1 || got[0].CPU.Usage != Unavailable || got[0].Memory.Usage != Unavailable || got[0].Processes.Usage != Unavailable {
		t.Fatalf("list failure stats = %+v, %v", got, err)
	}

	cancelCtx, cancelAfterList := context.WithCancel(context.Background())
	jails := &statsFakeJail{err: errors.New("jls"), onList: cancelAfterList}
	reader, _ = newStatsFixture(t, []jail.Jail{record}, jails)
	if _, err := reader.Stats(cancelCtx, nil, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list error = %v", err)
	}

	zero := record
	zero.JID = 0
	reader, _ = newStatsFixture(t, []jail.Jail{zero}, &statsFakeJail{list: []jail.Runtime{{Name: "web", JID: 0}}})
	got, err = reader.Stats(context.Background(), nil, false)
	if err != nil || got[0].CPU.Usage != Unavailable {
		t.Fatalf("zero JID stats = %+v, %v", got, err)
	}

	cancelSampleCtx, cancelSample := context.WithCancel(context.Background())
	cancelRunner := statsFuncRunner{run: func(context.Context, string, ...string) (runner.Result, error) {
		cancelSample()
		return runner.Result{}, errors.New("cancelled")
	}}
	reader = NewStatsReader(&logTestStore{file: state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{record}}},
		&statsFakeJail{list: []jail.Runtime{{Name: "web", JID: 7}}}, cancelRunner)
	if _, err := reader.Stats(cancelSampleCtx, nil, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sample error = %v", err)
	}
}

func TestStatsSampleRejectsBadHostOutput(t *testing.T) {
	cases := []struct {
		name     string
		jid      int
		run      func(ctx context.Context, name string, args ...string) (runner.Result, error)
		response runner.Response
	}{
		{name: "no JID"},
		{name: "runner error", jid: 1, run: func(context.Context, string, ...string) (runner.Result, error) {
			return runner.Result{}, errors.New("runner")
		}},
		{name: "non-zero exit", jid: 1, response: runner.Response{ExitCode: 1}},
		{name: "empty output", jid: 1},
		{name: "missing fields", jid: 1, response: runner.Response{Stdout: []byte("12\n")}},
		{name: "bad cpu", jid: 1, response: runner.Response{Stdout: []byte("bad 12\n")}},
		{name: "bad memory", jid: 1, response: runner.Response{Stdout: []byte("1 bad\n")}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var commandRunner runner.CommandRunner = runner.NewFake(testCase.response)
			if testCase.run != nil {
				commandRunner = statsFuncRunner{run: testCase.run}
			}
			reader := &StatsReader{runner: commandRunner, psBinary: "/bin/ps"}
			if _, err := reader.sample(context.Background(), testCase.jid); err == nil {
				t.Fatal("sample returned no error")
			}
		})
	}
}

func TestStatsLimitFallbackHelpers(t *testing.T) {
	if firstNonEmpty("", "value", Unavailable) != "value" || firstNonEmpty("", "") != Unavailable {
		t.Error("firstNonEmpty fallback mismatch")
	}
	if pidsLimit(jail.Jail{}) != Unavailable {
		t.Error("empty pids limit should be unavailable")
	}
}
