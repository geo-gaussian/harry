package jail

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestListFromTheCapturedJLS(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "jail", "14.5-RELEASE", "jls.json"))
	if err != nil {
		t.Fatalf("read captured fixture: %v", err)
	}
	adapter := New(runner.NewFake(runner.Response{Stdout: data}))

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
