package state

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// Phase 2 event actions. Detail maps must use safe metadata only.
const (
	ActionBuildStart     = "build.start"
	ActionBuildStep      = "build.step"
	ActionBuildHit       = "build.cache.hit"
	ActionBuildSkip      = "build.cache.skip"
	ActionBuildFail      = "build.fail"
	ActionBuildWarn      = "build.warn"
	ActionBuildDone      = "build.complete"
	ActionImageTag       = "image.tag"
	ActionImageMove      = "image.tag.move"
	ActionImageRMI       = "image.rmi"
	ActionStateMigrate   = "state.migrate"
	ActionBuildReconcile = "build.reconcile"
)

var sensitiveDetailKeys = map[string]bool{
	"env": true, "environment": true, "secret": true, "secrets": true,
	"password": true, "token": true, "key": true, "value": true, "values": true,
}

// SafeDetail returns a copy of detail without sensitive keys or values that
// cannot be represented safely in the event log.
func SafeDetail(detail map[string]any) map[string]any {
	if len(detail) == 0 {
		return nil
	}
	safe := make(map[string]any, len(detail))
	for key, value := range detail {
		if sensitiveDetailKeys[strings.ToLower(key)] {
			continue
		}
		safe[key] = value
	}
	if len(safe) == 0 {
		return nil
	}
	return safe
}

// AppendEvent writes one newline-terminated record and flushes it with fsync. A
// partial trailing line means the log is corrupt, so the record is refused
// rather than merged into the damaged line.
func (s *FileStore) AppendEvent(ctx context.Context, event Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.validatePrivatePath(s.path(EventsName)); err != nil {
		return err
	}

	event.SchemaVersion = SchemaVersion
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	if err := event.validate(); err != nil {
		return err
	}

	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encoding event: %w", err)
	}
	data = append(data, '\n')

	path := s.path(EventsName)
	file, err := s.fs.openFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("appending %s: %w", path, err)
	}
	if err := appendAndSync(file, data); err != nil {
		_ = file.Close()
		return fmt.Errorf("appending %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("appending %s: %w", path, err)
	}
	return nil
}

func (e Event) validate() error {
	if e.Action == "" {
		return fmt.Errorf("%w: no action", ErrInvalidEvent)
	}
	switch e.Outcome {
	case OutcomeSuccess, OutcomeFailure, OutcomeWarning:
		return nil
	default:
		return fmt.Errorf("%w: unknown outcome %q", ErrInvalidEvent, e.Outcome)
	}
}

func appendAndSync(file stateFile, data []byte) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			return fmt.Errorf("%w: partial trailing event", ErrStateCorrupt)
		}
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}
