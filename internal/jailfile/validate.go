package jailfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	envKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	labelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	identityPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	fromRepoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	fromTagPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	digitsPattern   = regexp.MustCompile(`^[0-9]+$`)
)

func validateFromRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("missing image reference")
	}
	if strings.ContainsAny(ref, " \t\r\n") {
		return fmt.Errorf("image reference %q contains whitespace", ref)
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash || lastColon == len(ref)-1 {
		return fmt.Errorf("image reference %q must be repository:tag", ref)
	}
	repository := ref[:lastColon]
	tag := ref[lastColon+1:]
	if !fromRepoPattern.MatchString(repository) || !fromTagPattern.MatchString(tag) {
		return fmt.Errorf("image reference %q must be repository:tag", ref)
	}
	return nil
}

func normalizeSourcePath(source string, mode Mode) (string, error) {
	if source == "" {
		return "", fmt.Errorf("source path is empty")
	}
	if strings.ContainsRune(source, 0) {
		return "", fmt.Errorf("source path contains a NUL byte")
	}
	if mode == ModeBSD {
		if strings.HasPrefix(source, "/") {
			return "", fmt.Errorf("source path %q must be relative in BSD mode", source)
		}
		for _, part := range strings.Split(source, "/") {
			if part == ".." {
				return "", fmt.Errorf("source path %q may not contain .. in BSD mode", source)
			}
		}
		return path.Clean(source), nil
	}
	trimmed := strings.TrimLeft(source, "/")
	cleaned := path.Clean(trimmed)
	for cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		if cleaned == ".." {
			cleaned = "."
			break
		}
		cleaned = strings.TrimPrefix(cleaned, "../")
	}
	return cleaned, nil
}

func resolveImagePath(workdir, value string, mode Mode) (string, error) {
	if value == "" {
		return "", fmt.Errorf("path is empty")
	}
	if strings.ContainsRune(value, 0) {
		return "", fmt.Errorf("path contains a NUL byte")
	}
	stack := make([]string, 0, 4)
	if !strings.HasPrefix(value, "/") && workdir != "" && workdir != "/" {
		stack = append(stack, strings.Split(strings.TrimPrefix(path.Clean(workdir), "/"), "/")...)
	}
	for _, part := range strings.Split(value, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(stack) == 0 {
				if mode == ModeBSD {
					return "", fmt.Errorf("path %q escapes above the image root in BSD mode", value)
				}
				continue
			}
			stack = stack[:len(stack)-1]
		default:
			stack = append(stack, part)
		}
	}
	if len(stack) == 0 {
		return "/", nil
	}
	return "/" + strings.Join(stack, "/"), nil
}

func validateIDOrName(value string) error {
	if value == "" {
		return fmt.Errorf("user or group is empty")
	}
	if strings.ContainsAny(value, " \t\r\n:/\\") || strings.ContainsRune(value, 0) {
		return fmt.Errorf("user or group %q contains invalid characters", value)
	}
	if digitsPattern.MatchString(value) {
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			return fmt.Errorf("numeric id %q is out of range", value)
		}
		return nil
	}
	if !identityPattern.MatchString(value) {
		return fmt.Errorf("user or group %q is not a valid name or numeric id", value)
	}
	return nil
}

func validateUserSpec(spec string) error {
	if spec == "" {
		return fmt.Errorf("user is empty")
	}
	if strings.Count(spec, ":") > 1 {
		return fmt.Errorf("user %q must be user or user:group", spec)
	}
	user, group, hasGroup := strings.Cut(spec, ":")
	if err := validateIDOrName(user); err != nil {
		return err
	}
	if hasGroup {
		if group == "" {
			return fmt.Errorf("user %q has an empty group", spec)
		}
		return validateIDOrName(group)
	}
	return nil
}

func validateKey(kind, key string) error {
	if kind == "ENV" {
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("invalid environment variable name %q", key)
		}
		return nil
	}
	if !labelKeyPattern.MatchString(key) {
		return fmt.Errorf("invalid label key %q", key)
	}
	return nil
}

func containsBuilderSubstitution(input string) bool {
	for index := 0; index < len(input); index++ {
		if input[index] != '$' {
			continue
		}
		backslashes := 0
		for previous := index - 1; previous >= 0 && input[previous] == '\\'; previous-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			continue
		}
		if index+1 < len(input) && input[index+1] == '{' {
			end := strings.IndexByte(input[index+2:], '}')
			if end < 0 {
				continue
			}
			name := input[index+2 : index+2+end]
			if envKeyPattern.MatchString(name) {
				return true
			}
			continue
		}
		if index+1 < len(input) {
			rest := input[index+1:]
			end := 0
			for end < len(rest) && (isNameByte(rest[end], end == 0)) {
				end++
			}
			if end > 0 {
				return true
			}
		}
	}
	return false
}

func isNameByte(ch byte, first bool) bool {
	if ch == '_' || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') {
		return true
	}
	return !first && ch >= '0' && ch <= '9'
}

func parseJSONStringArray(input string) ([]string, error) {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "[") {
		return nil, fmt.Errorf("expected JSON array")
	}
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return nil, fmt.Errorf("malformed JSON array: %w", err)
	}
	values := make([]string, 0, len(raw))
	for _, item := range raw {
		if bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
			return nil, fmt.Errorf("JSON array elements must be strings")
		}
		var value string
		if err := json.Unmarshal(item, &value); err != nil {
			return nil, fmt.Errorf("JSON array elements must be strings")
		}
		values = append(values, value)
	}
	return values, nil
}

func parseExposeEntry(entry string) (string, error) {
	if entry == "" {
		return "", fmt.Errorf("expose entry is empty")
	}
	parts := strings.Split(entry, "/")
	if len(parts) > 2 {
		return "", fmt.Errorf("expose entry %q must be port[/protocol]", entry)
	}
	portText := parts[0]
	if !digitsPattern.MatchString(portText) {
		return "", fmt.Errorf("expose port %q is not numeric", portText)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("expose port %q is outside 1..65535", portText)
	}
	protocol := "tcp"
	if len(parts) == 2 {
		protocol = strings.ToLower(parts[1])
		if protocol != "tcp" && protocol != "udp" {
			return "", fmt.Errorf("expose protocol %q must be tcp or udp", parts[1])
		}
	}
	return fmt.Sprintf("%d/%s", port, protocol), nil
}
