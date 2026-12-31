// cspell:ignore topsecret abcx zabcdefbc xabcd xffb FFFD mred mline
package build

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEnvRedactorStreamingRedaction(t *testing.T) {
	empty := newEnvRedactor(nil)
	var got bytes.Buffer
	emit := func(data []byte) error { _, err := got.Write(data); return err }
	if err := empty.feed([]byte("plain"), false, emit); err != nil || got.String() != "plain" {
		t.Fatalf("empty redactor = %q, %v", got.String(), err)
	}
	if err := empty.feed(nil, false, emit); err != nil || got.String() != "plain" {
		t.Fatalf("empty nil feed = %q, %v", got.String(), err)
	}

	cases := []struct {
		name   string
		env    map[string]string
		chunks []string
		want   string
	}{
		{"split chunk", map[string]string{"SECRET": "topsecret"},
			[]string{"x top", "secret y"}, "x *** y"},
		{"line boundary", map[string]string{"SECRET": "line\nbreak"},
			[]string{"x line\n", "break y"}, "x *** y"},
		{"suffix hold and release", map[string]string{"SECRET": "abcdef"},
			[]string{"ab", "cde", "X"}, "abcdeX"},
		{"suffix completes", map[string]string{"SECRET": "abcdef"},
			[]string{"ab", "cde", "f"}, "***"},
		{"incomplete at eof", map[string]string{"SECRET": "abcdef"},
			[]string{"ab"}, "ab"},
		{"single character and duplicates", map[string]string{"A": "x", "B": "x", "C": ""},
			[]string{"abcx"}, "abc***"},
		{"earliest and longest", map[string]string{"A": "bc", "B": "abcdef"},
			[]string{"zabcdefbc"}, "z******"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			redactor := newEnvRedactor(testCase.env)
			var output bytes.Buffer
			emit := func(data []byte) error { _, err := output.Write(data); return err }
			for _, chunk := range testCase.chunks {
				if err := redactor.feed([]byte(chunk), false, emit); err != nil {
					t.Fatalf("feed %q: %v", chunk, err)
				}
			}
			if err := redactor.feed(nil, true, emit); err != nil {
				t.Fatalf("eof feed: %v", err)
			}
			if output.String() != testCase.want {
				t.Errorf("redacted = %q, want %q", output.String(), testCase.want)
			}
		})
	}

	// Directly exercise match tie-breaking beyond the sorted constructor.
	for _, testCase := range []struct {
		secrets [][]byte
		input   string
		want    string
	}{
		{[][]byte{[]byte("ab"), []byte("abcd")}, "abcd", "***"},
		{[][]byte{[]byte("abcd"), []byte("xab")}, "xabcd", "***cd"},
	} {
		redactor := envRedactor{secrets: testCase.secrets}
		var output bytes.Buffer
		err := redactor.feed([]byte(testCase.input), true, func(data []byte) error {
			_, writeErr := output.Write(data)
			return writeErr
		})
		if err != nil || output.String() != testCase.want {
			t.Errorf("direct redactor = %q, %v; want %q", output.String(), err, testCase.want)
		}
	}
}

func TestEnvRedactorEmitErrors(t *testing.T) {
	boom := errors.New("emit")
	emit := func([]byte) error { return boom }
	cases := []struct {
		name string
		env  map[string]string
		data string
		eof  bool
	}{
		{"no secrets", nil, "data", false},
		{"prefix", map[string]string{"S": "S"}, "aSb", false},
		{"replacement", map[string]string{"S": "S"}, "S", false},
		{"eof pending", map[string]string{"S": "long"}, "tail", true},
		{"stream prefix", map[string]string{"S": "long"}, "tail", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			redactor := newEnvRedactor(testCase.env)
			if err := redactor.feed([]byte(testCase.data), testCase.eof, emit); !errors.Is(err, boom) {
				t.Errorf("feed error = %v", err)
			}
		})
	}
}

func TestOutputSanitizerStreamingAndEscapes(t *testing.T) {
	sanitize := func(chunks ...string) string {
		var sanitizer outputSanitizer
		var output strings.Builder
		emit := func(r rune) error { _, err := output.WriteString(string(r)); return err }
		for _, chunk := range chunks {
			if err := sanitizer.write([]byte(chunk), false, emit); err != nil {
				t.Fatalf("sanitize chunk %q: %v", chunk, err)
			}
		}
		if err := sanitizer.write(nil, true, emit); err != nil {
			t.Fatalf("sanitize eof: %v", err)
		}
		return output.String()
	}
	cases := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"plain tab crlf", []string{"plain\ttab\r\nnext"}, "plain tab\nnext"},
		{"bare and trailing cr", []string{"a\rb\r"}, "a b "},
		{"controls", []string{"\x00\x07\x1f\x7f\u0085"}, "     "},
		{"invalid utf8", []string{"a\xffb\xe2\x82"}, "a\uFFFDb\uFFFD\uFFFD"},
		{"split utf8", []string{"\xc3", "\xa9"}, "é"},
		{"split csi", []string{"\x1b[3", "1mred\x1b[0m"}, " red "},
		{"esc single final", []string{"\x1bM"}, " "},
		{"esc intermediate", []string{"\x1b((B"}, " "},
		{"osc bel", []string{"\x1b]0;title\x07ok"}, " ok"},
		{"osc st", []string{"\x1b]0;title\x1b\\ok"}, " ok"},
		{"double esc", []string{"\x1b\x1b[31m"}, "  "},
		{"c1 csi and osc", []string{"\u009b31m", "\u009d0;t\x07"}, "  "},
		{"abort escapes on newline", []string{"\x1b\n", "\x1b[31\n", "\x1b(\n", "\x1b]0;t\nok"},
			" \n \n \n \nok"},
		{"abort string on other esc", []string{"\x1b]x\x1bZok"}, " Zok"},
		{"incomplete escape eof", []string{"\x1b[31"}, " "},
		{"trailing cr eof", []string{"trail\r"}, "trail "},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := sanitize(testCase.chunks...); got != testCase.want {
				t.Errorf("sanitized = %q, want %q", got, testCase.want)
			}
		})
	}
	var invalidState outputSanitizer
	invalidState.state = escapeState(99)
	var flushed strings.Builder
	if err := invalidState.write([]byte("x"), true, func(r rune) error {
		_, err := flushed.WriteString(string(r))
		return err
	}); err != nil || flushed.String() != " " {
		t.Errorf("invalid state = %q, %v", flushed.String(), err)
	}
}

func TestOutputSanitizerEmitErrors(t *testing.T) {
	boom := errors.New("emit")
	emit := func(rune) error { return boom }
	cases := []struct {
		name  string
		input string
		eof   bool
	}{
		{"runes", "a", false},
		{"pending cr corpse", "\rx", false},
		{"crlf", "\r\n", false},
		{"pending cr flush", "\r", true},
		{"state flush", "\x1b", true},
		{"double esc", "\x1b\x1b", false},
		{"complete csi", "\x1b[31m", false},
		{"invalid escape", "\x1b\n", false},
		{"newline", "\n", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var sanitizer outputSanitizer
			err := sanitizer.write([]byte(testCase.input), testCase.eof, emit)
			if !errors.Is(err, boom) {
				t.Errorf("write error = %v", err)
			}
		})
	}
}

func TestBoundedRunLineAndLogNormalization(t *testing.T) {
	if got, truncated := boundedRunLine([]byte("ok"), false); got != "ok" || truncated {
		t.Errorf("boundedRunLine clean = %q, %v", got, truncated)
	}
	if got, truncated := boundedRunLine([]byte("ok"), true); got != "ok..." || !truncated {
		t.Errorf("boundedRunLine short truncated = %q, %v", got, truncated)
	}
	long := strings.Repeat("a", 4092) + "é" + "zqw"
	got, truncated := boundedRunLine([]byte(long), true)
	if !truncated || len(got) > maxRunLineBytes || !utf8.ValidString(got) ||
		!strings.HasSuffix(got, "...") {
		t.Errorf("boundedRunLine long = len %d truncated=%v valid=%v", len(got), truncated,
			utf8.ValidString(got))
	}
	if got, truncated := normalizeLogLine("\x1b[31mred\nblue\x00", false); got != " red blue " || truncated {
		t.Errorf("normalizeLogLine = %q, %v", got, truncated)
	}
	if got, truncated := normalizeLogLine(strings.Repeat("x", maxRunLineBytes+1), false); !truncated ||
		len(got) > maxRunLineBytes || !strings.HasSuffix(got, "...") {
		t.Errorf("normalizeLogLine long = len %d truncated=%v", len(got), truncated)
	}
	if got, truncated := normalizeLogLine("short", true); got != "short..." || !truncated {
		t.Errorf("normalizeLogLine flagged = %q, %v", got, truncated)
	}
	for stream, want := range map[string]string{
		ProgressStreamStderr: ProgressStreamStderr, ProgressStreamStdout: ProgressStreamStdout,
		"other": ProgressStreamStdout,
	} {
		if got := normalizeLogStream(stream); got != want {
			t.Errorf("normalizeLogStream(%q) = %q, want %q", stream, got, want)
		}
	}
	if got := truncateUTF8("abc", 3); got != "abc" {
		t.Errorf("truncateUTF8 fit = %q", got)
	}
	if got := truncateUTF8("abc", 0); got != "" {
		t.Errorf("truncateUTF8 zero = %q", got)
	}
	if got := truncateUTF8("é", 1); got != "" {
		t.Errorf("truncateUTF8 mid-rune = %q", got)
	}
	if got := truncateUTF8("aé", 2); got != "a" {
		t.Errorf("truncateUTF8 boundary = %q", got)
	}
	if got := boundedOutput([]byte("value"), map[string]string{"EMPTY": ""}); got != "value" {
		t.Errorf("boundedOutput empty env = %q", got)
	}
}

func TestNormalizeProgressLogEvent(t *testing.T) {
	logEvent := normalizeProgressEvent(ProgressEvent{
		Type: ProgressTypeLog, Stream: "bogus", Data: "\x1b[31mline\nnext", Truncated: true,
	})
	if logEvent.Stream != ProgressStreamStdout || strings.Contains(logEvent.Data, "\x1b") ||
		!strings.Contains(logEvent.Data, "line next") || !logEvent.Truncated {
		t.Errorf("normalized log = %+v", logEvent)
	}
	stderr := normalizeProgressEvent(ProgressEvent{Type: ProgressTypeLog, Stream: ProgressStreamStderr})
	if stderr.Stream != ProgressStreamStderr {
		t.Errorf("stderr stream = %+v", stderr)
	}
	step := normalizeProgressEvent(ProgressEvent{
		Type: ProgressTypeStep, Stream: "stdout", Data: "leak", Truncated: true,
	})
	if step.Stream != "" || step.Data != "" || step.Truncated {
		t.Errorf("non-log event retained log fields: %+v", step)
	}
}
