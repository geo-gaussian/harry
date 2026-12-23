package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestSessionRecordsInitialWarnings(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	session.warnings = []jailfile.Warning{{Line: 2, Directive: "TEST", Phase: 6, Message: "future warning"}}
	if err := session.start(); err != nil {
		t.Fatalf("start error: %v", err)
	}
	if !hasEventAction(h.store.events, state.ActionBuildWarn) {
		t.Errorf("events = %v", eventActions(h.store.events))
	}
	h.store.onAppendEvent = func(event state.Event) error {
		if event.Action == state.ActionBuildWarn {
			return errors.New("warn")
		}
		return nil
	}
	session = h.directSession(plannedBuild{})
	session.warnings = []jailfile.Warning{{Line: 2, Directive: "TEST", Message: "future warning"}}
	if err := session.start(); err == nil || !strings.Contains(err.Error(), "recording build.warn") {
		t.Errorf("warning event error = %v", err)
	}
}

func TestSessionStartAndPersistFailures(t *testing.T) {
	boom := errors.New("store")
	t.Run("start save builds", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		h.store.onSaveBuilds = func(file state.BuildsFile) error {
			if len(file.Builds) > 0 {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "recording build transaction") {
			t.Fatalf("start save error = %v", err)
		}
		if len(h.loadsImages(t).Images) != 1 {
			t.Error("start failure registered an image")
		}
	})
	t.Run("start event", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		h.store.onAppendEvent = func(event state.Event) error {
			if event.Action == state.ActionBuildStart {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "recording build.start event") {
			t.Fatalf("start event error = %v", err)
		}
		if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
			t.Errorf("builds after cleanup = %+v", builds)
		}
	})
	t.Run("warning event", func(t *testing.T) {
		h := newEngineHarness(t)
		tarData := makeTar(t, tarSpec{name: "script", body: "x", mode: 0o4755})
		if err := os.WriteFile(filepath.Join(h.contextDir, "archive.tar"), tarData, 0o600); err != nil {
			t.Fatal(err)
		}
		h.useFixture(t, "add-archive.jailfile")
		h.store.onAppendEvent = func(event state.Event) error {
			if event.Action == state.ActionBuildWarn {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "recording build.warn event") {
			t.Fatalf("warning event error = %v", err)
		}
	})
	for _, testCase := range []struct {
		name      string
		failAt    int
		wantLayer bool
	}{
		{name: "pre-snapshot persist", failAt: 2, wantLayer: false},
		{name: "post-save persist", failAt: 3, wantLayer: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, "basic.jailfile")
			calls := 0
			h.store.onSaveBuilds = func(file state.BuildsFile) error {
				if len(file.Builds) == 0 {
					return nil
				}
				calls++
				if calls == testCase.failAt {
					return boom
				}
				return nil
			}
			_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), "updating build transaction") {
				t.Fatalf("persist error = %v", err)
			}
			images := h.loadsImages(t)
			if (len(images.Layers) == 1) != testCase.wantLayer {
				t.Errorf("layers = %d, want layer presence %v", len(images.Layers), testCase.wantLayer)
			}
			if len(images.Images) != 1 {
				t.Errorf("persist failure registered an image: %+v", images.Images)
			}
			if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
				t.Errorf("builds after cleanup = %+v", builds)
			}
		})
	}
	t.Run("cache hit persist", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		first, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil {
			t.Fatalf("first Build error: %v", err)
		}
		calls := 0
		h.store.onSaveBuilds = func(file state.BuildsFile) error {
			if len(file.Builds) == 0 {
				return nil
			}
			calls++
			if calls == 2 {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) {
			t.Fatalf("cache hit persist error = %v", err)
		}
		images := h.loadsImages(t)
		if len(images.Images) != 2 || images.Images[1].Identity != first.Identity {
			t.Errorf("cache hit persist failure changed images: %+v", images.Images)
		}
	})
}

func TestSessionRegisterFailureBranches(t *testing.T) {
	boom := errors.New("register")
	t.Run("register load images", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		calls := 0
		h.store.onLoadImages = func() error {
			calls++
			if calls == 4 {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "loading existing images") {
			t.Fatalf("register load error = %v", err)
		}
		images := h.loadsImages(t)
		if len(images.Images) != 1 || len(images.Layers) != 1 {
			t.Errorf("images = %+v", images)
		}
	})
	t.Run("register save images", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		calls := 0
		h.store.onSaveImages = func(state.ImagesFile) error {
			calls++
			if calls == 2 {
				return boom
			}
			return nil
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "registering built image") {
			t.Fatalf("register save error = %v", err)
		}
		images := h.loadsImages(t)
		if len(images.Images) != 1 || len(images.Layers) != 1 {
			t.Errorf("images = %+v", images)
		}
	})
}

func buildUserImage(t *testing.T) (*engineHarness, jail.Layer) {
	t.Helper()
	h := newEngineHarness(t)
	h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
		dir := h.makeWorkingDir(t, workDataset)
		if err := os.MkdirAll(filepath.Join(dir, "etc"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "etc", "passwd"),
			[]byte("app:x:1000:1001::/app:/bin/sh\n"), 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "etc", "group"),
			[]byte("staff:x:1001:\n"), 0o644)
	}
	h.useFixture(t, "user-only.jailfile")
	if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
		t.Fatalf("initial USER Build error: %v", err)
	}
	images := h.loadsImages(t)
	return h, images.Layers[0]
}

func TestSessionResolveFinalConfigFailures(t *testing.T) {
	boom := errors.New("resolve")
	t.Run("mountpoint property error", func(t *testing.T) {
		h, layer := buildUserImage(t)
		h.zfs.fail("get:"+layer.Dataset+":mountpoint", boom)
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "reading top layer mountpoint") {
			t.Fatalf("mountpoint error = %v", err)
		}
	})
	t.Run("unusable mountpoint", func(t *testing.T) {
		h, layer := buildUserImage(t)
		h.zfs.setProperty(layer.Dataset, "mountpoint", "none")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "unusable mountpoint") {
			t.Fatalf("unusable mountpoint error = %v", err)
		}
	})
	t.Run("passwd read error", func(t *testing.T) {
		h, layer := buildUserImage(t)
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "etc", "passwd"), 0o755); err != nil {
			t.Fatal(err)
		}
		h.zfs.setProperty(layer.Dataset, "mountpoint", dir)
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/passwd") {
			t.Fatalf("passwd error = %v", err)
		}
	})
	t.Run("group read error", func(t *testing.T) {
		h, layer := buildUserImage(t)
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "etc", "group"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "etc", "passwd"),
			[]byte("app:x:1000:1001::/app:/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.zfs.setProperty(layer.Dataset, "mountpoint", dir)
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/group") {
			t.Fatalf("group error = %v", err)
		}
	})
	t.Run("unknown user", func(t *testing.T) {
		h, layer := buildUserImage(t)
		h.zfs.setProperty(layer.Dataset, "mountpoint", t.TempDir())
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "resolving image USER app") {
			t.Fatalf("unknown user error = %v", err)
		}
	})
}

func TestSessionFinishFailuresRollBackImage(t *testing.T) {
	boom := errors.New("finish")
	cases := []struct {
		name    string
		arrange func(*engineHarness)
		errPart string
		builds  int
	}{
		{
			name: "config removal",
			arrange: func(h *engineHarness) {
				h.engine.removeFile = func(string) error { return boom }
			},
			errPart: "removing build config",
			builds:  1,
		},
		{
			name: "lease release",
			arrange: func(h *engineHarness) {
				h.leases.releaseErr = boom
			},
			errPart: "releasing build address",
			builds:  1,
		},
		{
			name: "clear record",
			arrange: func(h *engineHarness) {
				h.store.onSaveBuilds = func(file state.BuildsFile) error {
					if len(file.Builds) == 0 {
						return boom
					}
					return nil
				}
			},
			errPart: "clearing build transaction",
			builds:  1,
		},
		{
			name: "complete event",
			arrange: func(h *engineHarness) {
				h.store.onAppendEvent = func(event state.Event) error {
					if event.Action == state.ActionBuildDone {
						return boom
					}
					return nil
				}
			},
			errPart: "recording build.complete event",
			builds:  0,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, "basic.jailfile")
			testCase.arrange(h)
			_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("finish error = %v, want %q", err, testCase.errPart)
			}
			images := h.loadsImages(t)
			if len(images.Images) != 1 || images.Images[0].Identity != h.base.Identity {
				t.Errorf("built image residue after finish failure: %+v", images.Images)
			}
			builds := h.loadsBuilds(t)
			if len(builds.Builds) != testCase.builds {
				t.Errorf("builds after finish failure = %+v, want %d", builds.Builds, testCase.builds)
			}
			if !hasEventAction(h.store.events, state.ActionBuildFail) {
				t.Errorf("events = %v", eventActions(h.store.events))
			}
		})
	}
}
