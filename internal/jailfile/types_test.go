package jailfile

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorFormatting(t *testing.T) {
	cases := []struct {
		name string
		err  *Error
		want []string
	}{
		{
			name: "line and reason",
			err:  errorAt(3, "", "bad syntax"),
			want: []string{"line 3", "bad syntax"},
		},
		{
			name: "directive and phase",
			err:  phaseError(4, "ARG", "deferred", 6),
			want: []string{"line 4", "ARG", "deferred", "Phase 6"},
		},
		{
			name: "no line",
			err:  &Error{Reason: "plain"},
			want: []string{"plain"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			message := testCase.err.Error()
			for _, want := range testCase.want {
				if !strings.Contains(message, want) {
					t.Errorf("Error() = %q, missing %q", message, want)
				}
			}
			var target *Error
			if !errors.As(testCase.err, &target) {
				t.Error("Error does not unwrap to *Error")
			}
		})
	}
}

func TestInstructionString(t *testing.T) {
	cases := []struct {
		instruction Instruction
		want        string
	}{
		{Instruction{Kind: "FROM", Args: []string{"freebsd:14.5-RELEASE"}}, "FROM freebsd:14.5-RELEASE"},
		{Instruction{Kind: "RUN", Form: CommandShell, Command: "echo hi"}, "RUN echo hi"},
		{Instruction{Kind: "CMD"}, "CMD"},
	}
	for _, testCase := range cases {
		if got := testCase.instruction.String(); got != testCase.want {
			t.Errorf("String() = %q, want %q", got, testCase.want)
		}
	}
}

func TestWarningsForDeferredDirectives(t *testing.T) {
	instructions := []Instruction{
		{Kind: "FROM", Line: 1, Args: []string{"freebsd:14.5-RELEASE"}},
		{Kind: "VOLUME", Line: 2, Skipped: true, SkipPhase: 3},
		{Kind: "STOPSIGNAL", Line: 3, Skipped: true, SkipPhase: 3},
		{Kind: "HEALTHCHECK", Line: 4, Skipped: true, SkipPhase: 3},
	}
	warnings := Warnings(instructions)
	if len(warnings) != 3 {
		t.Fatalf("warnings = %+v, want 3", warnings)
	}
	for index, want := range []string{"VOLUME", "STOPSIGNAL", "HEALTHCHECK"} {
		if warnings[index].Directive != want || warnings[index].Line != index+2 ||
			warnings[index].Phase != 3 || !strings.Contains(warnings[index].Message, "skipped") {
			t.Errorf("warning %d = %+v", index, warnings[index])
		}
	}
	if got := Warnings(nil); len(got) != 0 {
		t.Errorf("Warnings(nil) = %+v", got)
	}
	if SummaryWarning(nil) != nil {
		t.Error("SummaryWarning(nil) is not nil")
	}
	summary := SummaryWarning(warnings)
	if summary == nil || !strings.Contains(summary.Message, "image may differ") {
		t.Errorf("SummaryWarning = %+v", summary)
	}
	selection := Selection{
		Path:     "ctx/Jailfile",
		Mode:     ModeBSD,
		Warnings: []Warning{{Directive: "Jailfile", Message: "variant warning"}},
	}
	plan := BuildPlan(selection, instructions)
	if len(plan.Warnings) != 4 || !strings.Contains(plan.Warnings[0].Message, "variant") ||
		len(plan.Selection.Warnings) != 1 || len(plan.Instructions) != len(instructions) {
		t.Errorf("BuildPlan = %+v", plan)
	}
}

func TestFakeDirectorySeam(t *testing.T) {
	var _ Directory = (*fakeDirectory)(nil)
	directory := &fakeDirectory{
		entries: map[string][]Entry{".": {{Name: "Jailfile"}}},
		files:   map[string][]byte{"Jailfile": []byte("FROM freebsd:14.5-RELEASE\n")},
	}
	entries, err := directory.ReadDir(".")
	if err != nil || len(entries) != 1 {
		t.Fatalf("ReadDir = %+v, %v", entries, err)
	}
	if data, err := directory.ReadFile("Jailfile"); err != nil || len(data) == 0 {
		t.Fatalf("ReadFile = %q, %v", data, err)
	}
}
