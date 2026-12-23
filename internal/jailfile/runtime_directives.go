package jailfile

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func parseVolume(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorf(line, "VOLUME", "requires an argument")
	}
	if err := rejectBuilderSubstitution(line, "VOLUME", rest); err != nil {
		return instruction, err
	}
	var raw []string
	var err error
	if strings.HasPrefix(trimmed, "[") {
		raw, err = parseJSONStringArray(trimmed)
		if err != nil {
			return instruction, errorAt(line, "VOLUME", err.Error())
		}
	} else {
		raw, err = parseWords(trimmed)
		if err != nil {
			return instruction, errorAt(line, "VOLUME", err.Error())
		}
	}
	if len(raw) == 0 {
		return instruction, errorAt(line, "VOLUME", "requires at least one volume path")
	}
	seen := make(map[string]bool, len(raw))
	paths := make([]string, 0, len(raw))
	for _, value := range raw {
		normalized, err := normalizeVolumePath(value)
		if err != nil {
			return instruction, errorAt(line, "VOLUME", err.Error())
		}
		if !seen[normalized] {
			seen[normalized] = true
			paths = append(paths, normalized)
		}
	}
	instruction.Args = paths
	return instruction, nil
}

func normalizeVolumePath(value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("volume path is empty")
	}
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return "", fmt.Errorf("volume path %q contains control characters", value)
		}
	}
	if !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("volume path %q must be absolute", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return "", fmt.Errorf("volume path %q must not contain .. traversal", value)
		}
	}
	cleaned := path.Clean(value)
	if cleaned == "/" {
		return "", fmt.Errorf("volume path cannot be the image root /")
	}
	return cleaned, nil
}

func parseStopSignal(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorf(line, "STOPSIGNAL", "requires an argument")
	}
	if err := rejectBuilderSubstitution(line, "STOPSIGNAL", rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(trimmed)
	if err != nil {
		return instruction, errorAt(line, "STOPSIGNAL", err.Error())
	}
	if len(words) != 1 {
		return instruction, errorAt(line, "STOPSIGNAL", "accepts exactly one signal")
	}
	canonical, err := jail.NormalizeSignal(words[0])
	if err != nil {
		return instruction, errorAt(line, "STOPSIGNAL", err.Error())
	}
	instruction.Args = []string{canonical}
	return instruction, nil
}

func parseHealthcheck(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorf(line, "HEALTHCHECK", "requires an argument")
	}
	health := jail.Healthcheck{Interval: "30s", Timeout: "30s", StartPeriod: "0s", Retries: 3}
	seen := make(map[string]bool)
	for strings.HasPrefix(trimmed, "--") {
		word, remaining, err := splitWord(trimmed)
		if err != nil {
			return instruction, errorAt(line, "HEALTHCHECK", err.Error())
		}
		nameValue := strings.TrimPrefix(word, "--")
		name, value, hasValue := strings.Cut(nameValue, "=")
		switch name {
		case "interval", "timeout", "start-period", "retries":
		default:
			return instruction, errorAt(line, "HEALTHCHECK", fmt.Sprintf("unknown option --%s", name))
		}
		if seen[name] {
			return instruction, errorAt(line, "HEALTHCHECK", fmt.Sprintf("duplicate option --%s", name))
		}
		seen[name] = true
		if !hasValue {
			remaining = strings.TrimSpace(remaining)
			if remaining == "" {
				return instruction, errorAt(line, "HEALTHCHECK", fmt.Sprintf("--%s requires a value", name))
			}
			next, rest, err := splitWord(remaining)
			if err != nil {
				return instruction, errorAt(line, "HEALTHCHECK", err.Error())
			}
			if next == "" || strings.HasPrefix(next, "--") || strings.EqualFold(next, "CMD") || strings.EqualFold(next, "NONE") {
				return instruction, errorAt(line, "HEALTHCHECK", fmt.Sprintf("--%s requires a value", name))
			}
			value, remaining = next, rest
		}
		switch name {
		case "interval":
			health.Interval = value
		case "timeout":
			health.Timeout = value
		case "start-period":
			health.StartPeriod = value
		case "retries":
			number, err := parseRetries(value)
			if err != nil {
				return instruction, errorAt(line, "HEALTHCHECK", err.Error())
			}
			health.Retries = number
		}
		trimmed = strings.TrimSpace(remaining)
	}
	if trimmed == "" {
		return instruction, errorAt(line, "HEALTHCHECK", "requires CMD or NONE")
	}
	keyword, remaining, err := splitWord(trimmed)
	if err != nil {
		return instruction, errorAt(line, "HEALTHCHECK", err.Error())
	}
	if strings.EqualFold(keyword, "NONE") {
		if len(seen) != 0 {
			return instruction, errorAt(line, "HEALTHCHECK", "NONE does not accept options")
		}
		if strings.TrimSpace(remaining) != "" {
			return instruction, errorAt(line, "HEALTHCHECK", "NONE does not accept arguments")
		}
		instruction.HealthcheckCleared = true
		return instruction, nil
	}
	if !strings.EqualFold(keyword, "CMD") {
		return instruction, errorAt(line, "HEALTHCHECK", "requires CMD or NONE")
	}
	command := strings.TrimSpace(remaining)
	if command == "" {
		return instruction, errorAt(line, "HEALTHCHECK", "CMD requires a command")
	}
	if strings.HasPrefix(command, "[") {
		arguments, err := parseJSONStringArray(command)
		if err != nil {
			return instruction, errorAt(line, "HEALTHCHECK", err.Error())
		}
		if len(arguments) == 0 || strings.TrimSpace(arguments[0]) == "" {
			return instruction, errorAt(line, "HEALTHCHECK", "command is empty")
		}
		health.Form = jail.CommandExec
		health.Args = arguments
	} else {
		health.Form = jail.CommandShell
		health.Command = command
	}
	if err := normalizeHealthcheckOptions(&health); err != nil {
		return instruction, errorAt(line, "HEALTHCHECK", err.Error())
	}
	if err := jail.ValidateHealthcheck(&health); err != nil {
		return instruction, errorAt(line, "HEALTHCHECK", err.Error())
	}
	instruction.Healthcheck = &health
	instruction.Form = CommandForm(health.Form)
	instruction.Args = append([]string(nil), health.Args...)
	instruction.Command = health.Command
	return instruction, nil
}

func parseRetries(value string) (int, error) {
	if value == "" || !digitsPattern.MatchString(value) {
		return 0, fmt.Errorf("--retries %q must be a non-negative integer", value)
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("--retries %q is out of range", value)
	}
	return number, nil
}

func normalizeHealthcheckOptions(health *jail.Healthcheck) error {
	fields := []struct {
		name     string
		value    *string
		positive bool
	}{
		{"interval", &health.Interval, true},
		{"timeout", &health.Timeout, true},
		{"start-period", &health.StartPeriod, false},
	}
	for _, field := range fields {
		duration, err := time.ParseDuration(*field.value)
		if err != nil {
			return fmt.Errorf("--%s %q is not a duration: %w", field.name, *field.value, err)
		}
		if field.positive && duration <= 0 {
			return fmt.Errorf("--%s %q must be positive", field.name, *field.value)
		}
		if !field.positive && duration < 0 {
			return fmt.Errorf("--%s %q cannot be negative", field.name, *field.value)
		}
		*field.value = duration.String()
	}
	return nil
}
