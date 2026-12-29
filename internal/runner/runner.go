// Package runner executes host commands with separate arguments.
//
// Every adapter that talks to the host goes through CommandRunner, so that
// business logic never imports os/exec and tests can replay scripted results
// without running anything. The name is always a fixed binary path and the
// arguments are passed separately; no caller builds a shell command line.
package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
)

// Result is the outcome of one host command.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// CommandRunner executes a host command.
type CommandRunner interface {
	// Run executes name with args and captures stdout and stderr.
	// A non-zero exit is reported in Result.ExitCode with a nil error;
	// an error means the command could not be executed or was cancelled.
	Run(ctx context.Context, name string, args ...string) (Result, error)

	// RunInput is Run with a supplied standard input.
	RunInput(ctx context.Context, stdin io.Reader, name string, args ...string) (Result, error)

	// RunAttached executes with the process's standard streams.
	RunAttached(ctx context.Context, name string, args ...string) (Result, error)

	// Stream executes name with args, copying standard output to stdout and
	// capturing standard error. A non-zero exit is reported in Result.ExitCode
	// with a nil error; an error means the command could not be executed, was
	// cancelled or could not write to stdout.
	Stream(ctx context.Context, stdout io.Writer, name string, args ...string) (Result, error)

	// RunOutput executes name with args, writing standard output to stdout and
	// standard error to stderr. Nil writers capture that stream like Run.
	RunOutput(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) (Result, error)

	// RunStream executes name with args, streaming stdin, stdout and stderr.
	// Nil writers capture that stream like Run.
	RunStream(
		ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string,
	) (Result, error)
}

// osExecRunner is the only implementation that executes a host command. It is
// excluded from the per-package coverage gate and exercised with harmless real
// commands instead.
type osExecRunner struct{}

var stdinPipe = func(cmd *exec.Cmd) (io.WriteCloser, error) { return cmd.StdinPipe() }

var _ CommandRunner = osExecRunner{}

// New returns the runner for real host commands.
func New() CommandRunner {
	return osExecRunner{}
}

// Run implements CommandRunner.
func (r osExecRunner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	return r.execute(ctx, nil, nil, nil, false, name, args...)
}

// RunInput implements CommandRunner.
func (r osExecRunner) RunInput(ctx context.Context, stdin io.Reader, name string, args ...string) (Result, error) {
	return r.execute(ctx, stdin, nil, nil, false, name, args...)
}

// RunAttached implements CommandRunner.
func (r osExecRunner) RunAttached(ctx context.Context, name string, args ...string) (Result, error) {
	return r.execute(ctx, nil, nil, nil, true, name, args...)
}

// Stream implements CommandRunner.
func (r osExecRunner) Stream(ctx context.Context, stdout io.Writer, name string, args ...string) (Result, error) {
	return r.execute(ctx, nil, stdout, nil, false, name, args...)
}

// RunOutput implements CommandRunner.
func (r osExecRunner) RunOutput(
	ctx context.Context,
	stdout, stderr io.Writer,
	name string,
	args ...string,
) (Result, error) {
	return r.execute(ctx, nil, stdout, stderr, false, name, args...)
}

// RunStream implements CommandRunner with a managed stdin pipe so process exit
// never waits for a blocked input reader.
func (r osExecRunner) RunStream(
	ctx context.Context,
	stdin io.Reader,
	stdout, stderr io.Writer,
	name string,
	args ...string,
) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var capturedOut, capturedErr bytes.Buffer
	if stdout == nil {
		stdout = &capturedOut
	}
	if stderr == nil {
		stderr = &capturedErr
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var input io.WriteCloser
	if stdin != nil {
		pipe, err := stdinPipe(cmd)
		if err != nil {
			return Result{}, err
		}
		input = pipe
	}
	if err := cmd.Start(); err != nil {
		if input != nil {
			_ = input.Close()
		}
		return Result{}, err
	}
	if input != nil {
		go func() {
			_, _ = io.Copy(input, stdin)
			_ = input.Close()
		}()
	}
	err := cmd.Wait()
	result := Result{Stdout: capturedOut.Bytes(), Stderr: capturedErr.Bytes()}
	if err == nil {
		return result, nil
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.ExitCode = exitError.ExitCode()
		if code, ok := signalExitCode(exitError); ok {
			result.ExitCode = code
		}
		return result, nil
	}
	return result, err
}

func (r osExecRunner) execute(
	ctx context.Context,
	stdin io.Reader,
	stdout, stderr io.Writer,
	attached bool,
	name string,
	args ...string,
) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)

	var capturedOut, capturedErr bytes.Buffer
	if attached {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	} else {
		cmd.Stdin = stdin
		if stdout != nil {
			cmd.Stdout = stdout
		} else {
			cmd.Stdout = &capturedOut
		}
		if stderr != nil {
			cmd.Stderr = stderr
		} else {
			cmd.Stderr = &capturedErr
		}
	}

	err := cmd.Run()
	result := Result{Stdout: capturedOut.Bytes(), Stderr: capturedErr.Bytes()}
	if err == nil {
		return result, nil
	}

	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.ExitCode = exitError.ExitCode()
		if code, ok := signalExitCode(exitError); ok {
			result.ExitCode = code
		}
		return result, nil
	}
	return result, err
}
