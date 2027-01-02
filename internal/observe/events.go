package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/state"
)

// ErrEventLogMalformed reports a malformed or truncated event log record.
var ErrEventLogMalformed = errors.New("malformed event log")

// EventOptions controls one event-log read.
type EventOptions struct {
	Filter string
	Since  time.Time
	Until  time.Time
	Format string
}

// EventReader reads captured state events.
type EventReader interface {
	Read(ctx context.Context, opts EventOptions, w io.Writer) error
}

// EventLogReader reads events.jsonl from a data directory.
type EventLogReader struct {
	dataDir  string
	readFile func(string) ([]byte, error)
}

var _ EventReader = (*EventLogReader)(nil)

// NewEventReader returns a reader for the data directory's events.jsonl.
func NewEventReader(dataDir string) *EventLogReader {
	return &EventLogReader{dataDir: dataDir, readFile: os.ReadFile}
}

type eventFilter struct {
	key   string
	value string
}

// ValidateEventFilter validates a comma-separated key=value event filter.
func ValidateEventFilter(raw string) error {
	_, err := parseEventFilter(raw)
	return err
}

func parseEventFilter(raw string) ([]eventFilter, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parts := strings.Split(trimmed, ",")
	filters := make([]eventFilter, 0, len(parts))
	for _, part := range parts {
		key, value, ok := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("%w: invalid event filter %q", ErrInvalidOptions, raw)
		}
		switch key {
		case "action", "subject", "outcome":
		default:
			return nil, fmt.Errorf("%w: unsupported event filter key %q", ErrInvalidOptions, key)
		}
		filters = append(filters, eventFilter{key: key, value: value})
	}
	return filters, nil
}

// Read loads events.jsonl, applies filters and renders matching records in
// append order. Valid prior records are still rendered when a later line is
// malformed or truncated.
func (r *EventLogReader) Read(ctx context.Context, opts EventOptions, w io.Writer) error {
	if w == nil {
		return fmt.Errorf("%w: output writer is required", ErrInvalidOptions)
	}
	mode, template, err := format.ParseFormat(opts.Format)
	if err != nil {
		return err
	}
	filters, err := parseEventFilter(opts.Filter)
	if err != nil {
		return err
	}
	if !opts.Since.IsZero() && !opts.Until.IsZero() && opts.Since.After(opts.Until) {
		return fmt.Errorf("%w: since is after until", ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(r.dataDir, state.EventsName)
	data, err := r.readFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = nil
	} else if err != nil {
		return fmt.Errorf("reading event log %s: %w", path, err)
	}
	events, readErr := parseEvents(data, path, filters, opts)
	formatter := format.New(eventColumns())
	formatter.Template = template
	if err := formatter.Render(w, mode, events); err != nil {
		return err
	}
	return readErr
}

func parseEvents(data []byte, path string, filters []eventFilter, opts EventOptions) ([]state.Event, error) {
	events := make([]state.Event, 0)
	if len(data) == 0 {
		return events, nil
	}
	truncated := data[len(data)-1] != '\n'
	content := string(data)
	if truncated {
		if index := strings.LastIndexByte(content, '\n'); index >= 0 {
			content = content[:index]
		} else {
			content = ""
		}
	}
	if content != "" {
		lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
		for index, line := range lines {
			raw := strings.TrimSpace(line)
			if raw == "" {
				return events, fmt.Errorf("%w: %s: line %d is empty", ErrEventLogMalformed, path, index+1)
			}
			var event state.Event
			if err := json.Unmarshal([]byte(raw), &event); err != nil {
				return events, fmt.Errorf("%w: %s: line %d: %v", ErrEventLogMalformed, path, index+1, err)
			}
			if err := validateEvent(event); err != nil {
				return events, fmt.Errorf("%w: %s: line %d: %v", ErrEventLogMalformed, path, index+1, err)
			}
			event.Subject = state.RedactString(event.Subject)
			event.Detail = state.SafeDetail(event.Detail)
			if matchesEvent(event, filters, opts) {
				events = append(events, event)
			}
		}
	}
	if truncated {
		return events, fmt.Errorf("%w: %s: truncated trailing record", ErrEventLogMalformed, path)
	}
	return events, nil
}

func validateEvent(event state.Event) error {
	if event.SchemaVersion != state.SchemaVersion {
		return fmt.Errorf("schema_version %d is not %d", event.SchemaVersion, state.SchemaVersion)
	}
	if event.Timestamp.IsZero() {
		return errors.New("timestamp is missing")
	}
	if strings.TrimSpace(event.Action) == "" {
		return errors.New("action is missing")
	}
	switch event.Outcome {
	case state.OutcomeSuccess, state.OutcomeFailure, state.OutcomeWarning:
	default:
		return fmt.Errorf("unknown outcome %q", event.Outcome)
	}
	return nil
}

func matchesEvent(event state.Event, filters []eventFilter, opts EventOptions) bool {
	for _, filter := range filters {
		var actual string
		switch filter.key {
		case "action":
			actual = event.Action
		case "subject":
			actual = event.Subject
		case "outcome":
			actual = event.Outcome
		}
		if actual != filter.value {
			return false
		}
	}
	if !opts.Since.IsZero() && event.Timestamp.Before(opts.Since) {
		return false
	}
	if !opts.Until.IsZero() && event.Timestamp.After(opts.Until) {
		return false
	}
	return true
}

func eventColumns() []format.Column {
	return []format.Column{
		{Header: "TIMESTAMP", Field: "timestamp"},
		{Header: "ACTION", Field: "action"},
		{Header: "SUBJECT", Field: "subject"},
		{Header: "OUTCOME", Field: "outcome"},
		{Header: "DETAIL", Field: "detail"},
	}
}
