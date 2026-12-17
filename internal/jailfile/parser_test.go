package jailfile

import (
	"errors"
	"strings"
	"testing"
)

func mustParse(t *testing.T, source string, mode Mode) []Instruction {
	t.Helper()
	instructions, err := Parse([]byte(source), mode)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	return instructions
}

func requireParseError(t *testing.T, source string, mode Mode, line int, parts ...string) {
	t.Helper()
	_, err := Parse([]byte(source), mode)
	if err == nil {
		t.Fatalf("Parse(%q) returned no error", source)
	}
	var parseErr *Error
	if !errors.As(err, &parseErr) {
		t.Fatalf("Parse error = %T %v, want *jailfile.Error", err, err)
	}
	if line > 0 && parseErr.Line != line {
		t.Errorf("error line = %d, want %d: %v", parseErr.Line, line, err)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err.Error(), part)
		}
	}
}

func FuzzParse(fuzz *testing.F) {
	seeds := []string{
		"FROM freebsd:14.5-RELEASE\n",
		"FROM freebsd:14.5-RELEASE\nRUN echo hi\n",
		"FROM freebsd:14.5-RELEASE\nCOPY --chmod=u+x a /b\n",
		"FROM freebsd:14.5-RELEASE\nVOLUME /data\n",
		"FROM x:1\nRUN [\"echo\", \"hi\"]\n",
		"FROM x:1\n# escape=`\n",
	}
	for _, seed := range seeds {
		fuzz.Add(seed)
	}
	fuzz.Fuzz(func(t *testing.T, source string) {
		for _, mode := range []Mode{ModeDocker, ModeBSD} {
			instructions, err := Parse([]byte(source), mode)
			if err != nil {
				var parseErr *Error
				if !errors.As(err, &parseErr) {
					t.Fatalf("Parse returned non-*Error: %T %v", err, err)
				}
				continue
			}
			if len(instructions) == 0 || instructions[0].Kind != "FROM" {
				t.Fatalf("successful parse did not start with FROM: %+v", instructions)
			}
		}
	})
}

func TestParseAndParserHelpers(t *testing.T) {
	if _, err := Parse([]byte("FROM freebsd:14.5-RELEASE\n"), "bad"); err == nil {
		t.Error("Parse accepted an unknown mode")
	}
	if _, err := Parse(nil, ModeDocker); err == nil {
		t.Error("Parse accepted an empty build file")
	}
	if _, err := Parse([]byte("FROM x:1\nFROM x:1\n"), ModeDocker); err == nil {
		t.Error("Parse accepted multiple FROM instructions")
	}

	name, rest := splitInstruction("  RUN   echo hi  ")
	if name != "RUN" || rest != "echo hi" {
		t.Errorf("splitInstruction = %q, %q; want RUN, echo hi", name, rest)
	}

	p := &parser{mode: ModeDocker, workdir: "/"}
	for _, text := range []string{"BAD-NAME arg", "BOGUS arg"} {
		if _, err := p.parseLine(logicalLine{line: 1, text: text}); err == nil {
			t.Errorf("parseLine(%q) returned no error", text)
		}
	}
	if err := rejectBuilderSubstitution(1, "RUN", "RUN $X"); err == nil {
		t.Error("rejectBuilderSubstitution accepted a substitution")
	}
	if err := rejectBuilderSubstitution(1, "RUN", "RUN echo"); err != nil {
		t.Errorf("rejectBuilderSubstitution rejected plain input: %v", err)
	}
}
