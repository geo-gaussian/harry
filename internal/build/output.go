package build

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxRunLineBytes         = 4096
	maxRunTailLines         = 8
	runTruncatedSuffix      = "..."
	runRedactionReplacement = "***"
)

type outputLine struct {
	data      string
	truncated bool
}

type envRedactor struct {
	secrets [][]byte
	pending []byte
}

func newEnvRedactor(env map[string]string) envRedactor {
	seen := make(map[string]bool)
	secrets := make([][]byte, 0, len(env))
	for _, value := range env {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		secrets = append(secrets, []byte(value))
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return envRedactor{secrets: secrets}
}

func (r *envRedactor) feed(data []byte, eof bool, emit func([]byte) error) error {
	if len(r.secrets) == 0 {
		if len(data) > 0 {
			return emit(data)
		}
		return nil
	}
	r.pending = append(r.pending, data...)
	for len(r.pending) > 0 {
		index, matchLength := r.findMatch()
		if index >= 0 {
			if index > 0 {
				if err := emit(r.pending[:index]); err != nil {
					return err
				}
			}
			if err := emit([]byte(runRedactionReplacement)); err != nil {
				return err
			}
			r.pending = r.pending[index+matchLength:]
			continue
		}
		if eof {
			if err := emit(r.pending); err != nil {
				return err
			}
			r.pending = nil
			return nil
		}
		hold := r.holdSuffix()
		if emitLength := len(r.pending) - hold; emitLength > 0 {
			if err := emit(r.pending[:emitLength]); err != nil {
				return err
			}
		}
		if hold > 0 {
			r.pending = append([]byte(nil), r.pending[len(r.pending)-hold:]...)
		} else {
			r.pending = nil
		}
		return nil
	}
	return nil
}

func (r *envRedactor) findMatch() (int, int) {
	bestIndex, bestLength := -1, 0
	for _, secret := range r.secrets {
		index := bytes.Index(r.pending, secret)
		if index < 0 {
			continue
		}
		if bestIndex < 0 || index < bestIndex || (index == bestIndex && len(secret) > bestLength) {
			bestIndex, bestLength = index, len(secret)
		}
	}
	return bestIndex, bestLength
}

func (r *envRedactor) holdSuffix() int {
	limit := len(r.pending)
	for _, secret := range r.secrets {
		if len(secret)-1 < limit {
			limit = len(secret) - 1
		}
	}
	for hold := limit; hold > 0; hold-- {
		suffix := r.pending[len(r.pending)-hold:]
		for _, secret := range r.secrets {
			if len(secret) >= hold && bytes.Equal(suffix, secret[:hold]) {
				return hold
			}
		}
	}
	return 0
}

type escapeState uint8

const (
	escapeNone escapeState = iota
	escapeStart
	escapeIntermediate
	escapeCSI
	escapeString
	escapeStringEscape
)

type outputSanitizer struct {
	state     escapeState
	pendingCR bool
	utf8      []byte
}

func (s *outputSanitizer) write(data []byte, eof bool, emit func(rune) error) error {
	s.utf8 = append(s.utf8, data...)
	for len(s.utf8) > 0 {
		if !eof && !utf8.FullRune(s.utf8) {
			break
		}
		r, size := utf8.DecodeRune(s.utf8)
		s.utf8 = s.utf8[size:]
		if err := s.writeRune(r, emit); err != nil {
			return err
		}
	}
	if !eof {
		return nil
	}
	if s.pendingCR {
		s.pendingCR = false
		if err := emit(' '); err != nil {
			return err
		}
	}
	if s.state != escapeNone {
		s.state = escapeNone
		if err := emit(' '); err != nil {
			return err
		}
	}
	return nil
}

func (s *outputSanitizer) writeRune(r rune, emit func(rune) error) error {
	if s.state != escapeNone {
		done, retry, err := s.escapeRune(r, emit)
		if err != nil {
			return err
		}
		if done {
			s.state = escapeNone
			return nil
		}
		if !retry {
			return nil
		}
		s.state = escapeNone
		if err := emit(' '); err != nil {
			return err
		}
	}
	if s.pendingCR {
		s.pendingCR = false
		if r == '\n' {
			return emit('\n')
		}
		if err := emit(' '); err != nil {
			return err
		}
	}
	switch {
	case r == '\r':
		s.pendingCR = true
		return nil
	case r == 0x1b:
		s.state = escapeStart
		return nil
	case r == 0x9b:
		s.state = escapeCSI
		return nil
	case r == 0x9d:
		s.state = escapeString
		return nil
	case r == '\n':
		return emit('\n')
	case r == '\t':
		return emit(' ')
	case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
		return emit(' ')
	default:
		return emit(r)
	}
}

// escapeRune consumes r while an escape sequence is in progress. It returns
// done=true when the complete sequence was replaced by a space, retry=true
// when r must be processed as ordinary text after replacing an invalid
// sequence, or both false to keep waiting for the sequence to finish.
func (s *outputSanitizer) escapeRune(r rune, emit func(rune) error) (bool, bool, error) {
	switch s.state {
	case escapeStart:
		switch {
		case r == '[':
			s.state = escapeCSI
			return false, false, nil
		case r == ']' || r == 'P' || r == '^' || r == '_' || r == 'X':
			s.state = escapeString
			return false, false, nil
		case r >= 0x20 && r <= 0x2f:
			s.state = escapeIntermediate
			return false, false, nil
		case r >= 0x30 && r <= 0x7e:
			return true, false, emit(' ')
		case r == 0x1b:
			if err := emit(' '); err != nil {
				return false, false, err
			}
			s.state = escapeStart
			return false, false, nil
		default:
			return false, true, nil
		}
	case escapeIntermediate:
		switch {
		case r >= 0x20 && r <= 0x2f:
			return false, false, nil
		case r >= 0x30 && r <= 0x7e:
			return true, false, emit(' ')
		default:
			return false, true, nil
		}
	case escapeCSI:
		switch {
		case r >= 0x20 && r <= 0x3f:
			return false, false, nil
		case r >= 0x40 && r <= 0x7e:
			return true, false, emit(' ')
		default:
			return false, true, nil
		}
	case escapeString:
		switch r {
		case 0x07, 0x9c:
			return true, false, emit(' ')
		case 0x1b:
			s.state = escapeStringEscape
			return false, false, nil
		case '\n', '\r', 0x9b, 0x9d:
			return false, true, nil
		default:
			return false, false, nil
		}
	case escapeStringEscape:
		if r == '\\' {
			return true, false, emit(' ')
		}
		return false, true, nil
	default:
		return false, false, nil
	}
}

const maxBoundedOutput = 4096

func boundedOutput(data []byte, env map[string]string) string {
	text := strings.TrimSpace(string(data))
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := env[key]
		if value == "" {
			continue
		}
		text = strings.ReplaceAll(text, value, "***")
	}
	if len(text) > maxBoundedOutput {
		return text[:maxBoundedOutput] + "...[truncated]"
	}
	return text
}

func boundedRunLine(data []byte, truncated bool) (string, bool) {
	if !truncated {
		return string(data), false
	}
	limit := maxRunLineBytes - len(runTruncatedSuffix)
	if len(data) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(data[cut]) {
			cut--
		}
		data = data[:cut]
	}
	data = append(append([]byte(nil), data...), runTruncatedSuffix...)
	return string(data), true
}

func normalizeLogLine(text string, truncated bool) (string, bool) {
	var sanitizer outputSanitizer
	var line []byte
	overflow := false
	emit := func(r rune) error {
		if r == '\n' || r == '\r' {
			r = ' '
		}
		if len(line)+utf8.RuneLen(r) > maxRunLineBytes {
			overflow = true
			return nil
		}
		line = utf8.AppendRune(line, r)
		return nil
	}
	_ = sanitizer.write([]byte(text), true, emit)
	if overflow {
		return boundedRunLine(line, true)
	}
	if truncated && !strings.HasSuffix(string(line), runTruncatedSuffix) {
		return boundedRunLine(line, true)
	}
	return string(line), truncated
}

func normalizeLogStream(stream string) string {
	if stream == ProgressStreamStderr {
		return ProgressStreamStderr
	}
	return ProgressStreamStdout
}

func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	if limit <= 0 {
		return ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	if cut == 0 {
		return ""
	}
	return value[:cut]
}
