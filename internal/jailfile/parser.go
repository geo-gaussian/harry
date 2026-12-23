package jailfile

import (
	"regexp"
	"strings"
	"unicode"
)

var instructionNamePattern = regexp.MustCompile(`^[A-Za-z]+$`)

type parser struct {
	mode    Mode
	workdir string
}

// Parse lexes and strictly validates a build file in the resolved mode. It
// returns normalised instructions including skipped standalone deferred
// directives; warnings can be derived with Warnings.
func Parse(source []byte, mode Mode) ([]Instruction, error) {
	if mode != ModeDocker && mode != ModeBSD {
		return nil, errorf(0, "", "unknown build mode %q", mode)
	}
	lines, err := lex(source)
	if err != nil {
		return nil, err
	}
	p := &parser{mode: mode, workdir: "/"}
	instructions := make([]Instruction, 0, len(lines))
	seenFrom := false
	for _, line := range lines {
		instruction, err := p.parseLine(line)
		if err != nil {
			return nil, err
		}
		if instruction.Kind == "FROM" {
			if seenFrom {
				return nil, phaseError(line.line, "FROM", "multiple FROM instructions are deferred", 6)
			}
			seenFrom = true
		} else if !seenFrom {
			return nil, errorAt(line.line, instruction.Kind, "FROM must be the first instruction")
		}
		instructions = append(instructions, instruction)
	}
	if !seenFrom {
		return nil, errorAt(1, "FROM", "missing FROM instruction")
	}
	return instructions, nil
}

func (p *parser) parseLine(line logicalLine) (Instruction, error) {
	name, rest := splitInstruction(line.text)
	if !instructionNamePattern.MatchString(name) {
		return Instruction{}, errorf(line.line, "", "invalid instruction %q", name)
	}
	kind := strings.ToUpper(name)
	instruction := Instruction{Kind: kind, Line: line.line, Raw: line.text}
	switch kind {
	case "FROM":
		return p.parseFrom(instruction, rest)
	case "RUN":
		return parseRun(instruction, rest)
	case "COPY", "ADD":
		return p.parseCopyAdd(instruction, rest)
	case "ENV", "LABEL":
		return parseAssignments(instruction, rest)
	case "EXPOSE":
		return parseExpose(instruction, rest)
	case "WORKDIR":
		return p.parseWorkdir(instruction, rest)
	case "USER":
		return parseUser(instruction, rest)
	case "SHELL":
		return parseShell(instruction, rest)
	case "MAINTAINER":
		return parseMaintainer(instruction, rest)
	case "ENTRYPOINT", "CMD":
		return parseEntrypointCmd(instruction, rest)
	case "VOLUME":
		return parseVolume(instruction, rest)
	case "STOPSIGNAL":
		return parseStopSignal(instruction, rest)
	case "HEALTHCHECK":
		return parseHealthcheck(instruction, rest)
	case "ARG", "ONBUILD":
		return instruction, phaseErrorf(line.line, kind, 6, "%s is deferred", kind)
	default:
		return instruction, errorf(line.line, "", "unknown instruction %q", name)
	}
}

func splitInstruction(line string) (string, string) {
	line = strings.TrimSpace(line)
	index := strings.IndexFunc(line, unicode.IsSpace)
	if index == -1 {
		return line, ""
	}
	return line[:index], strings.TrimSpace(line[index:])
}

func rejectBuilderSubstitution(line int, kind, input string) error {
	if containsBuilderSubstitution(input) {
		return phaseError(line, kind, "instruction environment substitution is deferred", 6)
	}
	return nil
}
