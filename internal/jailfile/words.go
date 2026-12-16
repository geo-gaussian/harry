package jailfile

import (
	"fmt"
	"strings"
)

// splitWord parses one shell-like word with single/double quoting and
// backslash escaping. It returns the decoded word and the unconsumed suffix.
func splitWord(input string) (string, string, error) {
	input = strings.TrimLeft(input, " \t\r\n")
	if input == "" {
		return "", "", nil
	}
	var builder strings.Builder
	var quote byte
	for index := 0; index < len(input); index++ {
		ch := input[index]
		switch {
		case quote == '\'':
			if ch == '\'' {
				quote = 0
			} else {
				builder.WriteByte(ch)
			}
		case quote == '"':
			switch ch {
			case '"':
				quote = 0
			case '\\':
				if index+1 >= len(input) {
					return "", "", &Error{Reason: "unterminated escape in argument"}
				}
				index++
				builder.WriteByte(input[index])
			default:
				builder.WriteByte(ch)
			}
		case ch == '\'' || ch == '"':
			quote = ch
		case ch == '\\':
			if index+1 >= len(input) {
				return "", "", &Error{Reason: "unterminated escape in argument"}
			}
			index++
			builder.WriteByte(input[index])
		case ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n':
			return builder.String(), input[index:], nil
		default:
			builder.WriteByte(ch)
		}
	}
	if quote != 0 {
		return "", "", &Error{Reason: "unterminated quote in argument"}
	}
	return builder.String(), "", nil
}

// parseWords splits input into shell-like words.
func parseWords(input string) ([]string, error) {
	rest := strings.TrimSpace(input)
	if rest == "" {
		return nil, nil
	}
	words := make([]string, 0, 4)
	for rest != "" {
		word, remaining, err := splitWord(rest)
		if err != nil {
			return nil, err
		}
		words = append(words, word)
		rest = remaining
		if strings.TrimSpace(rest) == "" {
			break
		}
		rest = strings.TrimSpace(rest)
	}
	return words, nil
}

// splitFirstToken consumes one whitespace-delimited token in already-decoded
// or simple flag input, preserving the rest for command payloads.
func splitFirstToken(input string) (string, string) {
	trimmed := strings.TrimLeft(input, " \t\r\n")
	for index := 0; index < len(trimmed); index++ {
		switch trimmed[index] {
		case ' ', '\t', '\r', '\n':
			return trimmed[:index], strings.TrimSpace(trimmed[index:])
		}
	}
	return trimmed, ""
}

// splitAssignment splits a decoded KEY=value token.
func splitAssignment(token string) (string, string, error) {
	key, value, ok := strings.Cut(token, "=")
	if !ok {
		return "", "", fmt.Errorf("expected KEY=value, got %q", token)
	}
	return key, value, nil
}
