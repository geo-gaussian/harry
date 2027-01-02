package observe

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

type logTestStore struct {
	state.Store
	file   state.JailsFile
	err    error
	onLoad func()
}

func (s *logTestStore) LoadJails(context.Context) (state.JailsFile, error) {
	if s.onLoad != nil {
		s.onLoad()
	}
	return s.file, s.err
}

type safeBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *safeBuffer) WriteString(value string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.WriteString(value)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

type failingLogWriter struct{}

func (failingLogWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func logReaderFixture(t *testing.T, content string) (*JailLogReader, *logTestStore, jail.Jail, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "a1b2c3d4e5.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	record := jail.Jail{
		ID: "a1b2c3d4e5", Name: "demo", LogPath: path,
		State: jail.StateStopped, RuntimeMode: jail.RuntimeEntryPoint,
		NetworkMode: jail.NetworkLoopbackAlias, RestartPolicy: jail.RestartNo,
	}
	store := &logTestStore{file: state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{record}}}
	return NewLogReader(store), store, record, path
}

func encodedLog(t *testing.T, when time.Time, stream, text string) string {
	t.Helper()
	return jail.FormatLogLine(when, stream, text) + "\n"
}

func waitForLog(t *testing.T, buffer *safeBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buffer.String(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("log output %q did not contain %q", buffer.String(), want)
}

func TestLogReaderRedactsSecretsAndEnvironmentValues(t *testing.T) {
	reader, store, _, _ := logReaderFixture(t, "")
	store.file.Jails[0].Env = map[string]string{
		"EMPTY": "", "SHORT": "abc", "LONG": "topsecret", "DUP": "topsecret",
	}
	path := store.file.Jails[0].LogPath
	content := encodedLog(t, time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), "combined",
		"value=topsecret password=hunter2 token=abc")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err != nil {
		t.Fatalf("Read error: %v", err)
	}
	output := out.String()
	for _, secret := range []string{"topsecret", "hunter2"} {
		if strings.Contains(output, secret) {
			t.Errorf("log output leaked %q: %q", secret, output)
		}
	}
	if !strings.Contains(output, "value=***") || !strings.Contains(output, "password=***") ||
		!strings.Contains(output, "token=***") {
		t.Errorf("redacted log output = %q", output)
	}
	if secrets := logSecrets(map[string]string{"A": "", "B": "x", "C": "x", "D": "long"}); len(secrets) != 2 ||
		secrets[0] != "long" {
		t.Errorf("logSecrets = %v", secrets)
	}
}

func TestParseTailAndTimeBounds(t *testing.T) {
	for _, value := range []string{"", "all", "ALL", " all "} {
		got, err := ParseTail(value)
		if err != nil || got != -1 {
			t.Errorf("ParseTail(%q) = %d, %v; want -1, nil", value, got, err)
		}
	}
	for value, want := range map[string]int{"0": 0, "12": 12, " 3 ": 3} {
		got, err := ParseTail(value)
		if err != nil || got != want {
			t.Errorf("ParseTail(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
	for _, value := range []string{"-1", "x", "1.5"} {
		if _, err := ParseTail(value); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("ParseTail(%q) error = %v, want ErrInvalidOptions", value, err)
		}
	}

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	if got, err := ParseTimeBound("", now); err != nil || !got.IsZero() {
		t.Errorf("empty time bound = %v, %v", got, err)
	}
	if got, err := ParseTimeBound("2026-12-24T11:00:00Z", now); err != nil || !got.Equal(now.Add(-time.Hour)) {
		t.Errorf("RFC3339 time bound = %v, %v", got, err)
	}
	if got, err := ParseTimeBound("42m", now); err != nil || !got.Equal(now.Add(-42*time.Minute)) {
		t.Errorf("relative time bound = %v, %v", got, err)
	}
	for _, value := range []string{"bad", "-1s", "2026-12-24"} {
		if _, err := ParseTimeBound(value, now); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("ParseTimeBound(%q) error = %v, want ErrInvalidOptions", value, err)
		}
	}
}

func TestReadWritesFilteredTailAndFormattedLines(t *testing.T) {
	t1 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	content := encodedLog(t, t1, "stdout", "one") +
		encodedLog(t, t2, "stderr", "two") +
		encodedLog(t, t3, "combined", "three") +
		"raw line\n"
	reader, _, _, _ := logReaderFixture(t, content)

	var out strings.Builder
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err != nil {
		t.Fatalf("Read error: %v", err)
	}
	if out.String() != "one\ntwo\nthree\nraw line\n" {
		t.Errorf("default output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(), "a1b2c3d4e5",
		LogOptions{Tail: 2, Timestamps: true, Details: true}, &out); err != nil {
		t.Fatalf("formatted Read error: %v", err)
	}
	if !strings.Contains(out.String(), t3.Format(time.RFC3339Nano)+" [combined] three\n") ||
		!strings.HasSuffix(out.String(), "[combined] raw line\n") {
		t.Errorf("formatted output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1, Since: t2, Until: t2}, &out); err != nil {
		t.Fatalf("filtered Read error: %v", err)
	}
	if out.String() != "two\n" {
		t.Errorf("filtered output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: 0}, &out); err != nil {
		t.Fatalf("tail 0 Read error: %v", err)
	}
	if out.String() != "" {
		t.Errorf("tail 0 output = %q", out.String())
	}
}

func TestReadEmptyMissingAndInvalidInputs(t *testing.T) {
	reader, store, record, path := logReaderFixture(t, "")
	var out strings.Builder

	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("empty file Read = %v, output %q", err, out.String())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("missing file Read = %v, output %q", err, out.String())
	}
	record.LogPath = ""
	store.file.Jails = []jail.Jail{record}
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err != nil {
		t.Fatalf("empty log path Read = %v", err)
	}

	record.LogPath = path
	store.file.Jails = []jail.Jail{record}
	if err := reader.Read(context.Background(), "missing", LogOptions{Tail: -1}, &out); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("missing jail error = %v", err)
	}
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("nil writer error = %v", err)
	}
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -2}, &out); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("negative tail error = %v", err)
	}
	if err := reader.Read(context.Background(), "demo",
		LogOptions{Tail: -1, Since: time.Now(), Until: time.Now().Add(-time.Hour)}, &out); !errors.Is(
		err, ErrInvalidOptions) {
		t.Fatalf("reversed bounds error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := reader.Read(ctx, "demo", LogOptions{Tail: -1}, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Read error = %v", err)
	}
	store.err = errors.New("load")
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err == nil {
		t.Fatal("store failure returned no error")
	}
	store.err = nil
	if err := os.WriteFile(path, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancelAfterLoad := context.WithCancel(context.Background())
	store.onLoad = cancelAfterLoad
	if err := reader.Read(cancelCtx, "demo", LogOptions{Tail: -1}, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation after load error = %v", err)
	}
	store.onLoad = nil
}

func TestReadReportsFileFailuresMalformedTruncatedAndWriteErrors(t *testing.T) {
	reader, _, _, path := logReaderFixture(t, "first\nsecond")
	var out strings.Builder
	err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out)
	if !errors.Is(err, ErrLogTruncated) || out.String() != "first\n" {
		t.Fatalf("truncated Read = %v, output %q", err, out.String())
	}

	reader, _, _, _ = logReaderFixture(t, "2026-12-24T12:30:00Z\tcombined\n")
	err = reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out)
	if !errors.Is(err, ErrLogMalformed) {
		t.Fatalf("malformed Read error = %v", err)
	}

	reader, _, _, _ = logReaderFixture(t, "line\n")
	err = reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, failingLogWriter{})
	if !errors.Is(err, ErrLogWrite) {
		t.Fatalf("write failure error = %v", err)
	}

	reader, _, _, _ = logReaderFixture(t, "")
	reader.openFile = func(string) (*os.File, error) { return nil, errors.New("open") }
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err == nil {
		t.Fatal("open failure returned no error")
	}

	reader, _, _, _ = logReaderFixture(t, "line\n")
	reader.statPath = func(string) (os.FileInfo, error) { return nil, errors.New("stat") }
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err == nil {
		t.Fatal("stat failure returned no error")
	}

	reader, _, _, path = logReaderFixture(t, "line\n")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	reader.openFile = func(string) (*os.File, error) { return file, nil }
	if err := reader.Read(context.Background(), "demo", LogOptions{Tail: -1}, &out); err == nil {
		t.Fatal("closed file read returned no error")
	}
}

func TestReadFollowStreamsAppendsAndCancels(t *testing.T) {
	reader, _, _, path := logReaderFixture(t, encodedLog(t, time.Now(), "stdout", "one"))
	reader.PollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	buffer := &safeBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- reader.Read(ctx, "demo", LogOptions{Follow: true, Tail: -1}, buffer)
	}()
	waitForLog(t, buffer, "one\n")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(encodedLog(t, time.Now().Add(time.Second), "combined", "two")); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	waitForLog(t, buffer, "two\n")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("follow cancellation error = %v", err)
	}
	if buffer.String() != "one\ntwo\n" {
		t.Errorf("follow output = %q", buffer.String())
	}
}

func TestReadFollowEndsOnRemovalAndDetectsTruncationAndRotation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file replacement and removal semantics differ on Windows")
	}
	t.Run("removal", func(t *testing.T) {
		reader, _, _, path := logReaderFixture(t, encodedLog(t, time.Now(), "stdout", "one"))
		reader.PollInterval = 5 * time.Millisecond
		buffer := &safeBuffer{}
		done := make(chan error, 1)
		go func() { done <- reader.Read(context.Background(), "demo", LogOptions{Follow: true, Tail: -1}, buffer) }()
		waitForLog(t, buffer, "one\n")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("follow after removal error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow did not end after log removal")
		}
	})

	t.Run("truncation", func(t *testing.T) {
		reader, _, _, path := logReaderFixture(t, "one\ntwo\nthree\n")
		reader.PollInterval = 5 * time.Millisecond
		buffer := &safeBuffer{}
		done := make(chan error, 1)
		go func() { done <- reader.Read(context.Background(), "demo", LogOptions{Follow: true, Tail: -1}, buffer) }()
		waitForLog(t, buffer, "three\n")
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if !errors.Is(err, ErrLogTruncated) {
				t.Fatalf("follow truncation error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow did not detect truncation")
		}
	})

	t.Run("rotation", func(t *testing.T) {
		reader, _, _, path := logReaderFixture(t, "one\n")
		reader.PollInterval = 5 * time.Millisecond
		buffer := &safeBuffer{}
		done := make(chan error, 1)
		go func() { done <- reader.Read(context.Background(), "demo", LogOptions{Follow: true, Tail: -1}, buffer) }()
		waitForLog(t, buffer, "one\n")
		replacement := filepath.Join(filepath.Dir(path), "replacement.log")
		if err := os.WriteFile(replacement, []byte("new\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if !errors.Is(err, ErrLogRotated) {
				t.Fatalf("follow rotation error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow did not detect rotation")
		}
	})
}

func TestReadFollowReportsWriteFailureOnNewLine(t *testing.T) {
	reader, _, _, path := logReaderFixture(t, "first\n")
	reader.PollInterval = 5 * time.Millisecond
	writer := &failAfterWriter{remaining: 1}
	done := make(chan error, 1)
	go func() { done <- reader.Read(context.Background(), "demo", LogOptions{Follow: true, Tail: -1}, writer) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && writer.Writes() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if writer.Writes() == 0 {
		t.Fatal("initial follow output was not written")
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("second\n"); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrLogWrite) {
			t.Fatalf("follow write error = %v, want ErrLogWrite", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follow did not report new-line write failure")
	}
}

type failAfterWriter struct {
	mu        sync.Mutex
	remaining int
	writes    int
}

func (w *failAfterWriter) Writes() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes++
	if w.remaining <= 0 {
		return 0, errors.New("write failed")
	}
	w.remaining--
	return len(p), nil
}

func TestReadFollowReportsStatFailureAndUsesMinimumPoll(t *testing.T) {
	reader, _, _, _ := logReaderFixture(t, "one\n")
	reader.PollInterval = 0
	buffer := &safeBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- reader.Read(ctx, "demo", LogOptions{Follow: true, Tail: -1}, buffer) }()
	waitForLog(t, buffer, "one\n")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("zero-poll follow cancellation error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("zero-poll follow did not exit on cancellation")
	}

	reader, _, _, _ = logReaderFixture(t, "one\n")
	reader.PollInterval = 5 * time.Millisecond
	calls := 0
	reader.statPath = func(name string) (os.FileInfo, error) {
		calls++
		if calls > 1 {
			return nil, errors.New("stat poll")
		}
		return os.Stat(name)
	}
	err := reader.Read(context.Background(), "demo", LogOptions{Follow: true, Tail: -1}, &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "stat poll") {
		t.Fatalf("follow stat error = %v", err)
	}
}
