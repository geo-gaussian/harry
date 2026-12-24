package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubStopService struct {
	err     error
	refs    []string
	options lifecycle.StopOptions
	calls   int
}

func (s *stubStopService) StopAll(_ context.Context, refs []string, options lifecycle.StopOptions) error {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.options = options
	return s.err
}

func resetStop(t *testing.T) {
	t.Helper()

	oldFactory := stopFactory
	t.Cleanup(func() {
		stopFactory = oldFactory
		for _, command := range []*cobra.Command{jailStopCommand, stopCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
		}
	})
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return &stubStopService{}, lifecycle.StopOptions{Signal: "SIGTERM", Timeout: 10 * time.Second}, nil
	}
}

func TestStopIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "stop") {
		t.Fatal("stop is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "stop") {
		t.Fatal("stop is not registered on the jail command")
	}
	for _, flag := range []string{"signal", "time"} {
		if !hasFlag(stopCommand, flag) || !hasFlag(jailStopCommand, flag) {
			t.Errorf("--%s is not registered on both stop commands", flag)
		}
	}
}

func TestStopPassesReferencesAndDefaults(t *testing.T) {
	resetStop(t)
	service := &stubStopService{}
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return service, lifecycle.StopOptions{Signal: "SIGTERM", Timeout: 10 * time.Second}, nil
	}

	if err := runStop(stopCommand, []string{"one", "two"}); err != nil {
		t.Fatalf("runStop error: %v", err)
	}
	if service.calls != 1 || len(service.refs) != 2 || service.refs[0] != "one" || service.refs[1] != "two" {
		t.Errorf("refs = %v calls=%d", service.refs, service.calls)
	}
	if service.options.Signal != "SIGTERM" || service.options.Timeout != 10*time.Second {
		t.Errorf("options = %+v", service.options)
	}
}

func TestStopFlagsOverrideDefaults(t *testing.T) {
	resetStop(t)
	service := &stubStopService{}
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return service, lifecycle.StopOptions{Signal: "SIGTERM", Timeout: 10 * time.Second}, nil
	}

	if err := stopCommand.Flags().Set("signal", "SIGINT"); err != nil {
		t.Fatalf("set signal: %v", err)
	}
	if err := stopCommand.Flags().Set("time", "3"); err != nil {
		t.Fatalf("set time: %v", err)
	}
	if err := runStop(stopCommand, []string{"demo"}); err != nil {
		t.Fatalf("runStop error: %v", err)
	}
	if service.options.Signal != "SIGINT" || service.options.Timeout != 3*time.Second {
		t.Errorf("options = %+v", service.options)
	}
}

func TestStopRejectsANonPositiveTimeout(t *testing.T) {
	resetStop(t)
	if err := stopCommand.Flags().Set("time", "0"); err != nil {
		t.Fatalf("set time: %v", err)
	}

	if err := runStop(stopCommand, []string{"demo"}); err == nil {
		t.Fatal("runStop returned no error")
	}
}

func TestStopReportsServiceFailure(t *testing.T) {
	resetStop(t)
	boom := errors.New("stop")
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return &stubStopService{err: boom}, lifecycle.StopOptions{}, nil
	}

	if err := runStop(stopCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("runStop error = %v, want boom", err)
	}
}

func TestStopReportsFactoryFailure(t *testing.T) {
	resetStop(t)
	boom := errors.New("factory")
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return nil, lifecycle.StopOptions{}, boom
	}

	if err := runStop(stopCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("runStop error = %v, want boom", err)
	}
}

func TestStopFactoryBuildsAService(t *testing.T) {
	service, options, err := stopFactory()
	if err != nil {
		t.Fatalf("stopFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("stopFactory returned nil")
	}
	if options.Timeout <= 0 {
		t.Errorf("options = %+v", options)
	}
}

func TestStopFactoryReportsConfigFailure(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, _, err := stopFactory(); err == nil {
		t.Fatal("stopFactory returned no error")
	}
}

func TestStopValidatesArgumentsAndSignalBeforeFactory(t *testing.T) {
	resetStop(t)
	boom := errors.New("factory")
	stopFactory = func() (stopService, lifecycle.StopOptions, error) { return nil, lifecycle.StopOptions{}, boom }
	if err := runStop(stopCommand, nil); err == nil {
		t.Fatal("runStop accepted no jail")
	}
	if err := stopCommand.Flags().Set("signal", "bogus"); err != nil {
		t.Fatal(err)
	}
	if err := runStop(stopCommand, []string{"demo"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Fatalf("invalid signal error = %v", err)
	}
	resetStop(t)
	service := &stubStopService{}
	stopFactory = func() (stopService, lifecycle.StopOptions, error) {
		return service, lifecycle.StopOptions{Timeout: 10 * time.Second}, nil
	}
	if err := stopCommand.Flags().Set("signal", "quit"); err != nil {
		t.Fatal(err)
	}
	if err := runStop(stopCommand, []string{"demo"}); err != nil {
		t.Fatalf("runStop normalized error: %v", err)
	}
	if service.options.Signal != "SIGQUIT" || service.options.Timeout != 10*time.Second {
		t.Errorf("stop options = %+v", service.options)
	}
}
