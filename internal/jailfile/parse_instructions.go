package jailfile

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var heredocPattern = regexp.MustCompile(`(^|\s)<<-?\s*['"]?[A-Za-z_][A-Za-z0-9_]*`)

func (p *parser) parseFrom(instruction Instruction, rest string) (Instruction, error) {
	if err := rejectBuilderSubstitution(instruction.Line, "FROM", rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(instruction.Line, "FROM", err.Error())
	}
	if len(words) == 0 {
		return instruction, errorAt(instruction.Line, "FROM", "requires an image reference")
	}
	if len(words) > 1 {
		if strings.EqualFold(words[1], "as") {
			return instruction, phaseError(instruction.Line, "FROM", "multi-stage builds are deferred", 6)
		}
		return instruction, errorAt(instruction.Line, "FROM", "accepts exactly one image reference")
	}
	if err := validateFromRef(words[0]); err != nil {
		return instruction, errorAt(instruction.Line, "FROM", err.Error())
	}
	instruction.Args = []string{words[0]}
	return instruction, nil
}

func parseRun(instruction Instruction, rest string) (Instruction, error) {
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorAt(instruction.Line, "RUN", "requires a command")
	}
	if !strings.HasPrefix(trimmed, "[") {
		for strings.HasPrefix(trimmed, "--") {
			word, remaining, err := splitWord(trimmed)
			if err != nil {
				return instruction, errorAt(instruction.Line, "RUN", err.Error())
			}
			if word == "--" {
				trimmed = strings.TrimSpace(remaining)
				if trimmed == "" {
					return instruction, errorAt(instruction.Line, "RUN", "requires a command")
				}
				break
			}
			switch {
			case strings.HasPrefix(word, "--mount") || strings.HasPrefix(word, "--network"):
				return instruction, phaseError(instruction.Line, "RUN", "BuildKit RUN modifiers are deferred", 6)
			default:
				return instruction, phaseErrorf(instruction.Line, "RUN", 6, "unsupported RUN modifier %q", word)
			}
		}
	}
	if strings.HasPrefix(trimmed, "[") {
		arguments, err := parseJSONStringArray(trimmed)
		if err != nil {
			return instruction, errorAt(instruction.Line, "RUN", err.Error())
		}
		if len(arguments) == 0 || strings.TrimSpace(arguments[0]) == "" {
			return instruction, errorAt(instruction.Line, "RUN", "command is empty")
		}
		instruction.Form = CommandExec
		instruction.Args = arguments
		return instruction, nil
	}
	if heredocPattern.MatchString(trimmed) {
		return instruction, phaseError(instruction.Line, "RUN", "RUN heredocs are deferred", 6)
	}
	instruction.Form = CommandShell
	instruction.Command = trimmed
	return instruction, nil
}

func (p *parser) parseCopyAdd(instruction Instruction, rest string) (Instruction, error) {
	kind := instruction.Kind
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorAt(line, kind, "requires at least one source and a destination")
	}
	if err := rejectBuilderSubstitution(line, kind, rest); err != nil {
		return instruction, err
	}
	modifiers := Modifiers{}
	for strings.HasPrefix(trimmed, "--") {
		word, remaining, err := splitWord(trimmed)
		if err != nil {
			return instruction, errorAt(line, kind, err.Error())
		}
		if err := parseModifier(kind, line, word, &modifiers); err != nil {
			return instruction, err
		}
		trimmed = strings.TrimSpace(remaining)
		if trimmed == "" {
			return instruction, errorAt(line, kind, "requires at least one source and a destination")
		}
	}
	if strings.HasPrefix(trimmed, "[") {
		if _, err := parseJSONStringArray(trimmed); err != nil {
			return instruction, errorAt(line, kind, err.Error())
		}
		return instruction, phaseError(line, kind, "JSON source forms are deferred", 6)
	}
	words, err := parseWords(trimmed)
	if err != nil {
		return instruction, errorAt(line, kind, err.Error())
	}
	if len(words) < 2 {
		return instruction, errorAt(line, kind, "requires at least one source and a destination")
	}

	sources := words[:len(words)-1]
	destination := words[len(words)-1]
	normalised := make([]string, 0, len(words))
	for _, source := range sources {
		if kind == "ADD" && isRemoteSource(source) {
			return instruction, phaseErrorf(line, kind, 6,
				"remote/Git ADD source %q is deferred", source)
		}
		if kind == "COPY" && isRemoteSource(source) {
			return instruction, errorf(line, kind,
				"source %q is not a local context path", source)
		}
		if strings.HasPrefix(source, "<<") {
			return instruction, phaseErrorf(line, kind, 6,
				"heredoc source %q is deferred", source)
		}
		if strings.ContainsAny(source, "*?[") {
			return instruction, phaseErrorf(line, kind, 6,
				"wildcard source %q is deferred", source)
		}
		if kind == "ADD" && source == "-" {
			return instruction, phaseError(line, kind, "stdin ADD sources are deferred", 6)
		}
		pathValue, err := normalizeSourcePath(source, p.mode)
		if err != nil {
			return instruction, errorAt(line, kind, err.Error())
		}
		normalised = append(normalised, pathValue)
	}
	destinationPath, err := resolveImagePath(p.workdir, destination, p.mode)
	if err != nil {
		return instruction, errorAt(line, kind, err.Error())
	}
	normalised = append(normalised, destinationPath)
	instruction.Args = normalised
	instruction.Modifiers = modifiers
	return instruction, nil
}

func parseModifier(kind string, line int, word string, modifiers *Modifiers) error {
	nameValue := strings.TrimPrefix(word, "--")
	name, value, hasValue := strings.Cut(nameValue, "=")
	switch name {
	case "from":
		return phaseError(line, kind, "COPY --from is deferred", 6)
	case "link", "unpack":
		return phaseErrorf(line, kind, 6, "--%s is deferred", name)
	case "chown":
		if !hasValue || value == "" {
			return errorAt(line, kind, "--chown requires user[:group]")
		}
		if err := validateUserSpec(value); err != nil {
			return errorAt(line, kind, "--chown: "+err.Error())
		}
		modifiers.Chown = value
	case "chmod":
		if !hasValue || value == "" {
			return errorAt(line, kind, "--chmod requires a mode")
		}
		if err := ValidateChmod(value); err != nil {
			return errorAt(line, kind, "--chmod: "+err.Error())
		}
		modifiers.Chmod = value
	case "exclude":
		if !hasValue || value == "" {
			return errorAt(line, kind, "--exclude requires a pattern")
		}
		if _, err := filepath.Match(value, ""); err != nil {
			return errorf(line, kind, "--exclude: invalid pattern %q: %v", value, err)
		}
		modifiers.Exclude = append(modifiers.Exclude, value)
	default:
		return phaseErrorf(line, kind, 6, "unsupported modifier --%s", name)
	}
	return nil
}

func isRemoteSource(source string) bool {
	lower := strings.ToLower(source)
	return strings.Contains(lower, "://") || strings.HasPrefix(lower, "git@")
}

func parseAssignments(instruction Instruction, rest string) (Instruction, error) {
	kind := instruction.Kind
	line := instruction.Line
	if err := rejectBuilderSubstitution(line, kind, rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(line, kind, err.Error())
	}
	if len(words) == 0 {
		return instruction, errorf(line, kind, "requires at least one key/value pair")
	}
	entries := make([]string, 0, len(words))
	if !strings.Contains(words[0], "=") {
		if len(words) < 2 {
			return instruction, errorf(line, kind, "requires a value for %q", words[0])
		}
		if err := validateKey(kind, words[0]); err != nil {
			return instruction, errorAt(line, kind, err.Error())
		}
		entries = append(entries, words[0]+"="+strings.Join(words[1:], " "))
	} else {
		for _, word := range words {
			key, value, err := splitAssignment(word)
			if err != nil {
				return instruction, errorAt(line, kind, err.Error())
			}
			if err := validateKey(kind, key); err != nil {
				return instruction, errorAt(line, kind, err.Error())
			}
			entries = append(entries, key+"="+value)
		}
	}
	instruction.Args = entries
	return instruction, nil
}

func parseExpose(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	if err := rejectBuilderSubstitution(line, "EXPOSE", rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(line, "EXPOSE", err.Error())
	}
	if len(words) == 0 {
		return instruction, errorAt(line, "EXPOSE", "requires at least one port")
	}
	entries := make([]string, 0, len(words))
	for _, word := range words {
		entry, err := parseExposeEntry(word)
		if err != nil {
			return instruction, errorAt(line, "EXPOSE", err.Error())
		}
		entries = append(entries, entry)
	}
	instruction.Args = entries
	return instruction, nil
}

func (p *parser) parseWorkdir(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	if err := rejectBuilderSubstitution(line, "WORKDIR", rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(line, "WORKDIR", err.Error())
	}
	if len(words) != 1 {
		return instruction, errorAt(line, "WORKDIR", "requires exactly one path")
	}
	resolved, err := resolveImagePath(p.workdir, words[0], p.mode)
	if err != nil {
		return instruction, errorAt(line, "WORKDIR", err.Error())
	}
	p.workdir = resolved
	instruction.Args = []string{resolved}
	return instruction, nil
}

func parseUser(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	if err := rejectBuilderSubstitution(line, "USER", rest); err != nil {
		return instruction, err
	}
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(line, "USER", err.Error())
	}
	if len(words) != 1 {
		return instruction, errorAt(line, "USER", "requires exactly one user[:group]")
	}
	if err := validateUserSpec(words[0]); err != nil {
		return instruction, errorAt(line, "USER", err.Error())
	}
	instruction.Args = []string{words[0]}
	return instruction, nil
}

func parseShell(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if !strings.HasPrefix(trimmed, "[") {
		return instruction, errorAt(line, "SHELL", "requires a JSON array")
	}
	arguments, err := parseJSONStringArray(trimmed)
	if err != nil {
		return instruction, errorAt(line, "SHELL", err.Error())
	}
	if len(arguments) == 0 || strings.TrimSpace(arguments[0]) == "" {
		return instruction, errorAt(line, "SHELL", "executable is empty")
	}
	instruction.Args = arguments
	return instruction, nil
}

func parseMaintainer(instruction Instruction, rest string) (Instruction, error) {
	line := instruction.Line
	words, err := parseWords(rest)
	if err != nil {
		return instruction, errorAt(line, "MAINTAINER", err.Error())
	}
	if len(words) == 0 {
		return instruction, errorAt(line, "MAINTAINER", "requires an author string")
	}
	author := strings.TrimSpace(strings.Join(words, " "))
	if author == "" {
		return instruction, errorAt(line, "MAINTAINER", "requires a non-empty author string")
	}
	instruction.Args = []string{author}
	return instruction, nil
}

func parseEntrypointCmd(instruction Instruction, rest string) (Instruction, error) {
	kind := instruction.Kind
	line := instruction.Line
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return instruction, errorf(line, kind, "requires a command")
	}
	if strings.HasPrefix(trimmed, "[") {
		arguments, err := parseJSONStringArray(trimmed)
		if err != nil {
			return instruction, errorAt(line, kind, err.Error())
		}
		if len(arguments) == 0 || strings.TrimSpace(arguments[0]) == "" {
			return instruction, errorAt(line, kind, "command is empty")
		}
		instruction.Form = CommandExec
		instruction.Args = arguments
		return instruction, nil
	}
	instruction.Form = CommandShell
	instruction.Command = trimmed
	return instruction, nil
}

func (i Instruction) String() string {
	if i.Kind == "HEALTHCHECK" {
		if i.HealthcheckCleared {
			return "HEALTHCHECK NONE"
		}
		if health := i.Healthcheck; health != nil {
			command := health.Command
			if string(health.Form) == string(CommandExec) {
				command = strings.Join(health.Args, " ")
			}
			return fmt.Sprintf("HEALTHCHECK --interval=%s --timeout=%s --start-period=%s --retries=%d CMD %s",
				health.Interval, health.Timeout, health.StartPeriod, health.Retries, command)
		}
	}
	if i.Form == CommandShell && i.Command != "" {
		return fmt.Sprintf("%s %s", i.Kind, i.Command)
	}
	if len(i.Args) == 0 {
		return i.Kind
	}
	return fmt.Sprintf("%s %s", i.Kind, strings.Join(i.Args, " "))
}
