package jailfile

import (
	"strings"
	"testing"
)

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

func TestSafeSummaryRedactsEnvironment(t *testing.T) {
	instruction := Instruction{Kind: "ENV", Args: []string{"SECRET=super-secret-value"}}
	summary := instruction.SafeSummary()
	if strings.Contains(summary, "super-secret-value") || summary != "ENV <redacted>" {
		t.Errorf("SafeSummary = %q", summary)
	}
	label := Instruction{Kind: "LABEL", Args: []string{"role=web"}}
	if got := label.SafeSummary(); got != "LABEL role=web" {
		t.Errorf("label SafeSummary = %q", got)
	}
}
