package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubExecService struct {
	code     int
	err      error
	out      string
	errOut   string
	ref      string
	command  []string
	attached bool
	calls    int
}

func (s *stubExecService) Exec(
	_ context.Context,
	ref string,
	command []string,
	attached bool,
	stdout, stderr io.Writer,
) (int, error) {
	s.calls++
	s.ref = ref
	s.command = append([]string(nil), command...)
	s.attached = attached
	if s.out != "" {
		_, _ = io.WriteString(stdout, s.out)
	}
	if s.errOut != "" {
		_, _ = io.WriteString(stderr, s.errOut)
	}
	return s.code, s.err
}

func resetExec(t *testing.T) {
	t.Helper()

	oldFactory := execFactory
	oldTerminal := stdinIsTerminal
	t.Cleanup(func() {
		execFactory = oldFactory
		stdinIsTerminal = oldTerminal
		for _, command := range []*cobra.Command{jailExecCommand, execCommand} {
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
	execFactory = func() (execService, error) {
		return &stubExecService{}, nil
	}
	execCommand.SetOut(&bytes.Buffer{})
	execCommand.SetErr(&bytes.Buffer{})
	jailExecCommand.SetOut(&bytes.Buffer{})
	jailExecCommand.SetErr(&bytes.Buffer{})
}

func TestStdinIsTerminal(t *testing.T) {
	_ = stdinIsTerminal()
}

func TestExecIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "exec") {
		t.Fatal("exec is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "exec") {
		t.Fatal("exec is not registered on the jail command")
	}
	for _, flag := range []string{"interactive", "tty", "detach", "user", "workdir"} {
		if !hasFlag(execCommand, flag) || !hasFlag(jailExecCommand, flag) {
			t.Errorf("--%s is not registered on both exec commands", flag)
		}
	}
}

func TestExecStopsFlagParsingAfterTheJail(t *testing.T) {
	resetExec(t)
	want := []string{"demo", "/bin/sh", "-c", "true"}
	if err := execCommand.ParseFlags([]string{"demo", "/bin/sh", "-c", "true"}); err != nil {
		t.Fatalf("ParseFlags error: %v", err)
	}
	got := execCommand.Flags().Args()
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %v, want %v", got, want)
	}
}

func TestExecRunsCommand(t *testing.T) {
	resetExec(t)
	service := &stubExecService{out: "out", errOut: "err"}
	execFactory = func() (execService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	execCommand.SetOut(stdout)
	execCommand.SetErr(stderr)

	if err := runExec(execCommand, []string{"demo", "sh", "-c", "echo out"}); err != nil {
		t.Fatalf("runExec error: %v", err)
	}
	if service.ref != "demo" || strings.Join(service.command, " ") != "sh -c echo out" {
		t.Errorf("ref=%q command=%v", service.ref, service.command)
	}
	if service.attached {
		t.Error("exec attached without -i or -t")
	}
	if stdout.String() != "out" || stderr.String() != "err" {
		t.Errorf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestExecAttachesWithInteractive(t *testing.T) {
	resetExec(t)
	service := &stubExecService{}
	execFactory = func() (execService, error) { return service, nil }

	if err := execCommand.Flags().Set("interactive", "true"); err != nil {
		t.Fatalf("set interactive: %v", err)
	}
	if err := runExec(execCommand, []string{"demo", "sh"}); err != nil {
		t.Fatalf("runExec error: %v", err)
	}
	if !service.attached {
		t.Error("exec did not attach with -i")
	}
}

func TestExecTTYRequiresATerminal(t *testing.T) {
	resetExec(t)
	service := &stubExecService{}
	execFactory = func() (execService, error) { return service, nil }
	stdinIsTerminal = func() bool { return false }

	if err := execCommand.Flags().Set("tty", "true"); err != nil {
		t.Fatalf("set tty: %v", err)
	}
	err := runExec(execCommand, []string{"demo", "sh"})
	if err == nil || !strings.Contains(err.Error(), "requires a terminal") {
		t.Fatalf("runExec error = %v, want a terminal error", err)
	}
	if service.calls != 0 {
		t.Error("a non-terminal exec reached the service")
	}
}

func TestExecTTYAttachesOnATerminal(t *testing.T) {
	resetExec(t)
	service := &stubExecService{}
	execFactory = func() (execService, error) { return service, nil }
	stdinIsTerminal = func() bool { return true }

	if err := execCommand.Flags().Set("tty", "true"); err != nil {
		t.Fatalf("set tty: %v", err)
	}
	if err := runExec(execCommand, []string{"demo", "sh"}); err != nil {
		t.Fatalf("runExec error: %v", err)
	}
	if !service.attached {
		t.Error("exec did not attach with -t")
	}
}

func TestExecPropagatesExitCode(t *testing.T) {
	resetExec(t)
	execFactory = func() (execService, error) { return &stubExecService{code: 7}, nil }

	err := runExec(execCommand, []string{"demo", "false"})
	var exitErr interface{ ExitCode() int }
	if !errors.As(err, &exitErr) {
		t.Fatalf("runExec error = %v, want an exit status", err)
	}
	if exitErr.ExitCode() != 7 {
		t.Errorf("exit code = %d, want 7", exitErr.ExitCode())
	}
}

func TestExecReportsServiceFailure(t *testing.T) {
	resetExec(t)
	boom := errors.New("jexec")
	execFactory = func() (execService, error) { return &stubExecService{err: boom}, nil }

	if err := runExec(execCommand, []string{"demo", "true"}); !errors.Is(err, boom) {
		t.Fatalf("runExec error = %v, want boom", err)
	}
}

func TestExecReportsFactoryFailure(t *testing.T) {
	resetExec(t)
	boom := errors.New("factory")
	execFactory = func() (execService, error) { return nil, boom }

	if err := runExec(execCommand, []string{"demo", "true"}); !errors.Is(err, boom) {
		t.Fatalf("runExec error = %v, want boom", err)
	}
}

func TestExecRejectsUnsupportedFlags(t *testing.T) {
	resetExec(t)
	if err := execCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatalf("set detach: %v", err)
	}

	if err := runExec(execCommand, []string{"demo", "true"}); err == nil {
		t.Fatal("runExec returned no error")
	}
}

func TestExecFactoryBuildsAService(t *testing.T) {
	service, err := execFactory()
	if err != nil {
		t.Fatalf("execFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("execFactory returned nil")
	}
}

func TestExecFactoryReportsConfigFailure(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, err := execFactory(); err == nil {
		t.Fatal("execFactory returned no error")
	}
}

func TestExitStatusError(t *testing.T) {
	err := &exitStatusError{code: 7}
	if err.Error() != "exit status 7" {
		t.Errorf("Error() = %q", err.Error())
	}
	if err.ExitCode() != 7 {
		t.Errorf("ExitCode() = %d", err.ExitCode())
	}
}
