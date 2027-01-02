package observe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/state"
)

func eventJSON(t *testing.T, event state.Event) string {
	t.Helper()
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func eventFixture(t *testing.T, lines ...string) (*EventLogReader, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, state.EventsName)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return NewEventReader(dir), path
}

func TestEventReaderReadsFiltersFormatsAndValidates(t *testing.T) {
	t1 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	e1 := state.Event{
		SchemaVersion: state.SchemaVersion,
		Timestamp:     t1,
		Action:        "jail.start",
		Subject:       "a",
		Outcome:       state.OutcomeSuccess,
		Detail:        map[string]any{"name": "web"},
	}
	e2 := state.Event{
		SchemaVersion: state.SchemaVersion,
		Timestamp:     t2,
		Action:        "jail.stop",
		Subject:       "a",
		Outcome:       state.OutcomeWarning,
	}
	e3 := state.Event{
		SchemaVersion: state.SchemaVersion,
		Timestamp:     t3,
		Action:        "jail.rm",
		Subject:       "b",
		Outcome:       state.OutcomeFailure,
	}
	reader, _ := eventFixture(t, eventJSON(t, e1)+"\n", eventJSON(t, e2)+"\n", eventJSON(t, e3)+"\n")

	var out bytes.Buffer
	if err := reader.Read(context.Background(), EventOptions{Format: "json"}, &out); err != nil {
		t.Fatalf("Read error: %v", err)
	}
	if !strings.Contains(out.String(), `"action":"jail.start"`) || !strings.Contains(out.String(), `"action":"jail.rm"`) {
		t.Errorf("json output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(),
		EventOptions{Filter: "action=jail.stop,outcome=warning", Format: "{{.subject}}/{{.action}}"}, &out); err != nil {
		t.Fatalf("filtered Read error: %v", err)
	}
	if out.String() != "a/jail.stop\n" {
		t.Errorf("template output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(), EventOptions{Since: t2, Until: t2}, &out); err != nil {
		t.Fatalf("bounded Read error: %v", err)
	}
	if !strings.Contains(out.String(), "TIMESTAMP") || !strings.Contains(out.String(), "jail.stop") ||
		strings.Contains(out.String(), "jail.start") || strings.Contains(out.String(), "jail.rm") {
		t.Errorf("table output = %q", out.String())
	}

	out.Reset()
	if err := reader.Read(context.Background(),
		EventOptions{Filter: "subject=missing", Format: "json"}, &out); err != nil {
		t.Fatalf("no-match Read error: %v", err)
	}
	if out.String() != "[]\n" {
		t.Errorf("empty json output = %q", out.String())
	}

	missing := NewEventReader(t.TempDir())
	out.Reset()
	if err := missing.Read(context.Background(), EventOptions{Format: "json"}, &out); err != nil ||
		out.String() != "[]\n" {
		t.Fatalf("missing log Read = %v, %q", err, out.String())
	}

	if err := reader.Read(context.Background(), EventOptions{}, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("nil writer error = %v", err)
	}
	if err := reader.Read(context.Background(), EventOptions{Format: "{{"}, &out); !errors.Is(
		err,
		format.ErrInvalidTemplate,
	) {
		t.Fatalf("invalid format error = %v", err)
	}
	for _, filter := range []string{"missing-equals", "=value", "action=", "other=value"} {
		if err := reader.Read(context.Background(), EventOptions{Filter: filter}, &out); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Errorf("filter %q error = %v, want ErrInvalidOptions", filter, err)
		}
	}
	if err := ValidateEventFilter("action=jail.start"); err != nil {
		t.Errorf("ValidateEventFilter error: %v", err)
	}
	if err := reader.Read(context.Background(), EventOptions{Since: t2, Until: t1}, &out); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Fatalf("reversed bounds error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := reader.Read(ctx, EventOptions{}, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Read error = %v", err)
	}
	reader.readFile = func(string) ([]byte, error) { return nil, errors.New("read") }
	if err := reader.Read(context.Background(), EventOptions{}, &out); err == nil {
		t.Fatal("read failure returned no error")
	}
}

func TestEventReaderRedactsSecretsInStoredRecords(t *testing.T) {
	dir := t.TempDir()
	raw := `{"schema_version":1,"timestamp":"2026-12-24T10:00:00Z",` +
		`"action":"jail.run","subject":"https://user:pass@example.test/x?token=abc",` +
		`"outcome":"success","detail":{"env":"topsecret","note":"password=hunter2","url":"https://u:p@host/x"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, state.EventsName), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	reader := NewEventReader(dir)
	var out bytes.Buffer
	if err := reader.Read(context.Background(), EventOptions{Format: "json"}, &out); err != nil {
		t.Fatalf("Read error: %v", err)
	}
	output := out.String()
	for _, secret := range []string{"user:pass", "topsecret", "hunter2", "u:p"} {
		if strings.Contains(output, secret) {
			t.Errorf("event output leaked %q: %s", secret, output)
		}
	}
	if !strings.Contains(output, "password=***") || !strings.Contains(output, "https://***@host/x") {
		t.Errorf("redacted event output = %s", output)
	}
}

func TestEventReaderReportsMalformedTruncatedAndWriteFailures(t *testing.T) {
	valid := state.Event{SchemaVersion: state.SchemaVersion, Timestamp: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		Action: "jail.start", Subject: "a", Outcome: state.OutcomeSuccess}
	validLine := eventJSON(t, valid)
	for _, testCase := range []struct {
		name    string
		bad     string
		wantOut bool
	}{
		{name: "malformed json", bad: "{", wantOut: true},
		{name: "blank line", bad: "", wantOut: true},
		{name: "bad schema",
			bad: `{"schema_version":2,"timestamp":"2026-12-24T10:00:00Z","action":"x","outcome":"success"}`},
		{name: "missing timestamp", bad: `{"schema_version":1,"action":"x","outcome":"success"}`},
		{name: "missing action", bad: `{"schema_version":1,"timestamp":"2026-12-24T10:00:00Z","outcome":"success"}`},
		{name: "bad outcome",
			bad: `{"schema_version":1,"timestamp":"2026-12-24T10:00:00Z","action":"x","outcome":"maybe"}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			reader, _ := eventFixture(t, validLine+"\n", testCase.bad+"\n")
			var out bytes.Buffer
			err := reader.Read(context.Background(), EventOptions{Format: "json"}, &out)
			if !errors.Is(err, ErrEventLogMalformed) {
				t.Fatalf("Read error = %v, want ErrEventLogMalformed", err)
			}
			if testCase.wantOut && !strings.Contains(out.String(), `"action":"jail.start"`) {
				t.Errorf("prior valid output = %q", out.String())
			}
		})
	}
	reader, _ := eventFixture(t, validLine)
	var out bytes.Buffer
	if err := reader.Read(context.Background(), EventOptions{Format: "json"}, &out); !errors.Is(
		err,
		ErrEventLogMalformed,
	) ||
		out.String() != "[]\n" {
		t.Fatalf("truncated only Read = %v, %q", err, out.String())
	}
	reader, _ = eventFixture(t, validLine+"\n", validLine[:10])
	out.Reset()
	if err := reader.Read(context.Background(), EventOptions{Format: "json"}, &out); !errors.Is(
		err,
		ErrEventLogMalformed,
	) ||
		!strings.Contains(out.String(), `"action":"jail.start"`) {
		t.Fatalf("truncated trailing Read = %v, %q", err, out.String())
	}
	reader, _ = eventFixture(t, validLine+"\n")
	if err := reader.Read(context.Background(), EventOptions{Format: "json"}, failingLogWriter{}); err == nil ||
		!strings.Contains(err.Error(), "write failed") {
		t.Fatalf("write failure error = %v", err)
	}
}
