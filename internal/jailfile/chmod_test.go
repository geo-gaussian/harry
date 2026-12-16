package jailfile

import "testing"

func TestValidateChmodAcceptsOctalAndSymbolic(t *testing.T) {
	for _, mode := range []string{
		"644",
		"0755",
		"u+x",
		"u=rwx,g=rx,o=",
		"+x",
		"a-w",
		"g=u",
		"u+r-w",
	} {
		if err := ValidateChmod(mode); err != nil {
			t.Errorf("ValidateChmod(%q) error: %v", mode, err)
		}
	}
}

func TestValidateChmodRejectsMalformedModes(t *testing.T) {
	for _, mode := range []string{
		"",
		"64 4",
		"64",
		"06444",
		"888",
		"u",
		"u+",
		"u+r,",
		",u+r",
		"u+r?",
		"x+r",
		"u!r",
	} {
		if err := ValidateChmod(mode); err == nil {
			t.Errorf("ValidateChmod(%q) returned no error", mode)
		}
	}
}
