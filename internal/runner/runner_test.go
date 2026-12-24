package runner

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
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
	if _, err := New().Run(context.Background(), "/nonexistent/harry-potter"); err == nil {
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
