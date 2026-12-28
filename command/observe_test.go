package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubLogService struct {
	ref    string
	opts   observe.LogOptions
	output string
	err    error
	calls  int
}

func (s *stubLogService) Read(_ context.Context, ref string, opts observe.LogOptions, w io.Writer) error {
	s.calls++
	s.ref = ref
	s.opts = opts
	if s.output != "" {
		if _, err := io.WriteString(w, s.output); err != nil {
			return err
		}
	}
	return s.err
}

func resetLogs(t *testing.T) {
	t.Helper()
	oldFactory := logsFactory
	t.Cleanup(func() {
		logsFactory = oldFactory
		for _, command := range []*cobra.Command{jailLogsCommand, logsCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
		}
	})
}

func TestLogsIsRegisteredAndSharesFlags(t *testing.T) {
	if !hasSubcommand(rootCommand, "logs") || !hasSubcommand(jailCommand, "logs") {
		t.Fatal("logs is not registered on root and jail commands")
	}
	for _, flag := range []string{"details", "follow", "since", "tail", "timestamps", "until"} {
		if !hasFlag(logsCommand, flag) || !hasFlag(jailLogsCommand, flag) {
			t.Errorf("--%s is not registered on both logs commands", flag)
		}
	}
}

func TestLogsPassesOptionsAndWritesOutput(t *testing.T) {
	resetLogs(t)
	service := &stubLogService{output: "captured\n"}
	logsFactory = func() (logService, error) { return service, nil }

	for _, command := range []*cobra.Command{logsCommand, jailLogsCommand} {
		resetLogs(t)
		service.calls = 0
		for flag, value := range map[string]string{
			"tail":       "2",
			"since":      "2026-12-24T10:00:00Z",
			"until":      "2026-12-24T11:00:00Z",
			"follow":     "true",
			"timestamps": "true",
			"details":    "true",
		} {
			if err := command.Flags().Set(flag, value); err != nil {
				t.Fatalf("set %s: %v", flag, err)
			}
		}
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runLogs(command, []string{"demo"}); err != nil {
			t.Fatalf("%s runLogs error: %v", command.Name(), err)
		}
		if out.String() != "captured\n" || service.ref != "demo" || service.calls != 1 {
			t.Fatalf("%s output=%q ref=%q calls=%d", command.Name(), out.String(), service.ref, service.calls)
		}
		if service.opts.Tail != 2 || !service.opts.Follow || !service.opts.Timestamps || !service.opts.Details ||
			service.opts.Since.Format(time.RFC3339) != "2026-12-24T10:00:00Z" ||
			service.opts.Until.Format(time.RFC3339) != "2026-12-24T11:00:00Z" {
			t.Errorf("%s options = %+v", command.Name(), service.opts)
		}
	}
}

func TestLogsRejectsInvalidInputsBeforeReading(t *testing.T) {
	cases := []struct {
		name string
		args []string
		flag map[string]string
	}{
		{name: "missing jail"},
		{name: "extra args", args: []string{"demo", "other"}},
		{name: "bad tail", args: []string{"demo"}, flag: map[string]string{"tail": "-1"}},
		{name: "non-numeric tail", args: []string{"demo"}, flag: map[string]string{"tail": "x"}},
		{name: "bad since", args: []string{"demo"}, flag: map[string]string{"since": "bad"}},
		{name: "bad until", args: []string{"demo"}, flag: map[string]string{"until": "bad"}},
		{name: "reversed bounds", args: []string{"demo"}, flag: map[string]string{
			"since": "2026-12-24T11:00:00Z", "until": "2026-12-24T10:00:00Z",
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetLogs(t)
			service := &stubLogService{}
			logsFactory = func() (logService, error) { return service, nil }
			for flag, value := range testCase.flag {
				if err := logsCommand.Flags().Set(flag, value); err != nil {
					t.Fatalf("set %s: %v", flag, err)
				}
			}
			if err := runLogs(logsCommand, testCase.args); err == nil {
				t.Fatal("runLogs returned no error")
			}
			if service.calls != 0 {
				t.Error("invalid options reached the log reader")
			}
		})
	}
}

func TestLogsReportsFactoryServiceAndCancellation(t *testing.T) {
	resetLogs(t)
	boom := errors.New("boom")
	logsFactory = func() (logService, error) { return nil, boom }
	if err := runLogs(logsCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetLogs(t)
	logsFactory = func() (logService, error) { return &stubLogService{err: boom}, nil }
	if err := runLogs(logsCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetLogs(t)
	logsFactory = func() (logService, error) {
		return &stubLogService{err: context.Canceled}, nil
	}
	if err := runLogs(logsCommand, []string{"demo"}); err != nil {
		t.Fatalf("cancelled read error = %v, want nil", err)
	}
}

func TestLogsFactoryUsesConfiguration(t *testing.T) {
	resetLogs(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := logsFactory()
	if err != nil || service == nil {
		t.Fatalf("logsFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := logsFactory(); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Fatalf("logsFactory invalid config error = %v", err)
	}
}

type stubStatsService struct {
	records []observe.StatsRecord
	err     error
	refs    []string
	all     bool
	calls   int
	onCall  func()
}

func (s *stubStatsService) Stats(_ context.Context, refs []string, all bool) ([]observe.StatsRecord, error) {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.all = all
	if s.onCall != nil {
		s.onCall()
	}
	return append([]observe.StatsRecord(nil), s.records...), s.err
}

func resetStatsCommands() {
	for _, command := range []*cobra.Command{statsCommand, jailStatsCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(nil)
		command.SetErr(nil)
		command.SetContext(context.Background())
	}
}

func resetStats(t *testing.T) {
	t.Helper()
	oldFactory := statsFactory
	oldInterval := statsInterval
	resetStatsCommands()
	t.Cleanup(func() {
		statsFactory = oldFactory
		statsInterval = oldInterval
		resetStatsCommands()
	})
}

func TestStatsIsRegisteredAndSharesFlags(t *testing.T) {
	if !hasSubcommand(rootCommand, "stats") || !hasSubcommand(jailCommand, "stats") {
		t.Fatal("stats is not registered on root and jail commands")
	}
	for _, flag := range []string{"all", "format", "no-stream", "no-trunc"} {
		if !hasFlag(statsCommand, flag) || !hasFlag(jailStatsCommand, flag) {
			t.Errorf("--%s is not registered on both stats commands", flag)
		}
	}
}

func TestStatsNoStreamOutputsFormatsAndHonoursTruncation(t *testing.T) {
	resetStats(t)
	service := &stubStatsService{records: []observe.StatsRecord{{
		ID: "aaaaaaaaaa", Name: "web", State: "running",
		CPU:       observe.ResourceValue{Usage: "12.50%", Limit: "1.5"},
		Memory:    observe.ResourceValue{Usage: "12345678901234567890", Limit: "128m"},
		Processes: observe.ResourceValue{Usage: "3", Limit: "32"},
	}}}
	statsFactory = func() (statsService, error) { return service, nil }
	for _, command := range []*cobra.Command{statsCommand, jailStatsCommand} {
		resetStats(t)
		service.calls = 0
		if err := command.Flags().Set("no-stream", "true"); err != nil {
			t.Fatal(err)
		}
		if err := command.Flags().Set("all", "true"); err != nil {
			t.Fatal(err)
		}
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runStats(command, []string{"web", "db"}); err != nil {
			t.Fatalf("%s runStats error: %v", command.Name(), err)
		}
		if service.calls != 1 || !service.all || strings.Join(service.refs, ",") != "web,db" {
			t.Fatalf("%s service call = %+v", command.Name(), service)
		}
		if !strings.Contains(out.String(), "aaaaaaaaaa") || !strings.Contains(out.String(), "12345678901~") ||
			strings.Contains(out.String(), "12345678901234567890") {
			t.Errorf("%s table output = %q", command.Name(), out.String())
		}
	}

	resetStats(t)
	statsFactory = func() (statsService, error) { return service, nil }
	statsCommand.SetOut(&bytes.Buffer{})
	for _, testCase := range []struct {
		flags map[string]string
		want  string
	}{
		{flags: map[string]string{"format": "json", "no-stream": "true"}, want: `"id":"aaaaaaaaaa"`},
		{flags: map[string]string{"format": "{{.name}}", "no-stream": "true"}, want: "web\n"},
		{flags: map[string]string{"no-stream": "true", "no-trunc": "true"}, want: "12345678901234567890"},
	} {
		for flag, value := range testCase.flags {
			if err := statsCommand.Flags().Set(flag, value); err != nil {
				t.Fatal(err)
			}
		}
		out := &bytes.Buffer{}
		statsCommand.SetOut(out)
		if err := runStats(statsCommand, nil); err != nil {
			t.Fatalf("flags %v error: %v", testCase.flags, err)
		}
		if !strings.Contains(out.String(), testCase.want) {
			t.Errorf("flags %v output = %q, want %q", testCase.flags, out.String(), testCase.want)
		}
		for flag := range testCase.flags {
			_ = statsCommand.Flags().Set(flag, statsCommand.Flags().Lookup(flag).DefValue)
			statsCommand.Flags().Lookup(flag).Changed = false
		}
	}
	if statsColumns(false)[3].Format(nil) != "" {
		t.Error("nil stats cell should render empty")
	}
}

func TestStatsRejectsInvalidFormatBeforeFactoryAndReportsFailures(t *testing.T) {
	resetStats(t)
	calls := 0
	statsFactory = func() (statsService, error) { calls++; return &stubStatsService{}, nil }
	if err := statsCommand.Flags().Set("format", "{{"); err != nil {
		t.Fatal(err)
	}
	if err := runStats(statsCommand, nil); err == nil || calls != 0 {
		t.Fatalf("invalid format error=%v factory calls=%d", err, calls)
	}
	resetStats(t)
	boom := errors.New("boom")
	statsFactory = func() (statsService, error) { return nil, boom }
	if err := runStats(statsCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetStats(t)
	statsFactory = func() (statsService, error) { return &stubStatsService{err: boom}, nil }
	if err := statsCommand.Flags().Set("no-stream", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runStats(statsCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetStats(t)
	statsFactory = func() (statsService, error) {
		return &stubStatsService{records: []observe.StatsRecord{{ID: "a"}}}, nil
	}
	if err := statsCommand.Flags().Set("no-stream", "true"); err != nil {
		t.Fatal(err)
	}
	statsCommand.SetOut(failingWriter{})
	if err := runStats(statsCommand, nil); err == nil {
		t.Fatal("write failure returned no error")
	}
}

func TestStatsStreamingCancellationAndFactoryConfiguration(t *testing.T) {
	resetStats(t)
	boom := errors.New("boom")
	defaultStatsFactory := statsFactory
	ctx, cancel := context.WithCancel(context.Background())
	service := &stubStatsService{records: []observe.StatsRecord{{ID: "a"}}}
	service.onCall = func() {
		if service.calls >= 2 {
			cancel()
		}
	}
	statsInterval = time.Millisecond
	statsFactory = func() (statsService, error) { return service, nil }
	statsCommand.SetContext(ctx)
	statsCommand.SetOut(&bytes.Buffer{})
	if err := runStats(statsCommand, nil); err != nil || service.calls != 2 {
		t.Fatalf("streaming cancellation error=%v calls=%d", err, service.calls)
	}

	resetStats(t)
	deadlineCtx, deadlineCancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer deadlineCancel()
	service = &stubStatsService{records: []observe.StatsRecord{{ID: "a"}}}
	statsInterval = 50 * time.Millisecond
	statsFactory = func() (statsService, error) { return service, nil }
	statsCommand.SetContext(deadlineCtx)
	statsCommand.SetOut(&bytes.Buffer{})
	if err := runStats(statsCommand, nil); err == nil {
		t.Fatal("streaming deadline returned no error")
	}

	resetStats(t)
	statsInterval = time.Millisecond
	statsFactory = func() (statsService, error) { return &stubStatsService{err: context.Canceled}, nil }
	statsCommand.SetOut(&bytes.Buffer{})
	if err := runStats(statsCommand, nil); err != nil {
		t.Fatalf("cancelled streaming error = %v", err)
	}
	resetStats(t)
	statsFactory = func() (statsService, error) { return &stubStatsService{err: boom}, nil }
	statsCommand.SetOut(&bytes.Buffer{})
	if err := runStats(statsCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("streaming render error = %v", err)
	}

	viper.Reset()
	t.Cleanup(viper.Reset)
	if service, err := defaultStatsFactory(); err != nil || service == nil {
		t.Fatalf("default statsFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := defaultStatsFactory(); err == nil {
		t.Fatal("statsFactory invalid configuration returned no error")
	}
}

type stubEventService struct {
	opts   observe.EventOptions
	output string
	err    error
	calls  int
}

func (s *stubEventService) Read(_ context.Context, opts observe.EventOptions, w io.Writer) error {
	s.calls++
	s.opts = opts
	if s.output != "" {
		if _, err := io.WriteString(w, s.output); err != nil {
			return err
		}
	}
	return s.err
}

func resetEventsCommands() {
	for _, command := range []*cobra.Command{systemEventsCommand, eventsCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(nil)
		command.SetErr(nil)
	}
}

func resetEvents(t *testing.T) {
	t.Helper()
	oldFactory := eventsFactory
	resetEventsCommands()
	t.Cleanup(func() {
		eventsFactory = oldFactory
		resetEventsCommands()
	})
}

func TestEventsCommandsPassOptionsAndWriteOutput(t *testing.T) {
	if !hasSubcommand(rootCommand, "events") || !hasSubcommand(systemCommand, "events") {
		t.Fatal("events is not registered on root and system commands")
	}
	for _, command := range []*cobra.Command{systemEventsCommand, eventsCommand} {
		resetEvents(t)
		service := &stubEventService{output: "event\n"}
		eventsFactory = func() (eventService, error) { return service, nil }
		for flag, value := range map[string]string{
			"filter": "action=jail.start",
			"format": "json",
			"since":  "2026-12-24T10:00:00Z",
			"until":  "2026-12-24T11:00:00Z",
		} {
			if err := command.Flags().Set(flag, value); err != nil {
				t.Fatalf("set %s: %v", flag, err)
			}
		}
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runEvents(command, nil); err != nil {
			t.Fatalf("%s runEvents error: %v", command.Name(), err)
		}
		if out.String() != "event\n" || service.calls != 1 || service.opts.Filter != "action=jail.start" ||
			service.opts.Format != "json" || service.opts.Since.Format(time.RFC3339) != "2026-12-24T10:00:00Z" ||
			service.opts.Until.Format(time.RFC3339) != "2026-12-24T11:00:00Z" {
			t.Errorf("%s service=%+v output=%q", command.Name(), service, out.String())
		}
	}
}

func TestEventsRejectsInvalidInputsBeforeReading(t *testing.T) {
	cases := []struct {
		name string
		args []string
		flag map[string]string
	}{
		{name: "arguments", args: []string{"extra"}},
		{name: "bad format", flag: map[string]string{"format": "{{"}},
		{name: "bad filter", flag: map[string]string{"filter": "missing"}},
		{name: "unsupported filter", flag: map[string]string{"filter": "other=value"}},
		{name: "bad since", flag: map[string]string{"since": "bad"}},
		{name: "bad until", flag: map[string]string{"until": "bad"}},
		{
			name: "reversed bounds",
			flag: map[string]string{"since": "2026-12-24T11:00:00Z", "until": "2026-12-24T10:00:00Z"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetEvents(t)
			service := &stubEventService{}
			eventsFactory = func() (eventService, error) { return service, nil }
			for flag, value := range testCase.flag {
				if err := eventsCommand.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := runEvents(eventsCommand, testCase.args); err == nil || service.calls != 0 {
				t.Fatalf("error=%v calls=%d", err, service.calls)
			}
		})
	}
}

func TestEventsReportsFactoryServiceAndCancellationFailures(t *testing.T) {
	resetEvents(t)
	defaultEventsFactory := eventsFactory
	boom := errors.New("boom")
	eventsFactory = func() (eventService, error) { return nil, boom }
	if err := runEvents(eventsCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetEvents(t)
	eventsFactory = func() (eventService, error) { return &stubEventService{err: boom}, nil }
	if err := runEvents(eventsCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetEvents(t)
	eventsFactory = func() (eventService, error) { return &stubEventService{err: context.Canceled}, nil }
	if err := runEvents(eventsCommand, nil); err != nil {
		t.Fatalf("cancelled events error = %v, want nil", err)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	if service, err := defaultEventsFactory(); err != nil || service == nil {
		t.Fatalf("default eventsFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := defaultEventsFactory(); err == nil {
		t.Fatal("eventsFactory invalid configuration returned no error")
	}
}
