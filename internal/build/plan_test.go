package build

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestNormalizeBuildTagAndContextValidation(t *testing.T) {
	cases := []struct {
		raw, repo, tag string
		errPart        string
	}{
		{raw: "", errPart: "required"},
		{raw: "demo@sha256:abc", errPart: "repository:tag"},
		{raw: "Bad Tag", errPart: "invalid build tag"},
		{raw: "demo", repo: "demo", tag: "latest"},
		{raw: "demo:V1", repo: "demo", tag: "V1"},
		{raw: "team/app", repo: "team/app", tag: "latest"},
	}
	for _, testCase := range cases {
		t.Run(testCase.raw, func(t *testing.T) {
			repo, tag, err := normalizeBuildTag(testCase.raw)
			if testCase.errPart != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.errPart) {
					t.Fatalf("normalizeBuildTag error = %v, want %q", err, testCase.errPart)
				}
				return
			}
			if err != nil || repo != testCase.repo || tag != testCase.tag {
				t.Fatalf("normalizeBuildTag = %q, %q, %v", repo, tag, err)
			}
		})
	}
	for _, value := range []string{"-", "https://example.com/ctx", "git@example.com:ctx"} {
		if err := validateContextDir(value); err == nil {
			t.Errorf("validateContextDir(%q) returned no error", value)
		}
	}
	if err := validateContextDir("."); err != nil {
		t.Errorf("validateContextDir(.) = %v", err)
	}
}

func TestBuildDirectorySeams(t *testing.T) {
	boom := errors.New("read")
	directory := buildDirectory{
		readDir: func(string) ([]os.DirEntry, error) {
			return []os.DirEntry{fakeDirEntry{name: "Jailfile"}, fakeDirEntry{name: "sub", dir: true}}, nil
		},
		readFile: func(string) ([]byte, error) { return []byte("data"), nil },
	}
	entries, err := directory.ReadDir("ctx")
	if err != nil || len(entries) != 2 || entries[1].IsDir == false {
		t.Fatalf("ReadDir = %+v, %v", entries, err)
	}
	if data, err := directory.ReadFile("ctx/Jailfile"); err != nil || string(data) != "data" {
		t.Fatalf("ReadFile = %q, %v", data, err)
	}
	directory.readDir = func(string) ([]os.DirEntry, error) { return nil, boom }
	if _, err := directory.ReadDir("ctx"); !errors.Is(err, boom) {
		t.Errorf("ReadDir error = %v", err)
	}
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

func TestEnginePlanErrorBranches(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	setup := func(t *testing.T, fixture string) *engineHarness {
		h := newEngineHarness(t)
		if fixture != "" {
			h.useFixture(t, fixture)
		}
		return h
	}
	cases := []struct {
		name    string
		content string
		engine  func(*Engine)
		store   func(*fakeEngineStore)
		errPart string
	}{
		{name: "getwd", content: "basic.jailfile",
			engine: func(e *Engine) { e.getwd = func() (string, error) { return "", boom } }, errPart: "resolving working directory"},
		{name: "discover", content: "basic.jailfile",
			engine: func(e *Engine) { e.readDir = func(string) ([]os.DirEntry, error) { return nil, boom } }, errPart: "boom"},
		{name: "source read", content: "basic.jailfile",
			engine: func(e *Engine) { e.readFile = func(string) ([]byte, error) { return nil, boom } }, errPart: "reading build file"},
		{name: "parse", content: "invalid.jailfile", errPart: "unknown instruction"},
		{name: "load images", content: "basic.jailfile",
			store: func(s *fakeEngineStore) { s.onLoadImages = func() error { return boom } }, errPart: "loading images"},
		{name: "lookup base", content: "missing-base.jailfile", errPart: "resolving FROM"},
		{name: "context reader", content: "basic.jailfile",
			engine: func(e *Engine) {
				e.newContextReader = func(string, jailfile.Mode) (ContextReader, error) { return nil, boom }
			}, errPart: "opening build context"},
		{name: "step digest", content: "copy-missing.jailfile", errPart: "line 2 COPY"},
		{name: "step compose", content: "env-two.jailfile",
			store: func(s *fakeEngineStore) {
				s.loadImagesResult = &state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
					Images: []jail.Image{invalidBaseImage()}}
			}, errPart: "composing image metadata"},
		{name: "final compose", content: "only-from.jailfile",
			store: func(s *fakeEngineStore) {
				s.loadImagesResult = &state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
					Images: []jail.Image{invalidBaseImage()}}
			}, errPart: "composing image metadata"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			h := setup(t, testCase.content)
			if testCase.engine != nil {
				testCase.engine(h.engine)
			}
			if testCase.store != nil {
				testCase.store(h.store)
			}
			_, err := h.engine.plan(ctx, h.options("demo:latest"))
			if err == nil || !strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("plan error = %v, want %q", err, testCase.errPart)
			}
		})
	}

	oldPlanLayers := planLayers
	t.Cleanup(func() { planLayers = oldPlanLayers })
	planLayers = func(string, jailfile.Mode, []StepInput) ([]PlannedLayer, error) {
		return nil, boom
	}
	h := setup(t, "basic.jailfile")
	if _, err := h.engine.plan(ctx, h.options("demo:latest")); !errors.Is(err, boom) {
		t.Errorf("planLayers error = %v", err)
	}
	planLayers = oldPlanLayers

	h = setup(t, "basic.jailfile")
	h.engine.archiveHandler = nil
	if _, err := h.engine.plan(ctx, h.options("demo:latest")); err != nil {
		t.Errorf("nil archive handler plan error = %v", err)
	}

	h = setup(t, "basic.jailfile")
	if _, err := h.engine.plan(ctx, h.options("demo:latest")); err != nil {
		t.Errorf("baseline plan error = %v", err)
	}
	h.engine.getwd = func() (string, error) { return h.contextDir, nil }
	if _, err := h.engine.plan(ctx, Options{ContextDir: h.contextDir, Tag: "demo:latest",
		FilePath: "Jailfile", FileSet: true, DatasetRoot: "zroot/azkaban", DataDir: h.dataDir}); err != nil {
		t.Errorf("explicit file plan error = %v", err)
	}
}

func invalidBaseImage() jail.Image {
	digest := "sha256:" + strings.Repeat("a", 64)
	return jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + digest, Repository: "freebsd", Tag: "14.5-RELEASE",
		Digest: digest, Kind: jail.ImagePulled, Dataset: "zroot/azkaban/potions/base",
		Snapshot: "base", EncodingVersion: 1, CreatedAt: engineFixedTime,
		Config: jail.ImageConfig{Env: map[string]string{"1BAD": "x"}},
	}
}

func TestBuildValidationBaseImageBranches(t *testing.T) {
	ctx := context.Background()
	for _, testCase := range []struct {
		name    string
		base    jail.Image
		errPart string
	}{
		{name: "missing dataset and snapshot", base: func() jail.Image {
			b := invalidBaseImage()
			b.Config = jail.ImageConfig{}
			b.Dataset, b.Snapshot = "", ""
			return b
		}(), errPart: "no dataset or snapshot"},
		{name: "missing digest", base: func() jail.Image {
			b := invalidBaseImage()
			b.Config = jail.ImageConfig{}
			b.Digest = ""
			return b
		}(), errPart: "no digest"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			h.useFixture(t, "basic.jailfile")
			h.store.loadImagesResult = &state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion, Images: []jail.Image{testCase.base}}
			if _, err := h.engine.plan(ctx, h.options("demo:latest")); err == nil ||
				!strings.Contains(err.Error(), testCase.errPart) {
				t.Fatalf("plan error = %v, want %q", err, testCase.errPart)
			}
		})
	}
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

func TestStepContentDigestBranches(t *testing.T) {
	ctx := context.Background()
	profile := jailfile.ProfileFor(jailfile.ModeBSD)
	boom := errors.New("boom")
	handler := &fakeArchiveHandler{}
	reader := &fakeContextReader{
		bySource: map[string][]ContextEntry{
			"app": {fileEntry("app", "data", 0o644)},
		},
		data: map[string]string{"app": "data"},
	}
	if digest, err := stepContentDigest(ctx, reader, handler,
		jailfile.Instruction{Kind: "RUN", Command: "echo"}, jailfile.ModeBSD, profile); err != nil || digest != "" {
		t.Errorf("non-copy digest = %q, %v", digest, err)
	}
	if digest, err := stepContentDigest(ctx, reader, handler,
		jailfile.Instruction{Kind: "COPY", Skipped: true}, jailfile.ModeBSD, profile); err != nil || digest != "" {
		t.Errorf("skipped copy digest = %q, %v", digest, err)
	}
	if _, err := stepContentDigest(ctx, reader, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"app"}}, jailfile.ModeBSD, profile); err == nil ||
		!strings.Contains(err.Error(), "at least one source") {
		t.Errorf("short args error = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := stepContentDigest(cancelled, reader, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"app", "/out"}}, jailfile.ModeBSD, profile); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v", err)
	}
	reader.err = boom
	if _, err := stepContentDigest(ctx, reader, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"app", "/out"}}, jailfile.ModeBSD, profile); !errors.Is(err, boom) {
		t.Errorf("resolve error = %v", err)
	}
	reader.err = nil
	empty := &fakeContextReader{}
	if digest, err := stepContentDigest(ctx, empty, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"none", "/out"}}, jailfile.ModeBSD, profile); err != nil || digest == "" {
		t.Errorf("empty entries digest = %q, %v", digest, err)
	}
	badNormalize := &fakeContextReader{bySource: map[string][]ContextEntry{
		"../bad": {fileEntry("../bad", "x", 0o644)},
	}}
	if _, err := stepContentDigest(ctx, badNormalize, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"../bad", "/out"}}, jailfile.ModeBSD, profile); err == nil {
		t.Error("BSD normalization error was ignored")
	}
	missingRoot := &fakeContextReader{bySource: map[string][]ContextEntry{
		"app": {fileEntry("other", "x", 0o644)},
	}}
	if _, err := stepContentDigest(ctx, missingRoot, handler,
		jailfile.Instruction{Kind: "COPY", Args: []string{"app", "/out"}}, jailfile.ModeBSD, profile); err == nil ||
		!strings.Contains(err.Error(), "did not resolve") {
		t.Errorf("missing root error = %v", err)
	}

	archiveReader := func() *fakeContextReader {
		return &fakeContextReader{
			bySource: map[string][]ContextEntry{"archive": {fileEntry("archive", "data", 0o644)}},
			data:     map[string]string{"archive": "data"},
		}
	}
	detectFail := &fakeArchiveHandler{detectErr: boom}
	if _, err := stepContentDigest(ctx, archiveReader(), detectFail,
		jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
		jailfile.ProfileFor(jailfile.ModeDocker)); !errors.Is(err, boom) {
		t.Errorf("detect error = %v", err)
	}
	for _, kind := range []ArchiveKind{ArchiveXZ, ArchiveZstd} {
		if _, err := stepContentDigest(ctx, archiveReader(), &fakeArchiveHandler{kind: kind},
			jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
			jailfile.ProfileFor(jailfile.ModeDocker)); err == nil || !strings.Contains(err.Error(), "Phase 6") {
			t.Errorf("unsupported archive error = %v", err)
		}
	}
	readFail := archiveReader()
	opens := 0
	readFail.open = func(entry ContextEntry) (io.ReadCloser, error) {
		opens++
		if opens == 1 {
			return io.NopCloser(strings.NewReader("data")), nil
		}
		return nil, boom
	}
	if _, err := stepContentDigest(ctx, readFail, &fakeArchiveHandler{kind: ArchiveTar},
		jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
		jailfile.ProfileFor(jailfile.ModeDocker)); !errors.Is(err, boom) {
		t.Errorf("archive read error = %v", err)
	}
	if _, err := stepContentDigest(ctx, archiveReader(), &fakeArchiveHandler{kind: ArchiveTar, validateErr: boom},
		jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
		jailfile.ProfileFor(jailfile.ModeDocker)); !errors.Is(err, boom) {
		t.Errorf("archive validate error = %v", err)
	}
	if digest, err := stepContentDigest(ctx, archiveReader(), &fakeArchiveHandler{kind: ArchiveTar},
		jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
		jailfile.ProfileFor(jailfile.ModeDocker)); err != nil || digest == "" {
		t.Errorf("archive success digest = %q, %v", digest, err)
	}
	if digest, err := stepContentDigest(ctx, archiveReader(), &fakeArchiveHandler{kind: ArchiveNone},
		jailfile.Instruction{Kind: "ADD", Args: []string{"archive", "/out"}}, jailfile.ModeDocker,
		jailfile.ProfileFor(jailfile.ModeDocker)); err != nil || digest == "" {
		t.Errorf("plain ADD digest = %q, %v", digest, err)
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
