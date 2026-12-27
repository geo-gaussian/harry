package jail

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/runner"
)

func TestFormatAndParseLogLines(t *testing.T) {
	when := time.Date(2026, 12, 24, 12, 30, 0, 0, time.UTC)
	formatted := FormatLogLine(when, LogStreamCombined, "hello\tworld")
	if formatted != "2026-12-24T12:30:00Z\tcombined\thello\tworld" {
		t.Errorf("FormatLogLine = %q", formatted)
	}
	parsed, err := ParseLogLine(formatted)
	if err != nil {
		t.Fatalf("ParseLogLine error: %v", err)
	}
	if !parsed.Timestamp.Equal(when) || parsed.Stream != LogStreamCombined || parsed.Text != "hello\tworld" {
		t.Errorf("parsed = %+v", parsed)
	}

	for _, raw := range []string{"plain text", "plain\ttext", "2026-12-24T12:30:00Z"} {
		parsed, err := ParseLogLine(raw)
		if err != nil {
			t.Fatalf("ParseLogLine(%q) error: %v", raw, err)
		}
		if !parsed.Timestamp.IsZero() || parsed.Stream != LogStreamCombined || parsed.Text != raw {
			t.Errorf("ParseLogLine(%q) = %+v", raw, parsed)
		}
	}
	crlf, err := ParseLogLine("plain\r\n")
	if err != nil || crlf.Text != "plain" {
		t.Errorf("ParseLogLine CRLF = %+v, %v", crlf, err)
	}
	for _, raw := range []string{
		"2026-12-24T12:30:00Z\tcombined",
		"2026-12-24T12:30:00Z\t\ttext",
		"2026-12-24T12:30:00Z\tstdin\ttext",
	} {
		if _, err := ParseLogLine(raw); !errors.Is(err, ErrLogLine) {
			t.Errorf("ParseLogLine(%q) error = %v, want ErrLogLine", raw, err)
		}
	}
}

func TestValidJailLogPath(t *testing.T) {
	if err := validJailLogPath("/var/log/hp/logs/demo.log"); err != nil {
		t.Errorf("valid path error = %v", err)
	}
	for _, path := range []string{"", "relative.log", "/var/log/../logs/demo.log", "/var/log/bad\ndemo.log"} {
		if err := validJailLogPath(path); !errors.Is(err, ErrInvalidParams) {
			t.Errorf("validJailLogPath(%q) error = %v, want ErrInvalidParams", path, err)
		}
	}
}

type closeWriterStub struct {
	closeErr error
	writes   strings.Builder
}

func (w *closeWriterStub) Write(p []byte) (int, error) {
	return w.writes.Write(p)
}

func (w *closeWriterStub) Close() error {
	return w.closeErr
}

func TestStartWithLogCapturesOutputAndErrors(t *testing.T) {
	dir := t.TempDir()
	params := validJailParams(t)
	params.ConfigPath = filepath.Join(dir, "demo.conf")
	params.LogPath = filepath.Join(dir, "logs", params.ID+".log")
	jlsResponse := runner.Response{Stdout: []byte(jlsJSON(jlsEntryJSON(7, "demo", params.Path, "10.0.0.2")))}
	fake := runner.NewFake(
		runner.Response{Stdout: []byte("stdout line\n"), Stderr: []byte("stderr line\n")},
		jlsResponse,
	)
	adapter := New(fake)
	jid, err := adapter.Start(context.Background(), params)
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	if jid != 7 {
		t.Errorf("JID = %d, want 7", jid)
	}
	data, err := os.ReadFile(params.LogPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	if string(data) != "stdout line\nstderr line\n" {
		t.Errorf("log = %q", data)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(params.LogPath)
		if err != nil {
			t.Fatalf("stat log: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("log mode = %o, want 600", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(filepath.Dir(params.LogPath))
		if err != nil {
			t.Fatalf("stat log dir: %v", err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Errorf("log dir mode = %o, want 700", dirInfo.Mode().Perm())
		}
	}

	boom := errors.New("boom")
	cases := []struct {
		name     string
		mutate   func(*Adapter, *Params)
		response runner.Response
		want     error
	}{
		{
			name:   "invalid log path",
			mutate: func(_ *Adapter, p *Params) { p.LogPath = "relative.log" },
			want:   ErrInvalidParams,
		},
		{
			name: "create log directory",
			mutate: func(a *Adapter, p *Params) {
				a.mkdirAll = func(path string, mode os.FileMode) error {
					if strings.Contains(path, "logs") {
						return boom
					}
					return os.MkdirAll(path, mode)
				}
			},
			want: boom,
		},
		{
			name: "open log",
			mutate: func(a *Adapter, _ *Params) {
				a.openLog = func(string) (io.WriteCloser, error) { return nil, boom }
			},
			want: boom,
		},
		{
			name: "run output and close",
			mutate: func(a *Adapter, _ *Params) {
				closeErr := errors.New("close")
				a.openLog = func(string) (io.WriteCloser, error) {
					return &closeWriterStub{closeErr: closeErr}, nil
				}
			},
			response: runner.Response{Err: boom},
			want:     boom,
		},
		{
			name: "run output with close error",
			mutate: func(a *Adapter, _ *Params) {
				a.openLog = func(string) (io.WriteCloser, error) { return &closeWriterStub{}, nil }
			},
			response: runner.Response{Err: boom},
			want:     boom,
		},
		{
			name: "close error",
			mutate: func(a *Adapter, _ *Params) {
				a.openLog = func(string) (io.WriteCloser, error) {
					return &closeWriterStub{closeErr: boom}, nil
				}
			},
			want: boom,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			p := params
			p.LogPath = filepath.Join(t.TempDir(), "logs", p.ID+".log")
			adapter := New(runner.NewFake(testCase.response))
			testCase.mutate(adapter, &p)
			_, err := adapter.Start(context.Background(), p)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("Start error = %v, want %v", err, testCase.want)
			}
		})
	}
}
