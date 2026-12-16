package jailfile

import (
	"fmt"
	"strings"
)

// ValidateChmod validates the octal and symbolic forms accepted by
// COPY/ADD --chmod.
func ValidateChmod(mode string) error {
	if mode == "" {
		return fmt.Errorf("chmod mode is empty")
	}
	if strings.ContainsAny(mode, " \t\r\n") {
		return fmt.Errorf("chmod mode %q contains whitespace", mode)
	}
	octal := true
	for index := 0; index < len(mode); index++ {
		if mode[index] < '0' || mode[index] > '7' {
			octal = false
			break
		}
	}
	if octal {
		if len(mode) < 3 || len(mode) > 4 {
			return fmt.Errorf("octal chmod mode %q must have 3 or 4 digits", mode)
		}
		return nil
	}
	for _, clause := range strings.Split(mode, ",") {
		if err := validateSymbolicClause(clause); err != nil {
			return fmt.Errorf("invalid chmod mode %q: %w", mode, err)
		}
	}
	return nil
}

func validateSymbolicClause(clause string) error {
	if clause == "" {
		return fmt.Errorf("empty symbolic clause")
	}
	index := 0
	for index < len(clause) && isWhoChar(clause[index]) {
		index++
	}
	if index == len(clause) {
		return fmt.Errorf("clause %q has no operation", clause)
	}
	groups := 0
	for index < len(clause) {
		op := clause[index]
		if op != '+' && op != '-' && op != '=' {
			return fmt.Errorf("unexpected character %q", op)
		}
		index++
		start := index
		for index < len(clause) && isPermChar(clause[index]) {
			index++
		}
		if index == start && op != '=' {
			return fmt.Errorf("operation %q has no permissions", op)
		}
		groups++
	}
	return nil
}

func isWhoChar(ch byte) bool {
	switch ch {
	case 'u', 'g', 'o', 'a':
		return true
	default:
		return false
	}
}

func isPermChar(ch byte) bool {
	switch ch {
	case 'r', 'w', 'x', 'X', 's', 't', 'u', 'g', 'o':
		return true
	default:
		return false
	}
}
