package state

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAppendEventWritesOneLine(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	event := Event{
		Timestamp: time.Date(2026, 12, 8, 3, 0, 2, 0, time.UTC),
		Action:    "jail.run",
		Subject:   "a1b2c3d4e5",
		Outcome:   OutcomeSuccess,
		Detail:    map[string]any{"address": "10.0.0.2"},
	}

	if err := store.AppendEvent(context.Background(), event); err != nil {
		t.Fatalf("AppendEvent error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, EventsName))
	if err != nil {
		t.Fatalf("read event log: %v", err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Error("event line is not newline-terminated")
	}
	if strings.Count(strings.TrimSuffix(string(data), "\n"), "\n") != 0 {
		t.Error("one append wrote more than one line")
	}

	var written Event
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if written.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %d, want %d", written.SchemaVersion, SchemaVersion)
	}
	if !written.Timestamp.Equal(event.Timestamp) {
		t.Errorf("Timestamp = %v, want %v", written.Timestamp, event.Timestamp)
	}
	if written.Detail["address"] != "10.0.0.2" {
		t.Errorf("Detail = %v, want the address", written.Detail)
	}

	info, err := os.Stat(filepath.Join(dir, EventsName))
	if err != nil {
		t.Fatalf("stat event log: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("event log mode = %o, want 600", info.Mode().Perm())
	}
}

func TestAppendEventFillsTheTimestamp(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	event := Event{Action: "host.setup", Outcome: OutcomeWarning}

	if err := store.AppendEvent(context.Background(), event); err != nil {
		t.Fatalf("AppendEvent error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, EventsName))
	if err != nil {
		t.Fatalf("read event log: %v", err)
	}
	var written Event
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if written.Timestamp.IsZero() {
		t.Error("Timestamp was not filled")
	}
	if written.Detail != nil {
		t.Errorf("Detail = %v, want it omitted", written.Detail)
	}
}

func TestAppendEventAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	first := New(dir)
	if err := first.AppendEvent(ctx, Event{Action: "jail.run", Outcome: OutcomeSuccess}); err != nil {
		t.Fatalf("first append error: %v", err)
	}
	second := New(dir)
	if err := second.AppendEvent(ctx, Event{Action: "jail.stop", Outcome: OutcomeSuccess}); err != nil {
		t.Fatalf("second append error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, EventsName))
	if err != nil {
		t.Fatalf("read event log: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("event log has %d lines, want 2", len(lines))
	}
}

func TestAppendEventRefusesAPartialLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, EventsName)
	if err := os.WriteFile(path, []byte(`{"action":"jail.run"}`), 0o600); err != nil {
		t.Fatalf("write partial log: %v", err)
	}

	err := New(dir).AppendEvent(context.Background(), Event{Action: "jail.stop", Outcome: OutcomeSuccess})
	if !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("AppendEvent error = %v, want ErrStateCorrupt", err)
	}

	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("read event log: %v", readErr)
	}
	if string(data) != `{"action":"jail.run"}` {
		t.Errorf("event log changed to %q", data)
	}
}

func TestAppendEventValidatesTheEvent(t *testing.T) {
	store := New(t.TempDir())
	ctx := context.Background()

	if err := store.AppendEvent(ctx, Event{Outcome: OutcomeSuccess}); !errors.Is(err, ErrInvalidEvent) {
		t.Errorf("AppendEvent without an action error = %v, want ErrInvalidEvent", err)
	}
	if err := store.AppendEvent(ctx, Event{Action: "jail.run", Outcome: "maybe"}); !errors.Is(err, ErrInvalidEvent) {
		t.Errorf("AppendEvent with an unknown outcome error = %v, want ErrInvalidEvent", err)
	}
}

func TestAppendEventRejectsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := New(t.TempDir()).AppendEvent(ctx, Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("AppendEvent error = %v, want context.Canceled", err)
	}
}

func TestAppendEventReportsAnOpenError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return nil, errors.New("open failed")
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsAStatError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{statErr: errors.New("stat failed")}, nil
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsAReadError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{hasSize: true, statSize: 1, readErr: errors.New("read failed")}, nil
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsAWriteError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{writeErr: errors.New("write failed")}, nil
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsASyncError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{syncErr: errors.New("sync failed")}, nil
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsACloseError(t *testing.T) {
	store, _ := newFakeStore(func(string) (stateFile, error) {
		return &fakeFile{closeErr: errors.New("close failed")}, nil
	})

	err := store.AppendEvent(context.Background(), Event{Action: "jail.run", Outcome: OutcomeSuccess})
	if err == nil {
		t.Fatal("AppendEvent returned no error")
	}
}

func TestAppendEventReportsAnEncodingError(t *testing.T) {
	store := New(t.TempDir())
	event := Event{
		Action:  "jail.run",
		Outcome: OutcomeSuccess,
		Detail:  map[string]any{"bad": make(chan int)},
	}

	if err := store.AppendEvent(context.Background(), event); err == nil {
		t.Fatal("AppendEvent returned no error for a detail that cannot be marshalled")
	}
}

func TestSafeDetailFiltersSensitiveKeys(t *testing.T) {
	if got := SafeDetail(nil); got != nil {
		t.Errorf("SafeDetail(nil) = %v", got)
	}
	if got := SafeDetail(map[string]any{"ENV": "secret", "token": "x"}); got != nil {
		t.Errorf("SafeDetail(all sensitive) = %v", got)
	}
	got := SafeDetail(map[string]any{
		"from_version": 1, "to_version": 2, "image": "demo:latest", "Value": "secret",
	})
	if len(got) != 3 || got["from_version"] != 1 || got["image"] != "demo:latest" {
		t.Errorf("SafeDetail = %v", got)
	}
	if _, ok := got["Value"]; ok {
		t.Error("SafeDetail kept a sensitive key")
	}
}
