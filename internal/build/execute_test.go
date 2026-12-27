package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/state"
)

func setBaseConfig(t *testing.T, h *engineHarness, config jail.ImageConfig) {
	t.Helper()
	images := h.loadsImages(t)
	images.Images[0].Config = config
	if err := h.realStore.SaveImages(context.Background(), images); err != nil {
		t.Fatalf("save base config: %v", err)
	}
}

func TestExecuteStepFailureBranches(t *testing.T) {
	boom := errors.New("step")
	cases := []struct {
		name     string
		jailfile string
		arrange  func(*testing.T, *engineHarness)
		errPart  string
		wantBoom bool
	}{
		{
			name:     "cache decide error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				calls := 0
				h.store.onLoadImages = func() error {
					calls++
					if calls == 2 {
						return boom
					}
					return nil
				}
			},
			errPart: "checking cache for step 1", wantBoom: true,
		},
		{
			name:     "create working clone error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.publisher.createErr = boom
			},
			errPart: "creating working clone for step 1", wantBoom: true,
		},
		{
			name:     "working mountpoint error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.zfs.fail("get:zroot/harry/build/a1b2c3d4e5:mountpoint", boom)
			},
			errPart: "reading working mountpoint", wantBoom: true,
		},
		{
			name:     "unusable working mountpoint",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
					h.makeWorkingDir(t, workDataset)
					h.zfs.setProperty(workDataset, "mountpoint", "none")
					return nil
				}
			},
			errPart: "unusable mountpoint",
		},
		{
			name:     "apply instruction no jail",
			jailfile: "run-echo.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.engine.buildJail = nil
			},
			errPart: "line 2 RUN: RUN requires a build jail adapter",
		},
		{
			name:     "publish persist pre-snapshot error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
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
			},
			errPart: "updating build transaction", wantBoom: true,
		},
		{
			name:     "snapshot error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.publisher.snapshotErr = boom
			},
			errPart: "snapshotting working layer", wantBoom: true,
		},
		{
			name:     "publish error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.publisher.publishErr = boom
			},
			errPart: "publishing layer", wantBoom: true,
		},
		{
			name:     "record layer load images error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				calls := 0
				h.store.onLoadImages = func() error {
					calls++
					if calls == 3 {
						return boom
					}
					return nil
				}
			},
			errPart: "loading images to record layer", wantBoom: true,
		},
		{
			name:     "record layer save images error",
			jailfile: "basic.jailfile",
			arrange: func(_ *testing.T, h *engineHarness) {
				h.store.onSaveImages = func(state.ImagesFile) error { return boom }
			},
			errPart: "recording layer", wantBoom: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, testCase.jailfile)
			testCase.arrange(t, h)
			_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
			if (testCase.wantBoom && !errors.Is(err, boom)) || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("Build error = %v, want %q", err, testCase.errPart)
			}
			images := h.loadsImages(t)
			if len(images.Images) != 1 {
				t.Errorf("failed build registered an image: %+v", images.Images)
			}
		})
	}
}

func TestCopyAndAddInstructionFailureBranches(t *testing.T) {
	boom := errors.New("copy")
	t.Run("copy passwd read error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "copy-basic.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			return os.MkdirAll(filepath.Join(dir, "etc", "passwd"), 0o755)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/passwd") {
			t.Errorf("passwd read error = %v", err)
		}
	})
	t.Run("copy group read error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "copy-basic.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			if err := os.MkdirAll(filepath.Join(dir, "etc", "group"), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "etc", "passwd"), []byte("root:x:0:0::/:/bin/sh\n"), 0o644)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/group") {
			t.Errorf("group read error = %v", err)
		}
	})
	t.Run("add executes", func(t *testing.T) {
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "add-file.jailfile")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("ADD Build error: %v", err)
		}
	})
	t.Run("copy apply error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "copy-blocked.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			return os.WriteFile(filepath.Join(dir, "blocked"), []byte("file"), 0o644)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "not a directory") {
			t.Errorf("copy apply error = %v", err)
		}
	})
	t.Run("add warning recorded", func(t *testing.T) {
		h := newEngineHarness(t)
		tarData := makeTar(t, tarSpec{name: "script", body: "x", mode: 0o4755})
		if err := os.WriteFile(filepath.Join(h.contextDir, "archive.tar"), tarData, 0o600); err != nil {
			t.Fatal(err)
		}
		h.useFixture(t, "add-archive.jailfile")
		result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil {
			t.Fatalf("ADD warning Build error: %v", err)
		}
		if len(result.Warnings) == 0 ||
			!strings.Contains(strings.Join(warningMessages(result.Warnings), " "), "stripped implicit") {
			t.Errorf("warnings = %+v", result.Warnings)
		}
		if !hasEventAction(h.store.events, state.ActionBuildWarn) {
			t.Errorf("events = %v", eventActions(h.store.events))
		}
	})
	t.Run("add warning event error", func(t *testing.T) {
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
			t.Errorf("warning event error = %v", err)
		}
	})
}

func warningMessages(warnings []jailfile.Warning) []string {
	messages := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		messages = append(messages, warning.Message)
	}
	return messages
}

func TestRUNInstructionFailureBranches(t *testing.T) {
	boom := errors.New("run")
	namedUserConfig := jail.ImageConfig{User: "app"}
	t.Run("run passwd read error", func(t *testing.T) {
		h := newEngineHarness(t)
		setBaseConfig(t, h, namedUserConfig)
		h.useFixture(t, "run-id.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			return os.MkdirAll(filepath.Join(dir, "etc", "passwd"), 0o755)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/passwd") {
			t.Errorf("RUN passwd error = %v", err)
		}
	})
	t.Run("run group read error", func(t *testing.T) {
		h := newEngineHarness(t)
		setBaseConfig(t, h, namedUserConfig)
		h.useFixture(t, "run-id.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			if err := os.MkdirAll(filepath.Join(dir, "etc", "group"), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "etc", "passwd"),
				[]byte("app:x:1000:1001::/app:/bin/sh\n"), 0o644)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/group") {
			t.Errorf("RUN group error = %v", err)
		}
	})
	t.Run("run resolve user error", func(t *testing.T) {
		h := newEngineHarness(t)
		setBaseConfig(t, h, namedUserConfig)
		h.useFixture(t, "run-id.jailfile")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "resolving RUN user app") {
			t.Errorf("RUN user error = %v", err)
		}
	})
	t.Run("remove not found is clean", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-id.jailfile")
		h.jails.removeErr = jail.ErrNotFound
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("RUN not found remove error: %v", err)
		}
	})
	t.Run("devfs unmount error is ignored", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-id.jailfile")
		h.jails.unmountErr = boom
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("RUN with devfs unmount error: %v", err)
		}
		if len(h.jails.unmountCalls) != 1 {
			t.Errorf("jail unmount calls = %v, want 1", h.jails.unmountCalls)
		}
	})
	t.Run("run error remove error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-id.jailfile")
		h.jails.runErr = boom
		h.jails.removeErr = errors.New("remove")
		_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "remove") {
			t.Errorf("run and remove error = %v", err)
		}
	})
	t.Run("run error remove clean", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-id.jailfile")
		h.jails.runErr = boom
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) {
			t.Errorf("run error = %v", err)
		}
	})
	t.Run("remove error after run", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-id.jailfile")
		h.jails.removeErr = boom
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "removing build jail") {
			t.Errorf("remove error = %v", err)
		}
	})
	t.Run("nonzero exit stderr redacted", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "env-secret-run.jailfile")
		h.jails.runResult = BuildJailResult{ExitCode: 7, Stderr: []byte("failure topsecret\n")}
		_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err == nil || !strings.Contains(err.Error(), "exited with status 7: failure ***") ||
			strings.Contains(err.Error(), "topsecret") {
			t.Errorf("nonzero exit error = %v", err)
		}
	})
	t.Run("nonzero exit empty stderr", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		h.jails.runResult = BuildJailResult{ExitCode: 3, Stderr: []byte("   \n")}
		_, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err == nil || !strings.Contains(err.Error(), "exited with status 3") ||
			strings.Contains(err.Error(), ":") == false {
			t.Errorf("empty stderr error = %v", err)
		}
	})
}

func TestWorkdirAndUserInstructionValidation(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	if err := session.applyInstruction(jailfile.Instruction{Kind: "WORKDIR"}, jail.ImageConfig{},
		t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "WORKDIR requires one path") {
		t.Errorf("WORKDIR args error = %v", err)
	}
	if err := session.applyInstruction(jailfile.Instruction{Kind: "WORKDIR", Args: []string{"/work"}},
		jail.ImageConfig{}, ""); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("WORKDIR empty root error = %v", err)
	}
	filePath := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := session.applyInstruction(jailfile.Instruction{Kind: "WORKDIR", Args: []string{"/work"}},
		jail.ImageConfig{}, filePath); err == nil {
		t.Error("WORKDIR non-directory root returned no error")
	}
	if err := session.applyInstruction(jailfile.Instruction{Kind: "USER"}, jail.ImageConfig{}, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "USER requires one user[:group]") {
		t.Errorf("USER args error = %v", err)
	}
	if err := session.applyInstruction(jailfile.Instruction{Kind: "FROM"}, jail.ImageConfig{}, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "unsupported instruction") {
		t.Errorf("unsupported instruction error = %v", err)
	}
	session.e.buildJail = h.jails
	if err := session.applyInstruction(jailfile.Instruction{Kind: "RUN", Line: 2},
		jail.ImageConfig{}, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "shell or exec form") {
		t.Errorf("RUN form error = %v", err)
	}
	if _, err := runCommand(jailfile.Instruction{Kind: "RUN"}, jail.ImageConfig{}); err == nil ||
		!strings.Contains(err.Error(), "shell or exec form") {
		t.Errorf("runCommand error = %v", err)
	}
}

func TestLegacySkippedInstructionBranches(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	if err := session.start(); err != nil {
		t.Fatalf("start error: %v", err)
	}
	skipped := jailfile.Instruction{Kind: "VOLUME", Args: []string{"/legacy"}, Skipped: true, SkipPhase: 3}
	if err := session.applyInstruction(skipped, jail.ImageConfig{}, t.TempDir()); err != nil {
		t.Errorf("skipped applyInstruction error = %v", err)
	}
	layer := jail.Layer{Identity: "layer", Dataset: "zroot/harry/layers/layer", Snapshot: "layer"}
	if err := session.reuseStep(0, PlannedLayer{Skipped: true}, layer, false); err != nil {
		t.Fatalf("reuseStep error: %v", err)
	}
	identity := "sha256:" + strings.Repeat("a", 64)
	step := PlannedLayer{Identity: identity, Parent: h.base.Digest, Mode: jailfile.ModeBSD,
		Skipped: true, SkipPhase: "6", Summary: "legacy skipped"}
	if err := session.publishNew(1, step); err != nil {
		t.Fatalf("publishNew error: %v", err)
	}
	if !hasEventAction(h.store.events, state.ActionBuildSkip) {
		t.Errorf("events = %v", eventActions(h.store.events))
	}
}

func TestBoundedOutputTruncates(t *testing.T) {
	output := boundedOutput([]byte(strings.Repeat("x", maxBoundedOutput+5)), nil)
	if !strings.HasSuffix(output, "...[truncated]") || len(output) != maxBoundedOutput+len("...[truncated]") {
		t.Errorf("boundedOutput length = %d", len(output))
	}
}

func TestUserInstructionFailureBranches(t *testing.T) {
	t.Run("user passwd read error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "user-only.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			return os.MkdirAll(filepath.Join(dir, "etc", "passwd"), 0o755)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/passwd") {
			t.Errorf("USER passwd error = %v", err)
		}
	})
	t.Run("user group read error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "user-only.jailfile")
		h.publisher.onCreate = func(_ context.Context, _, workDataset string) error {
			dir := h.makeWorkingDir(t, workDataset)
			if err := os.MkdirAll(filepath.Join(dir, "etc", "group"), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "etc", "passwd"),
				[]byte("app:x:1000:1001::/app:/bin/sh\n"), 0o644)
		}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading image database etc/group") {
			t.Errorf("USER group error = %v", err)
		}
	})
	t.Run("user unknown", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "user-only.jailfile")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "resolving USER app") {
			t.Errorf("USER unknown error = %v", err)
		}
	})
}

func TestCompareRebuildAndPublishNewErrorBranches(t *testing.T) {
	boom := errors.New("compare")
	firstBuild := func(t *testing.T) (*engineHarness, jail.Layer) {
		t.Helper()
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("initial Build error: %v", err)
		}
		images := h.loadsImages(t)
		return h, images.Layers[0]
	}
	rebuild := func(t *testing.T, arrange func(*engineHarness, jail.Layer)) (*engineHarness, error) {
		t.Helper()
		h, layer := firstBuild(t)
		arrange(h, layer)
		options := h.options("demo:latest")
		options.NoCache = true
		_, err := h.engine.Build(context.Background(), options)
		return h, err
	}
	t.Run("existing mountpoint property error", func(t *testing.T) {
		_, err := rebuild(t, func(h *engineHarness, layer jail.Layer) {
			h.zfs.fail("get:"+layer.Dataset+":mountpoint", boom)
		})
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "reading existing layer mountpoint") {
			t.Errorf("existing mountpoint error = %v", err)
		}
	})
	t.Run("existing mountpoint unusable", func(t *testing.T) {
		_, err := rebuild(t, func(h *engineHarness, layer jail.Layer) {
			h.zfs.setProperty(layer.Dataset, "mountpoint", "none")
		})
		if err == nil || !strings.Contains(err.Error(), "existing layer") {
			t.Errorf("unusable existing mountpoint error = %v", err)
		}
	})
	t.Run("compare error", func(t *testing.T) {
		_, err := rebuild(t, func(h *engineHarness, _ jail.Layer) {
			h.engine.compareTrees = func(context.Context, string, string) (bool, error) {
				return false, boom
			}
		})
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "comparing rebuilt layer") {
			t.Errorf("compare error = %v", err)
		}
	})
	t.Run("discard working clone error", func(t *testing.T) {
		h, err := rebuild(t, func(h *engineHarness, _ jail.Layer) {
			h.publisher.destroyErr = boom
		})
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "discarding rebuilt layer") {
			t.Errorf("discard error = %v", err)
		}
		if len(h.publisher.destroyCalls) == 0 {
			t.Error("discard error did not attempt cleanup")
		}
	})
	t.Run("layer dataset error", func(t *testing.T) {
		h := newEngineHarness(t)
		session := h.directSession(plannedBuild{})
		if err := session.publishNew(0, PlannedLayer{Identity: "bad"}); err == nil ||
			!strings.Contains(err.Error(), "layer identity") {
			t.Errorf("layer dataset error = %v", err)
		}
	})
}

func TestPublishFailureOwnershipCleanup(t *testing.T) {
	boom := errors.New("publish")
	working := "zroot/harry/build/a1b2c3d4e5"
	t.Run("rename failure leaves destination untouched", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		h.publisher.onPublish = nil
		h.publisher.publishNotRenamed = true
		h.publisher.publishErr = boom
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "publishing layer") {
			t.Fatalf("rename failure error = %v", err)
		}
		if len(h.publisher.destroyCalls) != 1 || h.publisher.destroyCalls[0] != working {
			t.Errorf("cleanup destroyed %v, want only working clone %s", h.publisher.destroyCalls, working)
		}
	})
	t.Run("property failure cleans renamed layer", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		h.publisher.publishErr = boom
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "publishing layer") {
			t.Fatalf("property failure error = %v", err)
		}
		cleanedLayer := false
		for _, call := range h.publisher.destroyCalls {
			if strings.HasPrefix(call, "zroot/harry/layers/") {
				cleanedLayer = true
			}
		}
		if !cleanedLayer {
			t.Errorf("cleanup did not destroy renamed layer; calls=%v", h.publisher.destroyCalls)
		}
	})
}

func TestRUNResolverConfigurationBranches(t *testing.T) {
	t.Run("missing host resolver", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		h.engine.resolverPath = filepath.Join(t.TempDir(), "missing")
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("Build error: %v", err)
		}
		if len(h.jails.specs) != 1 || h.jails.specs[0].ResolverConfig != nil {
			t.Errorf("jail specs = %+v, want nil resolver config", h.jails.specs)
		}
	})
	t.Run("host resolver read error", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "run-echo.jailfile")
		h.engine.resolverPath = t.TempDir()
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err == nil ||
			!strings.Contains(err.Error(), "reading host resolver configuration") {
			t.Fatalf("Build error = %v, want resolver read error", err)
		}
	})
}

func TestApplyVolumeInstructionCreatesDirectories(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	root := t.TempDir()
	err := session.applyInstruction(
		jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/data/nested"}},
		jail.ImageConfig{},
		root,
	)
	info, statErr := os.Stat(filepath.Join(root, "data", "nested"))
	if err != nil || statErr != nil || !info.IsDir() {
		t.Fatalf("VOLUME apply err=%v stat=%v", err, statErr)
	}
	if err := session.applyInstruction(jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data"}},
		jail.ImageConfig{}, ""); err == nil {
		t.Fatal("VOLUME with empty root returned no error")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	err = session.applyInstruction(
		jailfile.Instruction{Kind: "VOLUME", Args: []string{"/link"}},
		jail.ImageConfig{},
		root,
	)
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("VOLUME symlink error = %v", err)
	}
}
