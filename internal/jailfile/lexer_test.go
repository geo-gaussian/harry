package jailfile

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestLexHandlesDirectivesCommentsAndContinuations(t *testing.T) {
	lf := readFixture(t, "lexer/continuations.dockerfile")
	crlf := bytes.ReplaceAll(lf, []byte("\n"), []byte("\r\n"))
	bomCRLF := append([]byte("\xEF\xBB\xBF"), crlf...)
	for name, source := range map[string][]byte{
		"LF":       lf,
		"BOM CRLF": bomCRLF,
	} {
		t.Run(name, func(t *testing.T) {
			lines, err := lex(source)
			if err != nil {
				t.Fatalf("lex error: %v", err)
			}
			if len(lines) != 3 {
				t.Fatalf("lines = %+v, want 3", lines)
			}
			if lines[0].line != 4 || lines[0].text != "FROM freebsd:14.5-RELEASE" {
				t.Errorf("line 0 = %+v", lines[0])
			}
			if lines[1].line != 5 || lines[1].text != "RUN echo one   two three" {
				t.Errorf("line 1 = %+v", lines[1])
			}
			if lines[2].line != 10 || lines[2].text != "RUN echo ends with escaped backslash \\\\" {
				t.Errorf("line 2 = %+v", lines[2])
			}
		})
	}
}

func TestLexRejectsInvalidEncodingAndDirectives(t *testing.T) {
	if _, err := lex([]byte("FROM x\n\xff")); err == nil || !strings.Contains(err.Error(), "line 2") ||
		!strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("invalid UTF-8 error = %v", err)
	}
	if _, err := lex([]byte("FROM x\nRUN echo \x00")); err == nil || !strings.Contains(err.Error(), "line 2") ||
		!strings.Contains(err.Error(), "NUL") {
		t.Errorf("NUL error = %v", err)
	}

	var phase *Error
	if _, err := lex([]byte("FROM x\n# escape=`\nRUN echo hi\n")); !errors.As(err, &phase) ||
		phase.Line != 2 || phase.Phase != 6 {
		t.Errorf("escape directive error = %v", err)
	}
	if _, err := lex([]byte("FROM x\nRUN echo hi \\\n# escape=`\nmore")); !errors.As(err, &phase) ||
		phase.Line != 3 || phase.Phase != 6 {
		t.Errorf("escape directive continuation error = %v", err)
	}
	if _, err := lex([]byte("FROM x\nRUN echo hi \\\n")); err == nil ||
		!strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "continuation") {
		t.Errorf("unterminated continuation error = %v", err)
	}
	if _, err := lex([]byte("FROM x\nRUN echo hi \\\n# comment\n")); err == nil ||
		!strings.Contains(err.Error(), "continuation") {
		t.Errorf("comment-only continuation error = %v", err)
	}
}
