package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildNoCacheUsesDatasetDiffPaths(t *testing.T) {
	buildFirst := func(t *testing.T) (*engineHarness, string) {
		t.Helper()
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "copy-basic.jailfile")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("first Build error: %v", err)
		}
		layer := h.loadsImages(t).Layers[0]
		return h, h.zfs.property(layer.Dataset, "mountpoint")
	}
	noCache := func(h *engineHarness) Options {
		options := h.options("demo:latest")
		options.NoCache = true
		return options
	}
	unexpectedCompare := func(context.Context, string, string) (bool, error) {
		return false, errors.New("unexpected full-tree compare")
	}
	t.Run("empty diff reuses equal immutable layer", func(t *testing.T) {
		h, _ := buildFirst(t)
		h.zfs.onDiff = func(context.Context, string, string) ([]string, error) { return []string{}, nil }
		h.engine.compareTrees = unexpectedCompare
		if _, err := h.engine.Build(context.Background(), noCache(h)); err != nil {
			t.Fatalf("no-cache Build error: %v", err)
		}
		if len(h.publisher.destroyCalls) != 1 {
			t.Fatalf("destroy calls = %v", h.publisher.destroyCalls)
		}
	})
	t.Run("changed path detects conflict", func(t *testing.T) {
		h, mountpoint := buildFirst(t)
		appPath := filepath.Join(mountpoint, "app.txt")
		content, err := os.ReadFile(appPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(appPath, append(content, []byte("-changed")...), 0o644); err != nil {
			t.Fatal(err)
		}
		h.zfs.onDiff = func(_ context.Context, _, dataset string) ([]string, error) {
			return []string{filepath.Join(h.zfs.property(dataset, "mountpoint"), "app.txt")}, nil
		}
		h.engine.compareTrees = unexpectedCompare
		if _, err = h.engine.Build(context.Background(), noCache(h)); !errors.Is(err, ErrLayerConflict) {
			t.Fatalf("conflict error = %v, want ErrLayerConflict", err)
		}
	})
	t.Run("diff path outside mountpoint fails", func(t *testing.T) {
		h, _ := buildFirst(t)
		h.zfs.onDiff = func(context.Context, string, string) ([]string, error) {
			return []string{"/outside/dataset/file"}, nil
		}
		h.engine.compareTrees = unexpectedCompare
		_, err := h.engine.Build(context.Background(), noCache(h))
		if err == nil || !strings.Contains(err.Error(), "comparing rebuilt layer") ||
			!strings.Contains(err.Error(), "outside mountpoint") {
			t.Fatalf("invalid diff path error = %v", err)
		}
	})
}
