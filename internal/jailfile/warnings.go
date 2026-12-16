package jailfile

import "fmt"

// Warnings returns a warning for every skipped standalone deferred directive.
func Warnings(instructions []Instruction) []Warning {
	warnings := make([]Warning, 0)
	for _, instruction := range instructions {
		if !instruction.Skipped {
			continue
		}
		warnings = append(warnings, Warning{
			Line:      instruction.Line,
			Directive: instruction.Kind,
			Phase:     instruction.SkipPhase,
			Message:   fmt.Sprintf("%s is deferred to Phase %d and was skipped", instruction.Kind, instruction.SkipPhase),
		})
	}
	return warnings
}

// SummaryWarning returns the final warning when deferred directives were
// skipped, or nil when nothing was skipped.
func SummaryWarning(warnings []Warning) *Warning {
	if len(warnings) == 0 {
		return nil
	}
	return &Warning{
		Message: "deferred directives were skipped; the image may differ from the intended Dockerfile",
	}
}

// BuildPlan combines a discovery selection with parsed instructions and their
// selection and deferred warnings.
func BuildPlan(selection Selection, instructions []Instruction) Plan {
	warnings := append([]Warning(nil), selection.Warnings...)
	warnings = append(warnings, Warnings(instructions)...)
	return Plan{
		Selection:    selection,
		Instructions: instructions,
		Warnings:     warnings,
	}
}
