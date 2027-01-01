package observe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

// Error classes reported by log reading and parsing.
var (
	ErrInvalidOptions = errors.New("invalid log options")
	ErrJailNotFound   = errors.New("jail not found")
	ErrLogMalformed   = errors.New("malformed log file")
	ErrLogTruncated   = errors.New("log file was truncated")
	ErrLogRotated     = errors.New("log file was rotated")
	ErrLogWrite       = errors.New("writing log output")
)

// LogOptions controls one log read.
type LogOptions struct {
	Follow     bool
	Tail       int // -1 selects all lines; 0 selects none
	Since      time.Time
	Until      time.Time
	Timestamps bool
	Details    bool
}

// LogReader reads captured jail output.
type LogReader interface {
	Read(ctx context.Context, jailID string, opts LogOptions, w io.Writer) error
}

// JailLogReader reads logs from the state store's absolute log paths.
type JailLogReader struct {
	store        state.Store
	PollInterval time.Duration
	openFile     func(string) (*os.File, error)
	statPath     func(string) (fs.FileInfo, error)
}

var _ LogReader = (*JailLogReader)(nil)

// NewLogReader returns a reader over the configured jail state store.
func NewLogReader(store state.Store) *JailLogReader {
	return &JailLogReader{
		store:        store,
		PollInterval: 100 * time.Millisecond,
		openFile:     os.Open,
		statPath:     os.Stat,
	}
}

// ParseTail parses --tail: "all" or a non-negative integer.
func ParseTail(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.EqualFold(trimmed, "all") {
		return -1, nil
	}
	count, err := strconv.Atoi(trimmed)
	if err != nil || count < 0 {
		return 0, fmt.Errorf("%w: invalid tail %q", ErrInvalidOptions, value)
	}
	return count, nil
}

// ParseTimeBound parses an RFC3339 timestamp or relative duration such as
// 42m ago, relative to now. An empty value returns the zero time.
func ParseTimeBound(value string, now time.Time) (time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, nil
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC(), nil
	}
	duration, err := time.ParseDuration(trimmed)
	if err == nil && duration >= 0 {
		return now.UTC().Add(-duration), nil
	}
	return time.Time{}, fmt.Errorf("%w: invalid time bound %q", ErrInvalidOptions, value)
}

type logEntry struct {
	timestamp time.Time
	stream    string
	text      string
}

// Read resolves ref to a jail record and writes its selected captured output.
func (r *JailLogReader) Read(ctx context.Context, ref string, opts LogOptions, w io.Writer) error {
	if w == nil {
		return fmt.Errorf("%w: output writer is required", ErrInvalidOptions)
	}
	if opts.Tail < -1 {
		return fmt.Errorf("%w: tail %d must be -1 or non-negative", ErrInvalidOptions, opts.Tail)
	}
	if !opts.Since.IsZero() && !opts.Until.IsZero() && opts.Since.After(opts.Until) {
		return fmt.Errorf("%w: since is after until", ErrInvalidOptions)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	records, err := r.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails: %w", err)
	}
	record, ok := resolveJail(records.Jails, ref)
	if !ok {
		return fmt.Errorf("%w: %s", ErrJailNotFound, ref)
	}
	if record.LogPath == "" {
		return nil
	}
	file, err := r.openFile(record.LogPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening log %s: %w", record.LogPath, err)
	}
	defer func() { _ = file.Close() }()

	info, err := r.statPath(record.LogPath)
	if err != nil {
		return fmt.Errorf("stat log %s: %w", record.LogPath, err)
	}
	return r.readEntries(ctx, file, info, record.LogPath, opts, w, logSecrets(record.Env))
}

func logSecrets(env map[string]string) []string {
	secrets := make([]string, 0, len(env))
	seen := make(map[string]bool, len(env))
	for _, value := range env {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		secrets = append(secrets, value)
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return secrets
}

func redactLogText(text string, secrets []string) string {
	text = state.RedactString(text)
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, "***")
	}
	return text
}

func resolveJail(records []jail.Jail, ref string) (jail.Jail, bool) {
	for _, record := range records {
		if record.ID == ref {
			return record, true
		}
	}
	for _, record := range records {
		if record.Name == ref {
			return record, true
		}
	}
	return jail.Jail{}, false
}

func (r *JailLogReader) readEntries(ctx context.Context, file *os.File, info os.FileInfo,
	path string, opts LogOptions, w io.Writer, secrets []string) error {
	offset := int64(0)
	pending := ""
	initial := true
	initialEntries := make([]logEntry, 0)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if info.Size() > offset {
			buffer := make([]byte, info.Size()-offset)
			read, err := file.ReadAt(buffer, offset)
			if read > 0 {
				offset += int64(read)
				pending += string(buffer[:read])
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("reading log %s: %w", path, err)
			}
			for {
				newline := strings.IndexByte(pending, '\n')
				if newline < 0 {
					break
				}
				raw := pending[:newline]
				pending = pending[newline+1:]
				entry, parseErr := parseLogEntry(raw, info.ModTime(), path, secrets)
				if parseErr != nil {
					return parseErr
				}
				if initial {
					initialEntries = append(initialEntries, entry)
				} else if matchesFilters(entry, opts) {
					if writeErr := writeLogEntry(w, entry, opts); writeErr != nil {
						return writeErr
					}
				}
			}
		}
		if initial {
			if err := writeInitial(w, initialEntries, opts); err != nil {
				return err
			}
			initial = false
		}
		if !opts.Follow {
			if pending != "" {
				return fmt.Errorf("%w: %s", ErrLogTruncated, path)
			}
			return nil
		}

		wait := r.PollInterval
		if wait <= 0 {
			wait = 100 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		next, err := r.statPath(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("stat log %s: %w", path, err)
		}
		if !os.SameFile(info, next) {
			return fmt.Errorf("%w: %s", ErrLogRotated, path)
		}
		if next.Size() < offset {
			return fmt.Errorf("%w: %s", ErrLogTruncated, path)
		}
		info = next
	}
}

func parseLogEntry(raw string, fallback time.Time, path string, secrets []string) (logEntry, error) {
	line, err := jail.ParseLogLine(raw)
	if err != nil {
		return logEntry{}, fmt.Errorf("%w: %s: %v", ErrLogMalformed, path, err)
	}
	timestamp := line.Timestamp
	if timestamp.IsZero() {
		timestamp = fallback
	}
	return logEntry{
		timestamp: timestamp, stream: line.Stream,
		text: redactLogText(line.Text, secrets),
	}, nil
}

func matchesFilters(entry logEntry, opts LogOptions) bool {
	if !opts.Since.IsZero() && entry.timestamp.Before(opts.Since) {
		return false
	}
	if !opts.Until.IsZero() && entry.timestamp.After(opts.Until) {
		return false
	}
	return true
}

func writeInitial(w io.Writer, entries []logEntry, opts LogOptions) error {
	filtered := make([]logEntry, 0, len(entries))
	for _, entry := range entries {
		if matchesFilters(entry, opts) {
			filtered = append(filtered, entry)
		}
	}
	if opts.Tail >= 0 && len(filtered) > opts.Tail {
		filtered = filtered[len(filtered)-opts.Tail:]
	}
	for _, entry := range filtered {
		if err := writeLogEntry(w, entry, opts); err != nil {
			return err
		}
	}
	return nil
}

func writeLogEntry(w io.Writer, entry logEntry, opts LogOptions) error {
	var line strings.Builder
	if opts.Timestamps {
		line.WriteString(entry.timestamp.UTC().Format(time.RFC3339Nano))
		line.WriteByte(' ')
	}
	if opts.Details {
		line.WriteByte('[')
		line.WriteString(entry.stream)
		line.WriteString("] ")
	}
	line.WriteString(entry.text)
	line.WriteByte('\n')
	if _, err := io.WriteString(w, line.String()); err != nil {
		return fmt.Errorf("%w: %w", ErrLogWrite, err)
	}
	return nil
}
