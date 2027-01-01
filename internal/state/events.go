package state

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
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

var (
	redactURLPattern   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
	redactQueryPattern = regexp.MustCompile(
		`(?i)([?&](?:access[_-]?token|api[_-]?key|auth|authorization|` +
			`credential|credentials|key|password|passwd|secret|token)=)[^&\s]+`,
	)
	redactAuthorizationPattern = regexp.MustCompile(
		`(?i)\b(authorization)\s*[=:]\s*(?:(?:bearer|basic)\s+)?[^\s,;]+`,
	)
	redactPairPattern = regexp.MustCompile(
		`(?i)\b((?:[a-z0-9]+[_-])*(?:access[_-]?token|api[_-]?key|` +
			`authorization|auth|credential|credentials|env|environment|` +
			`key|password|passwd|secret|token))\s*[=:]\s*[^\s,;&]+`,
	)
)

// RedactString removes quoted and unquoted credentials, URL userinfo, secret
// query values and secret-like key/value pairs from text output.
func RedactString(value string) string {
	value = redactURLPattern.ReplaceAllString(value, `${1}***@`)
	value = redactQueryPattern.ReplaceAllString(value, `${1}***`)
	value = redactAuthorizationPattern.ReplaceAllString(value, `${1}=***`)
	return redactPairPattern.ReplaceAllString(value, `${1}=***`)
}

func sensitiveDetailKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(key, "-", "_")))
	switch normalized {
	case "auth", "authorization", "credential", "credentials", "env",
		"environment", "key", "passwd", "password", "secret", "secrets",
		"token", "value", "values":
		return true
	}
	if strings.HasPrefix(normalized, "env_") {
		return true
	}
	for _, suffix := range []string{
		"_credential", "_credentials", "_key", "_passwd", "_password", "_secret", "_token",
	} {
		if strings.HasSuffix(normalized, suffix) {
			return true
		}
	}
	return false
}

// SafeDetail returns a copy of detail with sensitive keys removed and
// credential-like string values redacted recursively.
func SafeDetail(detail map[string]any) map[string]any {
	if len(detail) == 0 {
		return nil
	}
	safe := safeDetailMap(detail)
	if len(safe) == 0 {
		return nil
	}
	return safe
}

func safeDetailMap(detail map[string]any) map[string]any {
	safe := make(map[string]any, len(detail))
	for key, value := range detail {
		if sensitiveDetailKey(key) {
			continue
		}
		cleaned, keep := safeDetailValue(value)
		if keep {
			safe[key] = cleaned
		}
	}
	return safe
}

func safeDetailValue(value any) (any, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, true
	case string:
		return RedactString(typed), true
	case map[string]any:
		cleaned := safeDetailMap(typed)
		if len(cleaned) == 0 {
			return nil, false
		}
		return cleaned, true
	case map[string]string:
		cleaned := make(map[string]string, len(typed))
		for key, item := range typed {
			if sensitiveDetailKey(key) {
				continue
			}
			cleaned[key] = RedactString(item)
		}
		if len(cleaned) == 0 {
			return nil, false
		}
		return cleaned, true
	case []any:
		cleaned := make([]any, 0, len(typed))
		for _, item := range typed {
			if value, keep := safeDetailValue(item); keep {
				cleaned = append(cleaned, value)
			}
		}
		return cleaned, true
	case []string:
		cleaned := make([]string, len(typed))
		for index, item := range typed {
			cleaned[index] = RedactString(item)
		}
		return cleaned, true
	default:
		return value, true
	}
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
	event.Subject = RedactString(event.Subject)
	event.Detail = SafeDetail(event.Detail)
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
