package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type bootstrapConfirmer struct {
	terminal bool
	answer   bool
	err      error
	calls    int
	cancel   context.CancelFunc
	checks   []string
	changes  []string
	warnings []string
}

func (c *bootstrapConfirmer) IsTerminal() bool { return c.terminal }
func (c *bootstrapConfirmer) Confirm(
	_ context.Context, checks, changes, warnings []string,
) (bool, error) {
	c.calls++
	c.checks, c.changes, c.warnings = checks, changes, warnings
	if c.cancel != nil {
		c.cancel()
	}
	return c.answer, c.err
}

type bootstrapFixture struct {
	service      *Bootstrap
	confirmer    *bootstrapConfirmer
	dir          string
	policyPath   string
	policyDir    string
	stateDir     string
	runDir       string
	jailDir      string
	templateText string
}

func newBootstrapFixture(t *testing.T) *bootstrapFixture {
	t.Helper()
	dir := t.TempDir()
	runDir := filepath.Join(dir, "run", "harry")
	stateDir := filepath.Join(dir, "db", "potter")
	text := strings.ReplaceAll(string(DefaultPolicyTemplate()), "/var/run/harry", runDir)
	text = strings.ReplaceAll(text, "/var/db/potter", stateDir)
	confirmer := &bootstrapConfirmer{terminal: true, answer: true}
	service := NewBootstrap(confirmer, func() bool { return true })
	service.policyPath = filepath.Join(dir, "etc", "harry", "potter.yaml")
	service.policyTemplate = []byte(text)
	service.lookupGroup = func(name string) (uint32, error) {
		if name == "harry" {
			return 4500, nil
		}
		return 0, errors.New("unknown group")
	}
	service.lookupUser = func(name string) (uint32, error) { return 0, errors.New("unknown user") }
	service.ownerUID = func(os.FileInfo) (uint32, bool) { return 0, true }
	return &bootstrapFixture{
		service: service, confirmer: confirmer, dir: dir, policyPath: service.policyPath,
		policyDir: filepath.Dir(service.policyPath), stateDir: stateDir, runDir: runDir,
		jailDir: filepath.Join(runDir, "jails"), templateText: text,
	}
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %04o, want %04o", path, got, want)
	}
}

func TestBootstrapDryRunApplyAndIdempotence(t *testing.T) {
	f := newBootstrapFixture(t)
	f.service.confirmer = nil
	report, err := f.service.Setup(context.Background(), BootstrapOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Changes, "\n")
	for _, want := range []string{"create policy " + f.policyPath, "create directory " + f.policyDir} {
		if !strings.Contains(joined, want) {
			t.Errorf("dry-run changes missing %q:\n%s", want, joined)
		}
	}
	if _, err := os.Stat(f.policyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote policy: %v", err)
	}
	if _, err := f.service.Setup(context.Background(), BootstrapOptions{Yes: true}); err != nil {
		t.Fatalf("Setup(apply) = %v", err)
	}
	policy, err := os.ReadFile(f.policyPath)
	if err != nil || string(policy) != f.templateText {
		t.Fatalf("policy = %q, %v", policy, err)
	}
	requireMode(t, f.policyPath, 0o600)
	for path, mode := range map[string]os.FileMode{
		f.policyDir: 0o700, f.stateDir: 0o700, f.runDir: 0o755, f.jailDir: 0o700,
	} {
		requireMode(t, path, mode)
	}
	report, err = f.service.Setup(context.Background(), BootstrapOptions{Yes: true})
	if err != nil || len(report.Changes) != 0 {
		t.Fatalf("idempotent setup changes=%v err=%v", report.Changes, err)
	}
	if !strings.Contains(strings.Join(report.Checks, "\n"), "policy: "+f.policyPath) {
		t.Fatalf("idempotent checks = %v", report.Checks)
	}
}

func TestBootstrapRepairsExistingPolicyAndDirectories(t *testing.T) {
	f := newBootstrapFixture(t)
	for path, mode := range map[string]os.FileMode{
		f.policyDir: 0o755, f.stateDir: 0o755, f.runDir: 0o700, f.jailDir: 0o755,
	} {
		if err := os.MkdirAll(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	custom := "# custom policy\n" + f.templateText
	if err := os.WriteFile(f.policyPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := f.service.Setup(context.Background(), BootstrapOptions{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Changes, "\n")
	for _, want := range []string{"repair policy permissions", "repair directory permissions"} {
		if !strings.Contains(joined, want) {
			t.Errorf("repair changes missing %q:\n%s", want, joined)
		}
	}
	policy, _ := os.ReadFile(f.policyPath)
	if string(policy) != custom {
		t.Fatalf("existing policy overwritten: %q", policy)
	}
	for path, mode := range map[string]os.FileMode{
		f.policyPath: 0o600, f.policyDir: 0o700, f.stateDir: 0o700,
		f.runDir: 0o755, f.jailDir: 0o700,
	} {
		requireMode(t, path, mode)
	}
}

func TestBootstrapConfirmationAndValidation(t *testing.T) {
	ctx := context.Background()
	f := newBootstrapFixture(t)
	f.service.isRoot = func() bool { return false }
	if _, err := f.service.Setup(ctx, BootstrapOptions{}); !errors.Is(err, ErrBootstrapRoot) {
		t.Fatalf("non-root = %v", err)
	}
	f = newBootstrapFixture(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.service.Setup(canceled, BootstrapOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled setup = %v", err)
	}
	for name, mutate := range map[string]func(*bootstrapFixture){
		"nil confirmer": func(f *bootstrapFixture) { f.service.confirmer = nil },
		"non-terminal":  func(f *bootstrapFixture) { f.confirmer.terminal = false },
	} {
		t.Run(name, func(t *testing.T) {
			f := newBootstrapFixture(t)
			mutate(f)
			if _, err := f.service.Setup(ctx, BootstrapOptions{}); !errors.Is(err, ErrBootstrapConfirmationRequired) {
				t.Fatalf("confirmation error = %v", err)
			}
		})
	}
	f = newBootstrapFixture(t)
	f.confirmer.answer = false
	if _, err := f.service.Setup(ctx, BootstrapOptions{}); !errors.Is(err, ErrBootstrapDeclined) {
		t.Fatalf("declined = %v", err)
	}
	f = newBootstrapFixture(t)
	f.confirmer.err = errors.New("prompt failed")
	if _, err := f.service.Setup(ctx, BootstrapOptions{}); err == nil ||
		!strings.Contains(err.Error(), "prompt failed") {
		t.Fatalf("confirmation error = %v", err)
	}
	f = newBootstrapFixture(t)
	interactive, cancelInteractive := context.WithCancel(ctx)
	f.confirmer.cancel = cancelInteractive
	if _, err := f.service.Setup(interactive, BootstrapOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled after confirm = %v", err)
	}
	f = newBootstrapFixture(t)
	if _, err := f.service.Setup(ctx, BootstrapOptions{}); err != nil {
		t.Fatalf("interactive setup = %v", err)
	}
	if f.confirmer.calls != 1 || len(f.confirmer.changes) == 0 {
		t.Fatalf("confirmer calls=%d changes=%v", f.confirmer.calls, f.confirmer.changes)
	}
}

func TestBootstrapPlanningErrors(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *bootstrapFixture){
		"policy path": func(_ *testing.T, f *bootstrapFixture) { f.service.policyPath = "relative" },
		"policy stat": func(_ *testing.T, f *bootstrapFixture) {
			old := f.service.statPath
			f.service.statPath = func(path string) (os.FileInfo, error) {
				if path == f.policyPath {
					return nil, errors.New("stat policy")
				}
				return old(path)
			}
		},
		"policy directory": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.policyPath, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"policy owner": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.policyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.policyPath, []byte(f.templateText), 0o600); err != nil {
				t.Fatal(err)
			}
			f.service.ownerUID = func(os.FileInfo) (uint32, bool) { return 1, true }
		},
		"policy read": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.policyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.policyPath, []byte(f.templateText), 0o600); err != nil {
				t.Fatal(err)
			}
			f.service.readFile = func(string) ([]byte, error) { return nil, errors.New("read policy") }
		},
		"policy invalid": func(_ *testing.T, f *bootstrapFixture) {
			f.service.policyTemplate = []byte("version: [")
		},
		"directory file": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.runDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.jailDir, []byte("file"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"directory owner": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			f.service.ownerUID = func(info os.FileInfo) (uint32, bool) {
				if info.Name() == "potter" {
					return 1, true
				}
				return 0, true
			}
		},
		"directory stat": func(_ *testing.T, f *bootstrapFixture) {
			old := f.service.statPath
			f.service.statPath = func(path string) (os.FileInfo, error) {
				if path == f.stateDir {
					return nil, errors.New("stat dir")
				}
				return old(path)
			}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newBootstrapFixture(t)
			mutate(t, f)
			if _, err := f.service.Setup(ctx, BootstrapOptions{DryRun: true}); err == nil {
				t.Fatal("Setup accepted invalid setup")
			}
		})
	}
}

func TestBootstrapDefaultWriteAndActionErrors(t *testing.T) {
	f := newBootstrapFixture(t)
	ctx := context.Background()
	if err := f.service.writeFile(filepath.Join(f.dir, "missing", "file"), []byte("x"), 0o600); err == nil {
		t.Fatal("writeFile accepted missing parent")
	}
	oldChmod, oldWrite, oldMkdir, oldRemove := f.service.chmod, f.service.writeFile, f.service.mkdirAll, f.service.remove
	f.service.chmod = func(string, os.FileMode) error { return errors.New("chmod") }
	if err := f.service.writeFile(filepath.Join(f.dir, "written"), []byte("x"), 0o600); err == nil {
		t.Fatal("writeFile ignored chmod failure")
	}
	f.service.chmod = oldChmod
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for _, action := range []bootstrapAction{
		f.service.writeAction("x", nil, 0o600, false, nil, 0),
		f.service.chmodAction("x", 0o600, 0o644),
		f.service.mkdirAction("x", 0o700),
	} {
		if _, err := action.apply(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled action = %v", err)
		}
	}
	badApply := newBootstrapFixture(t)
	badApply.service.writeFile = func(string, []byte, os.FileMode) error { return errors.New("apply write") }
	if _, err := badApply.service.Setup(context.Background(), BootstrapOptions{Yes: true}); err == nil {
		t.Fatal("Setup ignored apply failure")
	}
	file := filepath.Join(f.dir, "action-file")
	undo, err := f.service.writeAction(file, []byte("new"), 0o600, true, []byte("old"), 0o644).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.writeFile = func(string, []byte, os.FileMode) error { return errors.New("restore") }
	if err := undo(); err == nil {
		t.Fatal("write undo ignored restore error")
	}
	f.service.writeFile = func(string, []byte, os.FileMode) error { return errors.New("write") }
	if _, err := f.service.writeAction(file, []byte("x"), 0o600, false, nil, 0).apply(ctx); err == nil {
		t.Fatal("writeAction ignored error")
	}
	f.service.writeFile = oldWrite
	f.service.writeFile = oldWrite
	undo, err = f.service.writeAction(file, []byte("new"), 0o600, true, []byte("old"), 0o644).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "old" {
		t.Fatalf("write restore = %q", data)
	}
	undo, err = f.service.writeAction(file, []byte("new"), 0o600, false, nil, 0).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	undo, err = f.service.writeAction(file, []byte("new"), 0o600, false, nil, 0).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.remove = func(string) error { return errors.New("remove") }
	if err := undo(); err == nil {
		t.Fatal("write undo ignored remove error")
	}
	f.service.remove = oldRemove
	dirPath := filepath.Join(f.dir, "action-dir")
	undo, err = f.service.mkdirAction(dirPath, 0o700).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	undo, err = f.service.mkdirAction(dirPath, 0o700).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.remove = func(string) error { return errors.New("remove") }
	if err := undo(); err == nil {
		t.Fatal("mkdir undo ignored remove error")
	}
	f.service.remove = oldRemove
	f.service.mkdirAll = func(string, os.FileMode) error { return errors.New("mkdir") }
	if _, err := f.service.mkdirAction(dirPath, 0o700).apply(ctx); err == nil {
		t.Fatal("mkdirAction ignored error")
	}
	f.service.mkdirAll = oldMkdir
	if err := os.RemoveAll(dirPath); err != nil {
		t.Fatal(err)
	}
	f.service.chmod = func(string, os.FileMode) error { return errors.New("chmod") }
	if _, err := f.service.chmodAction(file, 0o600, 0o644).apply(ctx); err == nil {
		t.Fatal("chmodAction ignored error")
	}
	f.service.chmod = oldChmod
	undo, err = f.service.chmodAction(file, 0o600, 0o644).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	undo, err = f.service.chmodAction(file, 0o600, 0o644).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.chmod = func(string, os.FileMode) error { return errors.New("undo chmod") }
	if err := undo(); err == nil {
		t.Fatal("chmod undo ignored restore error")
	}
	f.service.chmod = oldChmod
	dir := filepath.Join(f.dir, "mode-dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.service.chmod = func(path string, mode os.FileMode) error {
		if path == dir {
			return errors.New("chmod dir")
		}
		return oldChmod(path, mode)
	}
	if _, err := f.service.mkdirAction(dir, 0o700).apply(ctx); err == nil {
		t.Fatal("mkdirAction ignored chmod error")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mkdirAction did not clean up: %v", err)
	}
	f.service.chmod = oldChmod
	undo, err = f.service.writeAction(file, []byte("new"), 0o600, false, nil, 0).apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.service.remove = func(string) error { return errors.New("remove undo") }
	if err := undo(); err == nil {
		t.Fatal("write undo ignored remove error")
	}
	f.service.remove = oldRemove
	if err := applyBootstrapActions(ctx, []bootstrapAction{
		{apply: func(context.Context) (func() error, error) {
			return func() error { return errors.New("undo boom") }, nil
		}},
		{apply: func(context.Context) (func() error, error) { return nil, errors.New("apply boom") }},
	}); err == nil || !strings.Contains(err.Error(), "undo boom") || !strings.Contains(err.Error(), "apply boom") {
		t.Fatalf("apply rollback error = %v", err)
	}
}
