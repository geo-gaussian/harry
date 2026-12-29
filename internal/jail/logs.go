package jail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/runner"
)

// ErrLogLine reports a captured log line with invalid metadata.
var ErrLogLine = errors.New("malformed log line")

// LogStreamCombined marks merged workload stdout and stderr records.
const LogStreamCombined = "combined"

// LogLine is one parsed captured-output record. Raw plain lines are returned
// with a zero timestamp and the combined stream.
type LogLine struct {
	Timestamp time.Time
	Stream    string
	Text      string
}

// FormatLogLine renders one timestamped combined-output record.
func FormatLogLine(timestamp time.Time, stream, text string) string {
	return timestamp.UTC().Format(time.RFC3339) + "\t" + stream + "\t" + text
}

// ParseLogLine parses a captured-output record. Plain lines without metadata
// remain compatible as combined output with no timestamp.
func ParseLogLine(raw string) (LogLine, error) {
	line := strings.TrimSuffix(raw, "\n")
	line = strings.TrimSuffix(line, "\r")
	first, rest, hasMetadata := strings.Cut(line, "\t")
	if !hasMetadata {
		return LogLine{Stream: LogStreamCombined, Text: line}, nil
	}
	timestamp, err := time.Parse(time.RFC3339Nano, first)
	if err != nil {
		return LogLine{Stream: LogStreamCombined, Text: line}, nil
	}
	stream, text, ok := strings.Cut(rest, "\t")
	if !ok || stream == "" {
		return LogLine{}, fmt.Errorf("%w: missing stream or message", ErrLogLine)
	}
	switch stream {
	case LogStreamCombined, "stdout", "stderr":
	default:
		return LogLine{}, fmt.Errorf("%w: unknown stream %q", ErrLogLine, stream)
	}
	return LogLine{Timestamp: timestamp.UTC(), Stream: stream, Text: text}, nil
}

func validJailLogPath(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || hasControl(path) {
		return fmt.Errorf("%w: log path %q must be a cleaned absolute path", ErrInvalidParams, path)
	}
	return nil
}

func openLogFile(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

func (a *Adapter) startJail(ctx context.Context, params Params) (runner.Result, error) {
	args := []string{"-f", params.ConfigPath, "-c"}
	if params.LogWriter != nil {
		return a.runner.RunOutput(ctx, params.LogWriter, params.LogWriter, a.jailBinary, args...)
	}
	if params.LogPath == "" {
		return a.runner.Run(ctx, a.jailBinary, args...)
	}
	if err := validJailLogPath(params.LogPath); err != nil {
		return runner.Result{}, err
	}
	if err := a.mkdirAll(filepath.Dir(params.LogPath), 0o700); err != nil {
		return runner.Result{}, fmt.Errorf("creating log directory for %s: %w", params.Name, err)
	}
	logFile, err := a.openLog(params.LogPath)
	if err != nil {
		return runner.Result{}, fmt.Errorf("opening log for %s: %w", params.Name, err)
	}
	result, runErr := a.runner.RunOutput(ctx, logFile, logFile, a.jailBinary, args...)
	closeErr := logFile.Close()
	if runErr != nil {
		if closeErr != nil {
			return result, errors.Join(runErr, fmt.Errorf("closing log for %s: %w", params.Name, closeErr))
		}
		return result, runErr
	}
	if closeErr != nil {
		return result, fmt.Errorf("closing log for %s: %w", params.Name, closeErr)
	}
	return result, nil
}
