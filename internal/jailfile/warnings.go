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
			Message: fmt.Sprintf("%s is deferred to Phase %d and was skipped; the image may differ",
				instruction.Kind, instruction.SkipPhase),
		})
	}
	return warnings
}
