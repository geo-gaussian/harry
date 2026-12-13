package jail

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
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

func TestListFromTheCapturedJLS(t *testing.T) {
	adapter := New(runner.NewFake(runner.Response{Stdout: capturedFixture(t, "jls.json")}))

	runtimes, err := adapter.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(runtimes) != 1 {
		t.Fatalf("runtimes = %+v, want one jail", runtimes)
	}
	runtime := runtimes[0]
	if runtime.JID <= 0 {
		t.Errorf("JID = %d, want a positive JID", runtime.JID)
	}
	if runtime.Name != "hp-fixture" {
		t.Errorf("Name = %q, want hp-fixture", runtime.Name)
	}
	if runtime.Path == "" {
		t.Error("Path is empty")
	}
}
