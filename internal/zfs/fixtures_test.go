package zfs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "synthetic", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func TestListFromTheCapturedFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "14.5-RELEASE", "zfs-list.txt"))
	if err != nil {
		t.Fatalf("read captured fixture: %v", err)
	}
	adapter := New(runner.NewFake(runner.Response{Stdout: data}))

	names, err := adapter.List(context.Background())
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(names) != 2 || names[0] != "hp-test" || names[1] != "hp-test/azkaban" {
		t.Errorf("names = %v, want the captured test pool", names)
	}
}
