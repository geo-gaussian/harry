package jailfile

import (
	"strings"
	"testing"
)

func TestParseWordsQuotingAndEscapes(t *testing.T) {
	words, err := parseWords(`one "two words" "quoted\"quote" 'three \ four' five\ six`)
	if err != nil {
		t.Fatalf("parseWords error: %v", err)
	}
	want := []string{"one", "two words", `quoted"quote`, `three \ four`, "five six"}
	if len(words) != len(want) {
		t.Fatalf("parseWords = %q, want %q", words, want)
	}
	for index := range want {
		if words[index] != want[index] {
			t.Errorf("word %d = %q, want %q", index, words[index], want[index])
		}
	}
	if words, err := parseWords("   "); err != nil || words != nil {
		t.Errorf("parseWords blank = %v, %v", words, err)
	}
	if words, err := parseWords(`""`); err != nil || len(words) != 1 || words[0] != "" {
		t.Errorf("parseWords empty quotes = %q, %v", words, err)
	}
}

func TestParseWordsErrors(t *testing.T) {
	cases := []string{
		`"unterminated`,
		`'unterminated`,
		`trailing\`,
		`"trailing\`,
	}
	for _, input := range cases {
		if _, err := parseWords(input); err == nil {
			t.Errorf("parseWords(%q) returned no error", input)
		}
	}
}

func TestSplitWordAndHelpers(t *testing.T) {
	word, rest, err := splitWord("alpha beta gamma")
	if err != nil || word != "alpha" || strings.TrimSpace(rest) != "beta gamma" {
		t.Fatalf("splitWord = %q, %q, %v", word, rest, err)
	}
	if word, rest, err := splitWord("   "); err != nil || word != "" || rest != "" {
		t.Errorf("splitWord blank = %q, %q, %v", word, rest, err)
	}
	first, rest := splitFirstToken("  token rest here")
	if first != "token" || strings.TrimSpace(rest) != "rest here" {
		t.Errorf("splitFirstToken = %q, %q", first, rest)
	}
	if first, rest := splitFirstToken("single"); first != "single" || rest != "" {
		t.Errorf("splitFirstToken single = %q, %q", first, rest)
	}
	if key, value, err := splitAssignment("KEY=value=more"); err != nil || key != "KEY" || value != "value=more" {
		t.Errorf("splitAssignment = %q, %q, %v", key, value, err)
	}
	if _, _, err := splitAssignment("missing separator"); err == nil {
		t.Error("splitAssignment returned no error")
	}
}
