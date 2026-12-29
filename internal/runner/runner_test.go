package runner

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

func skipPOSIXShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell binaries are not available on Windows")
	}
}

func TestNewReturnsACommandRunner(t *testing.T) {
	var got CommandRunner = New()
	if got == nil {
		t.Fatal("New() returned nil")
	}
}

func TestRunSuccess(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().Run(context.Background(), "/bin/sh", "-c", "exit 0")
	if err != nil {
		t.Fatalf("Run(exit 0) error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", result.ExitCode)
	}
}

func TestRunCapturesStreams(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().Run(context.Background(), "/bin/sh", "-c", "printf out; printf err >&2")
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if got := string(result.Stdout); got != "out" {
		t.Errorf("Stdout = %q, want %q", got, "out")
	}
	if got := string(result.Stderr); got != "err" {
		t.Errorf("Stderr = %q, want %q", got, "err")
	}
}

func TestRunReportsExitCode(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().Run(context.Background(), "/bin/sh", "-c", "exit 3")
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if result.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", result.ExitCode)
	}
}

func TestRunMapsSignalExitCode(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().Run(context.Background(), "/bin/sh", "-c", "kill -TERM $$")
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if result.ExitCode != 143 {
		t.Errorf("ExitCode = %d, want 143", result.ExitCode)
	}
}

func TestRunNonZeroIsNotAnError(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().Run(context.Background(), "/bin/sh", "-c", "exit 1")
	if err != nil {
		t.Fatalf("Run(exit 1) error: %v, want nil", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
}

func TestRunInput(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().RunInput(context.Background(), strings.NewReader("ping"), "/bin/cat")
	if err != nil {
		t.Fatalf("RunInput error: %v", err)
	}
	if got := string(result.Stdout); got != "ping" {
		t.Errorf("Stdout = %q, want %q", got, "ping")
	}
}

func TestRunAttached(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().RunAttached(context.Background(), "/bin/sh", "-c", "exit 0")
	if err != nil {
		t.Fatalf("RunAttached error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", result.ExitCode)
	}
	if result.Stdout != nil {
		t.Errorf("Stdout = %q, want nil for an attached run", result.Stdout)
	}
}

func TestStream(t *testing.T) {
	skipPOSIXShell(t)
	var stdout strings.Builder
	result, err := New().Stream(context.Background(), &stdout, "/bin/sh", "-c", "printf out; printf err >&2")
	if err != nil {
		t.Fatalf("Stream error: %v", err)
	}
	if got := stdout.String(); got != "out" {
		t.Errorf("streamed stdout = %q, want %q", got, "out")
	}
	if got := string(result.Stderr); got != "err" {
		t.Errorf("Stderr = %q, want %q", got, "err")
	}
	if result.Stdout != nil {
		t.Errorf("Stdout = %q, want nil for a streamed run", result.Stdout)
	}
}

func TestStreamReportsExitCode(t *testing.T) {
	skipPOSIXShell(t)
	var stdout strings.Builder
	result, err := New().Stream(context.Background(), &stdout, "/bin/sh", "-c", "exit 4")
	if err != nil {
		t.Fatalf("Stream error: %v", err)
	}
	if result.ExitCode != 4 {
		t.Errorf("ExitCode = %d, want 4", result.ExitCode)
	}
}

func TestRunMissingBinaryReturnsError(t *testing.T) {
	if _, err := New().Run(context.Background(), "/nonexistent/harry"); err == nil {
		t.Fatal("Run of a missing binary returned no error")
	}
}

func TestRunCancelledContextReturnsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := New().Run(ctx, "/bin/sh", "-c", "exit 0")
	if err == nil {
		t.Fatal("Run with a cancelled context returned no error")
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", result.ExitCode)
	}
}

func TestRunOutputWritesStreams(t *testing.T) {
	skipPOSIXShell(t)
	var stdout, stderr strings.Builder
	result, err := New().RunOutput(context.Background(), &stdout, &stderr, "/bin/sh", "-c", "printf out; printf err >&2")
	if err != nil {
		t.Fatalf("RunOutput error: %v", err)
	}
	if stdout.String() != "out" || stderr.String() != "err" {
		t.Errorf("output = %q / %q", stdout.String(), stderr.String())
	}
	if result.Stdout != nil || result.Stderr != nil {
		t.Errorf("Result streams = %q / %q, want nil", result.Stdout, result.Stderr)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
}

func TestRunOutputCapturesNilWriters(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().RunOutput(context.Background(), nil, nil, "/bin/sh", "-c", "printf out; printf err >&2")
	if err != nil {
		t.Fatalf("RunOutput error: %v", err)
	}
	if string(result.Stdout) != "out" || string(result.Stderr) != "err" {
		t.Errorf("Result = %q / %q", result.Stdout, result.Stderr)
	}
}

type runnerFailingWriter struct{}

func (runnerFailingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestFakeRunnerRunOutputWritesBothStreams(t *testing.T) {
	fake := NewFake(Response{Stdout: []byte("out"), Stderr: []byte("err")})
	var stdout, stderr strings.Builder
	result, err := fake.RunOutput(context.Background(), &stdout, &stderr, "/usr/sbin/jail", "-c")
	if err != nil {
		t.Fatalf("RunOutput error: %v", err)
	}
	if stdout.String() != "out" || stderr.String() != "err" {
		t.Errorf("output = %q / %q", stdout.String(), stderr.String())
	}
	if result.Stdout != nil || result.Stderr != nil {
		t.Errorf("Result streams = %q / %q, want nil", result.Stdout, result.Stderr)
	}
}

func TestFakeRunnerRunOutputRequiresWritersAndReportsWriteFailures(t *testing.T) {
	fake := NewFake(Response{Stdout: []byte("out")})
	if _, err := fake.RunOutput(context.Background(), nil, nil, "/bin/x"); err == nil {
		t.Fatal("RunOutput with nil stdout writer returned no error")
	}
	fake = NewFake(Response{Stderr: []byte("err")})
	if _, err := fake.RunOutput(context.Background(), &strings.Builder{}, nil, "/bin/x"); err == nil {
		t.Fatal("RunOutput with nil stderr writer returned no error")
	}
	fake = NewFake(Response{Stdout: []byte("out")})
	if _, err := fake.RunOutput(context.Background(), runnerFailingWriter{}, &strings.Builder{}, "/bin/x"); err == nil {
		t.Fatal("RunOutput ignored stdout write failure")
	}
	fake = NewFake(Response{Stderr: []byte("err")})
	if _, err := fake.RunOutput(context.Background(), &strings.Builder{}, runnerFailingWriter{}, "/bin/x"); err == nil {
		t.Fatal("RunOutput ignored stderr write failure")
	}
	fake = NewFake(Response{Stdout: []byte("out"), Err: errors.New("run")})
	if _, err := fake.RunOutput(context.Background(), runnerFailingWriter{}, &strings.Builder{}, "/bin/x"); err == nil {
		t.Fatal("RunOutput ignored run error")
	}
}

func TestRunStreamStreamsInputAndOutput(t *testing.T) {
	skipPOSIXShell(t)
	var stdout, stderr strings.Builder
	result, err := New().RunStream(
		context.Background(), strings.NewReader("input"),
		&stdout, &stderr, "/bin/sh", "-c", "cat; printf err >&2; exit 3",
	)
	if err != nil {
		t.Fatalf("RunStream error: %v", err)
	}
	if result.ExitCode != 3 || stdout.String() != "input" || stderr.String() != "err" {
		t.Fatalf("RunStream = %+v out=%q err=%q", result, stdout.String(), stderr.String())
	}
}

func TestRunStreamCapturesNilWritersAndErrors(t *testing.T) {
	skipPOSIXShell(t)
	result, err := New().RunStream(
		context.Background(), nil, nil, nil, "/bin/sh", "-c", "printf out; printf err >&2",
	)
	if err != nil || string(result.Stdout) != "out" || string(result.Stderr) != "err" {
		t.Fatalf("captured RunStream = %+v, %v", result, err)
	}
	if _, err := New().RunStream(
		context.Background(), nil, nil, nil, "/definitely/missing/harry-command",
	); err == nil {
		t.Fatal("missing binary RunStream returned no error")
	}
	if _, err := New().RunStream(
		context.Background(), strings.NewReader("x"), nil, nil, "/definitely/missing/harry-command",
	); err == nil {
		t.Fatal("missing binary RunStream with stdin returned no error")
	}
	if _, err := New().RunStream(
		context.Background(), nil, runnerFailingWriter{}, nil, "/bin/sh", "-c", "printf out",
	); err == nil {
		t.Fatal("failing writer RunStream returned no error")
	}
	oldPipe := stdinPipe
	stdinPipe = func(*exec.Cmd) (io.WriteCloser, error) { return nil, errors.New("pipe") }
	defer func() { stdinPipe = oldPipe }()
	if _, err := New().RunStream(
		context.Background(), strings.NewReader("x"), nil, nil, "/bin/true",
	); err == nil {
		t.Fatal("stdin pipe failure ignored")
	}
}

func TestRunStreamCancellationAndSignalExit(t *testing.T) {
	skipPOSIXShell(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := New().RunStream(ctx, nil, nil, nil, "/bin/sh", "-c", "sleep 1"); !errors.Is(
		err, context.DeadlineExceeded,
	) {
		t.Fatalf("cancelled RunStream error = %v", err)
	}
	result, err := New().RunStream(context.Background(), nil, nil, nil, "/bin/sh", "-c", "kill -TERM $$")
	if err != nil || result.ExitCode != 143 {
		t.Fatalf("signalled RunStream = %+v, %v", result, err)
	}
}

func TestFakeRunnerRunStreamWritesOutputAndFailures(t *testing.T) {
	fake := NewFake(Response{Stdout: []byte("out"), Stderr: []byte("err")})
	var stdout, stderr strings.Builder
	result, err := fake.RunStream(
		context.Background(), strings.NewReader("ignored"), &stdout, &stderr, "/usr/sbin/jexec",
	)
	if err != nil || stdout.String() != "out" || stderr.String() != "err" || result.Stdout != nil ||
		result.Stderr != nil {
		t.Fatalf("RunStream = %+v out=%q err=%q err=%v", result, stdout.String(), stderr.String(), err)
	}
	for _, tc := range []struct {
		response Response
	}{
		{Response{Stdout: []byte("out")}},
		{Response{Stderr: []byte("err")}},
	} {
		fake = NewFake(tc.response)
		if _, err := fake.RunStream(context.Background(), nil, nil, nil, "/bin/x"); err == nil {
			t.Fatal("nil RunStream writer ignored")
		}
	}
	for _, response := range []Response{
		{Stdout: []byte("out")}, {Stderr: []byte("err")},
		{Stdout: []byte("out"), Err: errors.New("run")},
	} {
		fake = NewFake(response)
		if _, err := fake.RunStream(
			context.Background(), nil, runnerFailingWriter{}, runnerFailingWriter{}, "/bin/x",
		); err == nil {
			t.Fatal("RunStream write failure ignored")
		}
	}
}
