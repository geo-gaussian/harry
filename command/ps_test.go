package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubListService struct {
	records []jail.Jail
	err     error
	all     bool
	calls   int
}

func (s *stubListService) List(_ context.Context, all bool) ([]jail.Jail, error) {
	s.calls++
	s.all = all
	return append([]jail.Jail(nil), s.records...), s.err
}

func resetList(t *testing.T) {
	t.Helper()

	oldFactory := listFactory
	t.Cleanup(func() {
		listFactory = oldFactory
		for _, command := range []*cobra.Command{jailListCommand, psCommand} {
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

func TestPSIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "ps") {
		t.Fatal("ps is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "ls") {
		t.Fatal("ls is not registered on the jail command")
	}
	for _, alias := range []string{"ps", "list"} {
		if !hasAlias(jailListCommand, alias) {
			t.Errorf("alias %q not found", alias)
		}
	}
	for _, flag := range []string{"all", "format", "quiet"} {
		if !hasFlag(psCommand, flag) || !hasFlag(jailListCommand, flag) {
			t.Errorf("--%s is not registered on both list commands", flag)
		}
	}
}

func TestPSListsDefaultAndAll(t *testing.T) {
	resetList(t)
	service := &stubListService{records: []jail.Jail{
		{ID: "a1b2c3d4e5", Name: "web", State: jail.StateRunning, Image: jail.ImageRef{Repository: "freebsd", Tag: "14.5-RELEASE"}},
	}}
	listFactory = func() (listService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	psCommand.SetOut(stdout)
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList error: %v", err)
	}
	if service.all {
		t.Error("all = true, want false")
	}
	if !strings.Contains(stdout.String(), "a1b2c3d4e5") {
		t.Errorf("stdout = %q", stdout.String())
	}

	stdout.Reset()
	if err := psCommand.Flags().Set("all", "true"); err != nil {
		t.Fatalf("set all: %v", err)
	}
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList -a error: %v", err)
	}
	if !service.all {
		t.Error("all = false, want true")
	}
}

func TestJailListUsesTheSameHandler(t *testing.T) {
	resetList(t)
	service := &stubListService{records: []jail.Jail{{ID: "a1b2c3d4e5"}}}
	listFactory = func() (listService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	jailListCommand.SetOut(stdout)
	if err := runList(jailListCommand, nil); err != nil {
		t.Fatalf("runList error: %v", err)
	}
	if !strings.Contains(stdout.String(), "a1b2c3d4e5") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestPSRejectsUnsupportedFlags(t *testing.T) {
	resetList(t)
	if err := psCommand.Flags().Set("format", "{{.ID}}"); err != nil {
		t.Fatalf("set format: %v", err)
	}
	if err := runList(psCommand, nil); err == nil {
		t.Fatal("runList returned no error")
	}
}

func TestPSReportsFactoryFailure(t *testing.T) {
	resetList(t)
	boom := errors.New("config")
	listFactory = func() (listService, error) { return nil, boom }

	if err := runList(psCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runList error = %v, want boom", err)
	}
}

func TestPSReportsServiceFailure(t *testing.T) {
	resetList(t)
	boom := errors.New("reconcile")
	listFactory = func() (listService, error) { return &stubListService{err: boom}, nil }

	if err := runList(psCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runList error = %v, want boom", err)
	}
}

func TestPSReportsRenderFailure(t *testing.T) {
	resetList(t)
	listFactory = func() (listService, error) { return &stubListService{}, nil }
	psCommand.SetOut(failingWriter{})

	if err := runList(psCommand, nil); err == nil {
		t.Fatal("runList returned no error")
	}
}

func TestPSRejectsArguments(t *testing.T) {
	resetList(t)
	if err := psCommand.Args(psCommand, []string{"extra"}); err == nil {
		t.Fatal("ps accepted an argument")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestListFactoryBuildsAService(t *testing.T) {
	resetList(t)

	service, err := listFactory()
	if err != nil {
		t.Fatalf("listFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("listFactory returned nil")
	}
}

func TestListFactoryReportsConfigFailure(t *testing.T) {
	resetList(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, err := listFactory(); err == nil {
		t.Fatal("listFactory returned no error")
	}
}
