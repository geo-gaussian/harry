package jail

import (
	"errors"
	"strings"
	"testing"
)

func TestClassifyFromFixtures(t *testing.T) {
	cases := []struct {
		name   string
		stderr []byte
		want   error
	}{
		{name: "exists", stderr: capturedFixture(t, "jail-exists.txt"), want: ErrExists},
		{name: "jls missing", stderr: capturedFixture(t, "jls-missing.txt"), want: ErrNotFound},
		{name: "remove missing", stderr: capturedFixture(t, "jail-remove-missing.txt"), want: ErrNotFound},
		{name: "exec missing", stderr: capturedFixture(t, "jexec-missing.txt"), want: ErrNotFound},
		{name: "permission", stderr: syntheticFixture(t, "permission-denied.txt"), want: ErrPermission},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := classify(testCase.stderr); !errors.Is(err, testCase.want) {
				t.Fatalf("classify error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestClassifyUnknownAndEmpty(t *testing.T) {
	err := classify([]byte("jail: bad config"))
	if err == nil || !strings.Contains(err.Error(), "bad config") {
		t.Fatalf("classify error = %v, want the host message", err)
	}
	for _, class := range []error{ErrExists, ErrNotFound, ErrPermission} {
		if errors.Is(err, class) {
			t.Errorf("unknown stderr was misclassified as %v", class)
		}
	}

	err = classify(nil)
	if err == nil || !strings.Contains(err.Error(), "jail command failed") {
		t.Fatalf("classify error = %v, want the empty-stderr message", err)
	}
}

func TestJailFailureIncludesTheOperationAndReference(t *testing.T) {
	err := jailFailure("stopping jail", "demo", capturedFixture(t, "jail-remove-missing.txt"))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("jailFailure error = %v, want ErrNotFound", err)
	}
	for _, want := range []string{"stopping jail demo", "not found"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("jailFailure error %q does not contain %q", err, want)
		}
	}

	err = jailFailure("listing jails", "", []byte("boom"))
	if err == nil || !strings.Contains(err.Error(), "listing jails: jail: boom") {
		t.Fatalf("jailFailure error = %v, want the operation and host message", err)
	}
}
