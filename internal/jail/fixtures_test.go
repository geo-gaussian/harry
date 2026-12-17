package jail

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func capturedFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "jail", "14.5-RELEASE", name))
	if err != nil {
		t.Fatalf("read captured fixture %s: %v", name, err)
	}
	return data
}

func capturedExitCode(t *testing.T, name string) int {
	t.Helper()

	code, err := strconv.Atoi(strings.TrimSpace(string(capturedFixture(t, name))))
	if err != nil {
		t.Fatalf("parse captured exit code %s: %v", name, err)
	}
	return code
}

func syntheticFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "jail", "synthetic", name))
	if err != nil {
		t.Fatalf("read synthetic fixture %s: %v", name, err)
	}
	return data
}
