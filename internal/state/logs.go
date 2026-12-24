package state

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// ErrInvalidLogPath reports a jail log path that escapes the configured log
// directory or does not match the jail identifier.
var ErrInvalidLogPath = errors.New("invalid jail log path")

// LogRecord is the derived metadata of one jail's captured combined output.
type LogRecord struct {
	JailID    string    `json:"jail_id"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	SizeBytes int64     `json:"size_bytes"`
	Truncated bool      `json:"truncated"`
}

// LogPath returns the managed per-jail combined log path below logDir.
func LogPath(logDir, jailID string) (string, error) {
	if logDir == "" || !filepath.IsAbs(logDir) || hasControl(logDir) ||
		filepath.Clean(logDir) != logDir {
		return "", fmt.Errorf("%w: log directory %q must be a normalized absolute path", ErrInvalidLogPath, logDir)
	}
	if !jailIDPattern.MatchString(jailID) {
		return "", fmt.Errorf("%w: jail id %q is not ten lowercase hexadecimal characters", ErrInvalidLogPath, jailID)
	}
	return filepath.Join(logDir, "logs", jailID+".log"), nil
}

func validJailLogPath(jailID, path string) bool {
	if path == "" {
		return true
	}
	if hasControl(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	logDir := filepath.Dir(filepath.Dir(path))
	expected, err := LogPath(logDir, jailID)
	return err == nil && expected == path
}
