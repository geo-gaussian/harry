package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/observe"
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
