package jailfile

import (
	"strings"
	"testing"
)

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
