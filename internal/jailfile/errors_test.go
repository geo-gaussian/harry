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
		{
			name: "formatted line",
			err:  errorf(5, "FROM", "bad %s", "reference"),
			want: []string{"line 5", "FROM: bad reference"},
		},
		{
			name: "formatted phase",
			err:  phaseErrorf(6, "RUN", 6, "deferred %s", "flag"),
			want: []string{"line 6", "RUN: deferred flag", "Phase 6"},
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
