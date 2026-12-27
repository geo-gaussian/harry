package command

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubRemoveService struct {
	err     error
	refs    []string
	calls   int
	options lifecycle.RemoveOptions
}

func (s *stubRemoveService) RemoveAllWithOptions(
	_ context.Context,
	refs []string,
	options lifecycle.RemoveOptions,
) error {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.options = options
	return s.err
}

func resetRemove(t *testing.T) {
	t.Helper()

	oldFactory := removeFactory
	t.Cleanup(func() {
		removeFactory = oldFactory
		for _, command := range []*cobra.Command{jailRemoveCommand, removeCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
		}
	})
	removeFactory = func() (removeService, error) { return &stubRemoveService{}, nil }
}

func TestRemoveIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "rm") {
		t.Fatal("rm is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "rm") {
		t.Fatal("rm is not registered on the jail command")
	}
	for _, flag := range []string{"force", "volumes"} {
		if !hasFlag(removeCommand, flag) || !hasFlag(jailRemoveCommand, flag) {
			t.Errorf("--%s is not registered on both remove commands", flag)
		}
	}
}

func TestRemovePassesReferences(t *testing.T) {
	resetRemove(t)
	service := &stubRemoveService{}
	removeFactory = func() (removeService, error) { return service, nil }
	_ = removeCommand.Flags().Set("volumes", "true")

	if err := runRemove(removeCommand, []string{"one", "two"}); err != nil {
		t.Fatalf("runRemove error: %v", err)
	}
	if service.calls != 1 || len(service.refs) != 2 || service.refs[0] != "one" || service.refs[1] != "two" ||
		!service.options.Volumes {
		t.Errorf("refs = %v calls=%d options=%+v", service.refs, service.calls, service.options)
	}
}

func TestRemoveRejectsUnsupportedFlags(t *testing.T) {
	resetRemove(t)
	if err := removeCommand.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set force: %v", err)
	}

	if err := runRemove(removeCommand, []string{"demo"}); err == nil {
		t.Fatal("runRemove returned no error")
	}
}

func TestRemoveReportsServiceFailure(t *testing.T) {
	resetRemove(t)
	boom := errors.New("remove")
	removeFactory = func() (removeService, error) { return &stubRemoveService{err: boom}, nil }

	if err := runRemove(removeCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("runRemove error = %v, want boom", err)
	}
}

func TestRemoveReportsFactoryFailure(t *testing.T) {
	resetRemove(t)
	boom := errors.New("factory")
	removeFactory = func() (removeService, error) { return nil, boom }

	if err := runRemove(removeCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("runRemove error = %v, want boom", err)
	}
}

func TestRemoveFactoryBuildsAService(t *testing.T) {
	service, err := removeFactory()
	if err != nil {
		t.Fatalf("removeFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("removeFactory returned nil")
	}
}

func TestRemoveFactoryReportsConfigFailure(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, err := removeFactory(); err == nil {
		t.Fatal("removeFactory returned no error")
	}
}
