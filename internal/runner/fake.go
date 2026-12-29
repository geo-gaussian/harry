package runner

import (
	"context"
	"errors"
	"io"
	"sync"
)

// Call is one recorded execution: the binary name and its separate arguments.
type Call struct {
	Name string
	Args []string
}

// Response is the scripted outcome of one call.
type Response struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	Err      error
}

// FakeRunner records calls and returns scripted responses in order. When the
// queue is exhausted it returns a zero Result with a nil error.
type FakeRunner struct {
	mu      sync.Mutex
	calls   []Call
	pending []Response
}

var _ CommandRunner = (*FakeRunner)(nil)

// NewFake returns a FakeRunner that plays responses in order.
func NewFake(responses ...Response) *FakeRunner {
	return &FakeRunner{pending: append([]Response(nil), responses...)}
}

// Run implements CommandRunner.
func (f *FakeRunner) Run(_ context.Context, name string, args ...string) (Result, error) {
	return f.record(Call{Name: name, Args: args})
}

// RunInput implements CommandRunner. The fake does not consume stdin.
func (f *FakeRunner) RunInput(_ context.Context, _ io.Reader, name string, args ...string) (Result, error) {
	return f.record(Call{Name: name, Args: args})
}

// RunAttached implements CommandRunner.
func (f *FakeRunner) RunAttached(_ context.Context, name string, args ...string) (Result, error) {
	return f.record(Call{Name: name, Args: args})
}

// Stream implements CommandRunner by writing the scripted stdout to stdout.
func (f *FakeRunner) Stream(_ context.Context, stdout io.Writer, name string, args ...string) (Result, error) {
	result, err := f.record(Call{Name: name, Args: args})
	if len(result.Stdout) > 0 {
		if _, writeErr := stdout.Write(result.Stdout); writeErr != nil && err == nil {
			err = writeErr
		}
	}
	result.Stdout = nil
	return result, err
}

// RunOutput implements CommandRunner by writing scripted stdout and stderr to
// the supplied writers.
func (f *FakeRunner) RunOutput(
	_ context.Context,
	stdout, stderr io.Writer,
	name string,
	args ...string,
) (Result, error) {
	result, err := f.record(Call{Name: name, Args: args})
	if len(result.Stdout) > 0 {
		if stdout == nil {
			return result, errors.New("nil stdout writer")
		}
		if _, writeErr := stdout.Write(result.Stdout); writeErr != nil && err == nil {
			err = writeErr
		}
		result.Stdout = nil
	}
	if len(result.Stderr) > 0 {
		if stderr == nil {
			return result, errors.New("nil stderr writer")
		}
		if _, writeErr := stderr.Write(result.Stderr); writeErr != nil && err == nil {
			err = writeErr
		}
		result.Stderr = nil
	}
	return result, err
}

// RunStream implements CommandRunner and writes scripted output to the writers.
func (f *FakeRunner) RunStream(
	_ context.Context,
	_ io.Reader,
	stdout, stderr io.Writer,
	name string,
	args ...string,
) (Result, error) {
	result, err := f.record(Call{Name: name, Args: args})
	if len(result.Stdout) > 0 {
		if stdout == nil {
			return result, errors.New("nil stdout writer")
		}
		if _, writeErr := stdout.Write(result.Stdout); writeErr != nil && err == nil {
			err = writeErr
		}
		result.Stdout = nil
	}
	if len(result.Stderr) > 0 {
		if stderr == nil {
			return result, errors.New("nil stderr writer")
		}
		if _, writeErr := stderr.Write(result.Stderr); writeErr != nil && err == nil {
			err = writeErr
		}
		result.Stderr = nil
	}
	return result, err
}

// Calls returns the calls recorded so far, in order.
func (f *FakeRunner) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// Remaining reports how many scripted responses have not been consumed.
func (f *FakeRunner) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pending)
}

func (f *FakeRunner) record(call Call) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, call)

	response := Response{}
	if len(f.pending) > 0 {
		response = f.pending[0]
		f.pending = f.pending[1:]
	}
	return Result{
		Stdout:   response.Stdout,
		Stderr:   response.Stderr,
		ExitCode: response.ExitCode,
	}, response.Err
}
