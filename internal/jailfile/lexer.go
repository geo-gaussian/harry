package jailfile

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"
)

type logicalLine struct {
	line int
	text string
}

var escapeDirectivePattern = regexp.MustCompile(`(?i)^#\s*escape\s*=`)

func lex(source []byte) ([]logicalLine, error) {
	if !utf8.Valid(source) {
		line := 1
		for offset := 0; offset < len(source); {
			r, size := utf8.DecodeRune(source[offset:])
			if r == utf8.RuneError && size == 1 {
				return nil, errorAt(line, "", "input is not valid UTF-8")
			}
			if r == '\n' {
				line++
			}
			offset += size
		}
	}
	if index := bytes.IndexByte(source, 0); index >= 0 {
		line := 1 + bytes.Count(source[:index], []byte("\n"))
		return nil, errorAt(line, "", "input contains a NUL byte")
	}
	text := string(source)
	text = strings.TrimPrefix(text, "\xEF\xBB\xBF")
	rawLines := strings.Split(text, "\n")
	for index := range rawLines {
		rawLines[index] = strings.TrimSuffix(rawLines[index], "\r")
	}

	lines := make([]logicalLine, 0, len(rawLines))
	for index := 0; index < len(rawLines); {
		if err := checkParserDirective(rawLines[index], index+1); err != nil {
			return nil, err
		}
		if isBlankLine(rawLines[index]) || isCommentLine(rawLines[index]) {
			index++
			continue
		}

		start := index + 1
		var builder strings.Builder
		for {
			part, continued := splitContinuation(rawLines[index])
			builder.WriteString(part)
			if !continued {
				index++
				break
			}
			index++
			for index < len(rawLines) {
				if err := checkParserDirective(rawLines[index], index+1); err != nil {
					return nil, err
				}
				if isBlankLine(rawLines[index]) || isCommentLine(rawLines[index]) {
					index++
					continue
				}
				break
			}
			if index >= len(rawLines) {
				return nil, errorAt(start, "", "line continuation at end of file")
			}
		}
		logical := strings.TrimSpace(builder.String())
		lines = append(lines, logicalLine{line: start, text: logical})
	}
	return lines, nil
}

func checkParserDirective(line string, number int) error {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "#") {
		return nil
	}
	if escapeDirectivePattern.MatchString(trimmed) {
		return phaseError(number, "", "custom # escape= parser directives are not supported", 6)
	}
	return nil
}

func isBlankLine(line string) bool {
	return strings.TrimSpace(line) == ""
}

func isCommentLine(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "#")
}

// splitContinuation removes an unescaped trailing backslash and reports
// whether the line continues. An even number of trailing backslashes is an
// escaped literal backslash, not a continuation.
func splitContinuation(line string) (string, bool) {
	backslashes := 0
	for index := len(line) - 1; index >= 0 && line[index] == '\\'; index-- {
		backslashes++
	}
	if backslashes%2 == 1 {
		return line[:len(line)-1], true
	}
	return line, false
}
