package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestBuildCopiesRunsAndRegistersImage(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-run-volume.jailfile")
	result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if result.Selection.Mode != "bsd" || result.Identity == "" ||
		result.Image.Identity != result.Identity || len(result.Warnings) != 1 {
		t.Errorf("result = %+v", result)
	}
	if result.Warnings[0].Directive != "VOLUME" || result.Warnings[0].Phase != 3 {
		t.Errorf("warnings = %+v", result.Warnings)
	}
	images := h.loadsImages(t)
	if len(images.Layers) != 5 {
		t.Fatalf("layers = %+v, want 5", images.Layers)
	}
	if len(images.Images) != 2 {
		t.Fatalf("images = %+v, want base and built", images.Images)
	}
	built := images.Images[1]
	if built.Kind != jail.ImageBuilt || built.BaseImage != h.base.Digest ||
		built.Digest != built.Layers[len(built.Layers)-1] ||
		built.Dataset != images.Layers[len(images.Layers)-1].Dataset ||
		built.Snapshot != LayerSnapshotName || built.Config.WorkDir != "/work" ||
		built.Config.Env["SECRET"] != "hidden" {
		t.Errorf("built image = %+v", built)
	}
	lastLayer := images.Layers[len(images.Layers)-1]
	if !lastLayer.Skipped || lastLayer.SkipPhase != "3" ||
		images.Layers[1].Instruction != "ENV <redacted>" {
		t.Errorf("layers = %+v", images.Layers)
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("builds after success = %+v", builds)
	}
	if len(h.leases.acquired) != 1 || len(h.leases.released) != 1 ||
		h.leases.released[0] != "a1b2c3d4e5:10.0.0.9" {
		t.Errorf("leases acquired=%v released=%v", h.leases.acquired, h.leases.released)
	}
	if len(h.jails.specs) != 1 {
		t.Fatalf("jail specs = %+v", h.jails.specs)
	}
	spec := h.jails.specs[0]
	if spec.ID != "a1b2c3d4e5" || spec.Name != "hp-build-a1b2c3d4e5" ||
		spec.ConfigPath != filepath.Join(h.dataDir, "build", "a1b2c3d4e5.conf") ||
		spec.Address != "10.0.0.9" || spec.WorkDir != "/work" ||
		strings.Join(spec.Command, " ") != "/bin/sh -c echo hi" || spec.Env["SECRET"] != "hidden" ||
		string(spec.ResolverConfig) != "nameserver 127.0.0.1\n" {
		t.Errorf("jail spec = %+v", spec)
	}
	if len(h.jails.unmountCalls) != 1 || h.jails.unmountCalls[0] != filepath.Join(spec.Path, "dev") {
		t.Errorf("jail unmount calls = %v, want %s", h.jails.unmountCalls, filepath.Join(spec.Path, "dev"))
	}
	if len(h.publisher.publishCalls) != 5 {
		t.Errorf("publish calls = %v", h.publisher.publishCalls)
	}
	events := h.events()
	if !hasEventAction(events, state.ActionBuildStart) || !hasEventAction(events, state.ActionBuildWarn) ||
		!hasEventAction(events, state.ActionBuildStep) || !hasEventAction(events, state.ActionBuildSkip) ||
		!hasEventAction(events, state.ActionBuildDone) || hasEventAction(events, state.ActionBuildFail) {
		t.Errorf("events = %v", eventActions(events))
	}
	for _, event := range events {
		if strings.Contains(fmt.Sprint(event.Detail), "hidden") {
			t.Errorf("event leaked ENV value: %+v", event)
		}
	}
	if len(h.store.events) == 0 {
		t.Error("no events recorded")
	}
	if h.store.lockCalls != 1 || h.store.unlockCalls != 1 {
		t.Errorf("lock calls=%d unlock calls=%d", h.store.lockCalls, h.store.unlockCalls)
	}
	if h.engine.newID == nil {
		t.Error("newID seam was replaced")
	}
}

func TestBuildCacheHitReusesEveryLayer(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-run-skip.jailfile")
	first, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("first Build error: %v", err)
	}
	if first.Identity == "" {
		t.Fatal("first build had no identity")
	}
	imagesBefore := h.loadsImages(t)
	creates := len(h.publisher.createCalls)
	runs := h.jails.runCalls
	eventsBefore := len(h.store.events)

	second, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("second Build error: %v", err)
	}
	if second.Identity != first.Identity {
		t.Errorf("identity changed on cache hit: %q != %q", second.Identity, first.Identity)
	}
	if len(h.publisher.createCalls) != creates {
		t.Error("cache hit created a working clone")
	}
	if h.jails.runCalls != runs {
		t.Error("cache hit executed a build jail")
	}
	if imagesAfter := h.loadsImages(t); len(imagesAfter.Layers) != len(imagesBefore.Layers) {
		t.Errorf("cache hit appended layers: %d != %d", len(imagesAfter.Layers), len(imagesBefore.Layers))
	}
	newEvents := h.store.events[eventsBefore:]
	if !hasEventAction(newEvents, state.ActionBuildHit) ||
		!hasEventAction(newEvents, state.ActionBuildSkip) {
		t.Errorf("cache hit events = %v", eventActions(newEvents))
	}
	for _, event := range newEvents {
		if event.Action == state.ActionBuildStep {
			t.Errorf("cache hit recorded a step event: %+v", event)
		}
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("builds after cache hit = %+v", builds)
	}
}

func TestBuildPositionalInvalidationRebuildsDescendants(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-run-one.jailfile")
	if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
		t.Fatalf("first Build error: %v", err)
	}
	imagesBefore := h.loadsImages(t)
	h.useFixture(t, "copy-run-two.jailfile")
	creates := len(h.publisher.createCalls)
	eventsBefore := len(h.store.events)
	second, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("second Build error: %v", err)
	}
	if second.Identity == "" {
		t.Fatal("second build had no identity")
	}
	if len(h.publisher.createCalls) != creates+1 {
		t.Errorf("working clones = %d, want one rebuilt step", len(h.publisher.createCalls)-creates)
	}
	imagesAfter := h.loadsImages(t)
	if len(imagesAfter.Layers) != len(imagesBefore.Layers)+1 {
		t.Errorf("layers = %d, want %d after invalidation", len(imagesAfter.Layers), len(imagesBefore.Layers)+1)
	}
	newEvents := h.store.events[eventsBefore:]
	if !hasEventAction(newEvents, state.ActionBuildHit) ||
		!hasEventAction(newEvents, state.ActionBuildStep) {
		t.Errorf("events = %v", eventActions(newEvents))
	}
}

func TestBuildNoCacheRebuildsAndReusesEqualSnapshot(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-basic.jailfile")
	if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
		t.Fatalf("first Build error: %v", err)
	}
	imagesBefore := h.loadsImages(t)
	creates := len(h.publisher.createCalls)
	eventsBefore := len(h.store.events)
	options := h.options("demo:latest")
	options.NoCache = true
	second, err := h.engine.Build(context.Background(), options)
	if err != nil {
		t.Fatalf("no-cache Build error: %v", err)
	}
	if second.Identity == "" || len(h.publisher.createCalls) != creates+1 {
		t.Errorf("no-cache identity=%q creates=%d", second.Identity, len(h.publisher.createCalls)-creates)
	}
	if len(h.publisher.destroyCalls) != 1 ||
		h.publisher.destroyCalls[0] != "zroot/azkaban/build/a1b2c3d4e5" {
		t.Errorf("destroy calls = %v", h.publisher.destroyCalls)
	}
	if imagesAfter := h.loadsImages(t); len(imagesAfter.Layers) != len(imagesBefore.Layers) {
		t.Errorf("equal rebuild appended layers: %d != %d", len(imagesAfter.Layers), len(imagesBefore.Layers))
	}
	newEvents := h.store.events[eventsBefore:]
	if !hasEventAction(newEvents, state.ActionBuildStep) {
		t.Errorf("events = %v", eventActions(newEvents))
	}
}

func TestBuildNoCacheEqualMissPublishesLayer(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-basic.jailfile")
	options := h.options("demo:latest")
	options.NoCache = true
	if _, err := h.engine.Build(context.Background(), options); err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if len(h.loadsImages(t).Layers) != 1 || len(h.publisher.publishCalls) != 1 {
		t.Error("no-cache miss did not publish a layer")
	}
}

func TestBuildNoCacheConflictRollsBackTagAndCleansWorkingClone(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-basic.jailfile")
	first, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("first Build error: %v", err)
	}
	imagesBefore := h.loadsImages(t)
	layer := imagesBefore.Layers[0]
	layerDir := h.zfs.property(layer.Dataset, "mountpoint")
	if err := os.WriteFile(filepath.Join(layerDir, "app.txt"), []byte("changed"), 0o640); err != nil {
		t.Fatalf("mutate immutable layer for conflict fixture: %v", err)
	}
	eventsBefore := len(h.store.events)
	options := h.options("demo:latest")
	options.NoCache = true
	_, err = h.engine.Build(context.Background(), options)
	if !errors.Is(err, ErrLayerConflict) || !strings.Contains(err.Error(), layer.Identity) {
		t.Fatalf("conflict error = %v", err)
	}
	if len(h.publisher.destroyCalls) == 0 {
		t.Error("conflict did not destroy working clone")
	}
	if builds := h.loadsBuilds(t); len(builds.Builds) != 0 {
		t.Errorf("builds after conflict = %+v", builds)
	}
	imagesAfter := h.loadsImages(t)
	if len(imagesAfter.Layers) != len(imagesBefore.Layers) ||
		len(imagesAfter.Images) != len(imagesBefore.Images) ||
		imagesAfter.Images[1].Identity != first.Identity {
		t.Errorf("state changed on conflict: before=%+v after=%+v", imagesBefore, imagesAfter)
	}
	newEvents := h.store.events[eventsBefore:]
	if !hasEventAction(newEvents, state.ActionBuildFail) {
		t.Errorf("events = %v", eventActions(newEvents))
	}
	if len(h.leases.released) < 2 {
		t.Errorf("leases released = %v", h.leases.released)
	}
}

func TestBuildResolvesUserForRUNAndFinalConfig(t *testing.T) {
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
	h.useFixture(t, "user-run.jailfile")
	result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if len(h.jails.specs) != 1 {
		t.Fatalf("jail specs = %+v", h.jails.specs)
	}
	spec := h.jails.specs[0]
	if spec.UserID == nil || *spec.UserID != 1000 || spec.GroupID == nil || *spec.GroupID != 1001 {
		t.Errorf("RUN user IDs = %+v / %+v", spec.UserID, spec.GroupID)
	}
	if result.Image.Config.User != "app:staff" || result.Image.Config.UserID == nil ||
		*result.Image.Config.UserID != 1000 || result.Image.Config.GroupID == nil ||
		*result.Image.Config.GroupID != 1001 {
		t.Errorf("final config user = %+v", result.Image.Config)
	}
}

func TestBuildExecFormRunAndShellOverride(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "shell-exec.jailfile")
	if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if len(h.jails.specs) != 2 {
		t.Fatalf("jail specs = %+v", h.jails.specs)
	}
	if got := strings.Join(h.jails.specs[0].Command, " "); got != "/bin/custom -c echo shell" {
		t.Errorf("shell RUN command = %q", got)
	}
	if got := strings.Join(h.jails.specs[1].Command, "|"); got != "/bin/exec|arg value" {
		t.Errorf("exec RUN command = %q", got)
	}
}

func TestBuildMetadataDirectivesDoNotChangeFilesystem(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "metadata.jailfile")
	result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	config := result.Image.Config
	if config.WorkDir != "/srv" || config.Labels["role"] != "web" ||
		config.Maintainer != "Example Maintainer" || len(config.Expose) != 1 ||
		config.Entrypoint == nil || config.Cmd == nil {
		t.Errorf("config = %+v", config)
	}
}

func TestWithAddressLeasesAndNewBuildID(t *testing.T) {
	leases := &fakeAddressLeaser{address: "10.0.0.2"}
	engine := &Engine{}
	if got := engine.WithAddressLeases(leases); got != engine || engine.leases != leases {
		t.Fatal("WithAddressLeases did not configure the engine")
	}
	oldRand := buildIDRandRead
	t.Cleanup(func() { buildIDRandRead = oldRand })
	buildIDRandRead = func(buffer []byte) (int, error) {
		for index := range buffer {
			buffer[index] = byte(index)
		}
		return len(buffer), nil
	}
	id, err := newBuildID()
	if err != nil || id != "0001020304" {
		t.Fatalf("newBuildID = %q, %v", id, err)
	}
	boom := errors.New("rand")
	buildIDRandRead = func([]byte) (int, error) { return 0, boom }
	if _, err := newBuildID(); !errors.Is(err, boom) {
		t.Errorf("newBuildID error = %v", err)
	}
}

func TestEngineBuildLockedFailures(t *testing.T) {
	boom := errors.New("locked")
	baseJailfile := "basic.jailfile"
	cases := []struct {
		name    string
		arrange func(*testing.T, *engineHarness)
		errPart string
	}{
		{
			name: "load builds",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.store.onLoadBuilds = func() error { return boom }
			},
			errPart: "loading builds",
		},
		{
			name: "active build",
			arrange: func(t *testing.T, h *engineHarness) {
				record := jail.BuildRecord{
					ID: "b1b2c3d4e5", SourcePath: "/ctx/Jailfile", Mode: "bsd", Step: 0,
					Parent: h.base.Digest, WorkingDataset: "zroot/azkaban/build/b1b2c3d4e5",
					JailName:       "hp-build-b1b2c3d4e5",
					JailConfigPath: filepath.Join(h.dataDir, "build", "b1b2c3d4e5.conf"),
					StartedAt:      engineFixedTime, UpdatedAt: engineFixedTime,
				}
				if err := h.realStore.SaveBuilds(context.Background(), state.BuildsFile{
					SchemaVersion: state.BuildsSchemaVersion, Builds: []jail.BuildRecord{record},
				}); err != nil {
					t.Fatal(err)
				}
			},
			errPart: "another build is already active",
		},
		{
			name: "prepare datasets",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.zfs.fail("ensure:zroot/azkaban/layers", boom)
			},
			errPart: "preparing build dataset",
		},
		{
			name: "new id error",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.engine.newID = func() (string, error) { return "", boom }
			},
			errPart: "generating build id",
		},
		{
			name: "invalid new id",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.engine.newID = func() (string, error) { return "not-hex", nil }
			},
			errPart: "generated build id",
		},
		{
			name: "lease acquire",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.engine.leases = &fakeAddressLeaser{acquireErr: boom}
			},
			errPart: "acquiring build address",
		},
		{
			name: "cleanup error joined",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.publisher.createErr = boom
				h.leases.releaseErr = boom
			},
			errPart: "releasing build address",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, baseJailfile)
			testCase.arrange(t, h)
			_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
			if err == nil || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("Build error = %v, want %q", err, testCase.errPart)
			}
		})
	}
	t.Run("nil leaser and nil build jail", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, baseJailfile)
		h.engine.leases = nil
		h.engine.buildJail = nil
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("Build without leaser error: %v", err)
		}
	})
}

func TestEngineBuildValidationFailures(t *testing.T) {
	h := newEngineHarness(t)
	ctx := context.Background()
	cases := []struct {
		name    string
		options func(*Options)
		engine  func(*Engine)
		store   func(*fakeEngineStore)
		errPart string
	}{
		{name: "mode conflict", options: func(o *Options) { o.StrictDocker = true; o.StrictBSD = true }, errPart: "cannot be combined"},
		{name: "missing tag", options: func(o *Options) { o.Tag = "" }, errPart: "required"},
		{name: "bad tag", options: func(o *Options) { o.Tag = "bad tag" }, errPart: "invalid build tag"},
		{name: "missing dataset root", options: func(o *Options) { o.DatasetRoot = " " }, errPart: "requires a dataset root"},
		{name: "missing data dir", options: func(o *Options) { o.DataDir = "" }, errPart: "requires a dataset root"},
		{name: "stdin context", options: func(o *Options) { o.ContextDir = "-" }, errPart: "stdin"},
		{name: "url context", options: func(o *Options) { o.ContextDir = "https://example.com/ctx" }, errPart: "URL"},
		{name: "reconcile", engine: func(e *Engine) { e.reconciler = &fakeReconcileService{err: errBoom()} }, errPart: "reconciling state"},
		{name: "lock", store: func(s *fakeEngineStore) { s.onLock = func() error { return errBoom() } }, errPart: "locking state"},
		{name: "parse", options: func(o *Options) { o.ContextDir = t.TempDir() }, errPart: "no build file"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fresh := newEngineHarness(t)
			options := fresh.options("demo:latest")
			if testCase.options != nil {
				testCase.options(&options)
			}
			if testCase.engine != nil {
				testCase.engine(fresh.engine)
			}
			if testCase.store != nil {
				testCase.store(fresh.store)
			}
			_, err := fresh.engine.Build(ctx, options)
			if err == nil || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("Build error = %v, want %q", err, testCase.errPart)
			}
		})
	}

	// Reconciler success and context default "." are accepted paths.
	t.Run("reconcile success and default context", func(t *testing.T) {
		fresh := newEngineHarness(t)
		reconciler := &fakeReconcileService{}
		fresh.engine.reconciler = reconciler
		options := fresh.options("demo:latest")
		options.ContextDir = ""
		if _, err := fresh.engine.Build(ctx, options); err == nil {
			t.Fatal("expected no default Jailfile in the package directory to fail")
		}
		if reconciler.calls != 1 {
			t.Errorf("reconciler calls = %d", reconciler.calls)
		}
	})
	// The engine default seams must be usable.
	t.Run("default seams", func(t *testing.T) {
		if h.engine.readFile == nil || h.engine.readDir == nil || h.engine.getwd == nil ||
			h.engine.removeFile == nil || h.engine.now == nil || h.engine.newID == nil ||
			h.engine.compareTrees == nil || h.engine.archiveHandler == nil {
			t.Error("new engine initialisation left nil seams")
		}
	})
}

func TestEngineBuildNoStepsAndExplicitFile(t *testing.T) {
	h := newEngineHarness(t)
	h.useFixture(t, "only-from.jailfile")
	if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
		!strings.Contains(err.Error(), "no instructions after FROM") {
		t.Errorf("FROM-only error = %v", err)
	}
	// Explicit -f reads the build file through the directory seam.
	h.useFixture(t, "basic.jailfile")
	h.engine.getwd = func() (string, error) { return h.contextDir, nil }
	options := h.options("demo:latest")
	options.FilePath = "Jailfile"
	options.FileSet = true
	if _, err := h.engine.Build(context.Background(), options); err != nil {
		t.Fatalf("explicit file Build error: %v", err)
	}
}

func TestBuildRejectsRemoteContextAndNoJailfile(t *testing.T) {
	h := newEngineHarness(t)
	for _, value := range []string{"-", "https://example.com/ctx", "git@example.com:ctx"} {
		options := h.options("demo:latest")
		options.ContextDir = value
		if _, err := h.engine.Build(context.Background(), options); err == nil {
			t.Errorf("Build accepted context %q", value)
		}
	}
	if _, err := os.Stat(filepath.Join(h.contextDir, "missing")); err == nil {
		t.Fatal("unexpected missing file")
	}
}
