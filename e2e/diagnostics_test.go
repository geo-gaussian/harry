//go:build freebsd

package e2e

import (
	"strings"
	"testing"
)

func TestBoundedDiagnostic(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "trimmed", raw: "  Intel Xeon  \n", want: "Intel Xeon"},
		{name: "control characters", raw: "QEMU\nVirtual\tCPU", want: "QEMU Virtual CPU"},
		{name: "empty", raw: " \n\t", want: ""},
		{
			name: "bounded",
			raw:  strings.Repeat("x", diagnosticValueLimit+50),
			want: strings.Repeat("x", diagnosticValueLimit),
		},
		{
			name: "bounded runes",
			raw:  strings.Repeat("é", diagnosticValueLimit/2+10),
			want: strings.Repeat("é", diagnosticValueLimit/2),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := boundedDiagnostic(testCase.raw)
			if got != testCase.want || len(got) > diagnosticValueLimit {
				t.Fatalf("boundedDiagnostic(%q) = %q, want %q", testCase.raw, got, testCase.want)
			}
		})
	}
}
