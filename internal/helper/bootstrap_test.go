package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
)

type bootstrapTestRunner struct {
	runner.CommandRunner
	run   func(string, []string) (runner.Result, error)
	calls []runner.Call
}

func (r *bootstrapTestRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	r.calls = append(r.calls, runner.Call{Name: name, Args: append([]string(nil), args...)})
	return r.run(name, args)
}

type bootstrapDatasets struct {
	exists                  bool
	created                 bool
	existsErr, ensureErr    error
	destroyErr              error
	ensured, destroyedNames []string
}

func (d *bootstrapDatasets) Exists(context.Context, string) (bool, error) {
	return d.exists, d.existsErr
}
func (d *bootstrapDatasets) EnsureDataset(_ context.Context, name string) (bool, error) {
	if d.ensureErr != nil {
		return false, d.ensureErr
	}
	d.ensured = append(d.ensured, name)
	if d.created {
		d.exists = true
	}
	return d.created, nil
}
func (d *bootstrapDatasets) Destroy(_ context.Context, name string, _ bool) error {
	d.destroyedNames = append(d.destroyedNames, name)
	return d.destroyErr
}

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
	runner       *bootstrapTestRunner
	datasets     *bootstrapDatasets
	groupExists  bool
	running      bool
	dir          string
	policyPath   string
	policyDir    string
	rcPath       string
	rcConfPath   string
	rcDir        string
	rcConfDir    string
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
	f := &bootstrapFixture{
		confirmer: confirmer, datasets: &bootstrapDatasets{created: true}, groupExists: true,
		dir: dir, stateDir: stateDir, runDir: runDir, jailDir: filepath.Join(runDir, "jails"),
		templateText: text,
	}
	f.runner = &bootstrapTestRunner{run: func(name string, args []string) (runner.Result, error) {
		if name == DefaultServiceCommand && len(args) > 1 {
			switch args[1] {
			case "status":
				if !f.running {
					return runner.Result{ExitCode: 1}, nil
				}
			case "start", "restart":
				f.running = true
			case "stop":
				f.running = false
			}
		}
		if name == DefaultPWCommand && len(args) > 0 {
			if args[0] == "groupadd" {
				f.groupExists = true
			}
			if args[0] == "groupdel" {
				f.groupExists = false
			}
		}
		return runner.Result{}, nil
	}}
	service := NewBootstrap(f.runner, f.datasets, confirmer, func() bool { return true })
	service.policyPath = filepath.Join(dir, "etc", "harry", "potter.yaml")
	service.rcPath = filepath.Join(dir, "etc", "rc.d", "potter")
	service.rcConfPath = filepath.Join(dir, "etc", "rc.conf.d", "potter")
	service.binaryPath = "/usr/local/bin/harry"
	service.policyTemplate = []byte(text)
	service.lookupGroup = func(name string) (uint32, error) {
		if name == "harry" && f.groupExists {
			return 4500, nil
		}
		return 0, errors.New("unknown group")
	}
	service.lookupUser = func(string) (uint32, error) { return 0, errors.New("unknown user") }
	service.ownerUID = func(os.FileInfo) (uint32, bool) { return 0, true }
	f.service, f.policyPath, f.policyDir = service, service.policyPath, filepath.Dir(service.policyPath)
	f.rcPath, f.rcDir = service.rcPath, filepath.Dir(service.rcPath)
	f.rcConfPath, f.rcConfDir = service.rcConfPath, filepath.Dir(service.rcConfPath)
	return f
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
	for _, want := range []string{
		"create policy " + f.policyPath, "create directory " + f.policyDir,
		"create rc.d script " + f.rcPath, "create rc.conf enable flag " + f.rcConfPath,
		"create managed dataset zroot/harry", "start potter service",
	} {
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
	rc, err := os.ReadFile(f.rcPath)
	if err != nil || !strings.Contains(string(rc), "/usr/local/bin/harry helper serve --config "+f.policyPath) ||
		!strings.Contains(string(rc), "# PROVIDE: potter") ||
		!strings.Contains(string(rc), "# REQUIRE: NETWORKING") {
		t.Fatalf("rc script = %q, %v", rc, err)
	}
	if strings.Index(string(rc), `pidfile="`) > strings.Index(string(rc), `command_args="`) {
		t.Fatalf("rc script expands pidfile after command_args: %q", rc)
	}
	conf, err := os.ReadFile(f.rcConfPath)
	if err != nil || string(conf) != "potter_enable=\"YES\"\n" {
		t.Fatalf("rc.conf = %q, %v", conf, err)
	}
	if len(f.datasets.ensured) != 1 || !f.running {
		t.Fatalf("ensured=%v running=%v", f.datasets.ensured, f.running)
	}
	for path, mode := range map[string]os.FileMode{
		f.policyPath: 0o600, f.rcPath: 0o755, f.rcConfPath: 0o644,
		f.policyDir: 0o700, f.rcDir: 0o755, f.rcConfDir: 0o755,
		f.stateDir: 0o700, f.runDir: 0o755, f.jailDir: 0o700,
	} {
		requireMode(t, path, mode)
	}
	report, err = f.service.Setup(context.Background(), BootstrapOptions{Yes: true})
	if err != nil || len(report.Changes) != 0 || len(f.datasets.ensured) != 1 {
		t.Fatalf("idempotent setup changes=%v ensured=%v err=%v", report.Changes, f.datasets.ensured, err)
	}
	if !strings.Contains(strings.Join(report.Checks, "\n"), "policy: "+f.policyPath) {
		t.Fatalf("idempotent checks = %v", report.Checks)
	}
}

func TestBootstrapRepairsExistingPolicyAndDirectories(t *testing.T) {
	f := newBootstrapFixture(t)
	for path, mode := range map[string]os.FileMode{
		f.policyDir: 0o755, f.stateDir: 0o755, f.runDir: 0o700, f.jailDir: 0o755,
		f.rcDir: 0o700, f.rcConfDir: 0o700,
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
	if err := os.WriteFile(f.rcPath, []byte("old rc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.rcConfPath, []byte("old conf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.running = true
	report, err := f.service.Setup(context.Background(), BootstrapOptions{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Changes, "\n")
	for _, want := range []string{
		"repair policy permissions", "repair directory permissions",
		"update rc.d script", "update rc.conf enable flag",
	} {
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
		f.runDir: 0o755, f.jailDir: 0o700, f.rcDir: 0o755, f.rcConfDir: 0o755,
		f.rcPath: 0o755, f.rcConfPath: 0o644,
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
		"binary resolve": func(_ *testing.T, f *bootstrapFixture) {
			f.service.binaryPath = ""
			f.service.executable = func() (string, error) { return "", errors.New("no binary") }
		},
		"binary unsafe": func(_ *testing.T, f *bootstrapFixture) { f.service.binaryPath = "relative/harry" },
		"rc path":       func(_ *testing.T, f *bootstrapFixture) { f.service.rcPath = "relative" },
		"conf path":     func(_ *testing.T, f *bootstrapFixture) { f.service.rcConfPath = "relative" },
		"rc stat": func(_ *testing.T, f *bootstrapFixture) {
			old := f.service.statPath
			f.service.statPath = func(path string) (os.FileInfo, error) {
				if path == f.rcPath {
					return nil, errors.New("stat rc")
				}
				return old(path)
			}
		},
		"rc directory": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.rcPath, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"rc owner": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.rcDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.rcPath, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.service.ownerUID = func(info os.FileInfo) (uint32, bool) {
				if info.Name() == "potter" {
					return 1, true
				}
				return 0, true
			}
		},
		"rc read": func(t *testing.T, f *bootstrapFixture) {
			if err := os.MkdirAll(f.rcDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.rcPath, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.service.readFile = func(string) ([]byte, error) { return nil, errors.New("read file") }
		},
		"dataset exists": func(_ *testing.T, f *bootstrapFixture) { f.datasets.existsErr = errors.New("list") },
		"service status": func(_ *testing.T, f *bootstrapFixture) {
			f.runner.run = func(string, []string) (runner.Result, error) {
				return runner.Result{}, errors.New("status")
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

func TestBootstrapGroupServiceAndBinaryBranches(t *testing.T) {
	ctx := context.Background()
	f := newBootstrapFixture(t)
	f.service.runner = nil
	if _, err := f.service.Setup(ctx, BootstrapOptions{}); err == nil {
		t.Fatal("nil runner accepted")
	}
	f = newBootstrapFixture(t)
	f.service.datasets = nil
	if _, err := f.service.Setup(ctx, BootstrapOptions{Yes: true}); err == nil {
		t.Fatal("nil datasets accepted")
	}
	f = newBootstrapFixture(t)
	f.groupExists = false
	report, err := f.service.Setup(ctx, BootstrapOptions{Yes: true})
	if err != nil || !strings.Contains(strings.Join(report.Changes, "\n"), "create group harry") || !f.groupExists {
		t.Fatalf("group create = %v changes=%v group=%v", err, report.Changes, f.groupExists)
	}
	undo, err := f.service.groupCreateAction().apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil || f.groupExists {
		t.Fatalf("group undo = %v group=%v", err, f.groupExists)
	}
	f.runner.run = func(name string, args []string) (runner.Result, error) {
		if name == DefaultPWCommand {
			return runner.Result{ExitCode: 1}, errors.New("pw failed")
		}
		return runner.Result{}, nil
	}
	if _, err := f.service.groupCreateAction().apply(ctx); err == nil {
		t.Fatal("groupadd error ignored")
	}
	f.runner.run = func(string, []string) (runner.Result, error) { return runner.Result{}, nil }
	undo, err = f.service.groupCreateAction().apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.runner.run = func(string, []string) (runner.Result, error) {
		return runner.Result{ExitCode: 1, Stderr: []byte("groupdel failed")}, nil
	}
	if err := undo(); err == nil {
		t.Fatal("groupdel error ignored")
	}
	f.runner.run = func(string, []string) (runner.Result, error) { return runner.Result{}, errors.New("service failed") }
	if _, err := f.service.serviceAction("start").apply(ctx); err == nil {
		t.Fatal("service error ignored")
	}
	b := newBootstrapFixture(t)
	b.runner.run = func(string, []string) (runner.Result, error) { return runner.Result{ExitCode: 1}, nil }
	if err := b.service.runCommand(ctx, "/bin/run", "arg"); err == nil ||
		!strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("empty exit message = %v", err)
	}
	for _, response := range []runner.Result{
		{ExitCode: 1, Stderr: []byte("stderr msg\n")},
		{ExitCode: 1, Stdout: []byte("stdout msg\n")},
	} {
		b.runner.run = func(string, []string) (runner.Result, error) { return response, nil }
		if err := b.service.runCommand(ctx, "/bin/run", "arg"); err == nil {
			t.Fatal("runCommand accepted failure")
		}
	}
	b.runner.run = func(string, []string) (runner.Result, error) { return runner.Result{}, errors.New("exec boom") }
	if err := b.service.runCommand(ctx, "/bin/run", "arg"); err == nil {
		t.Fatal("runCommand accepted exec error")
	}
	b = newBootstrapFixture(t)
	b.service.binaryPath = ""
	b.service.executable = func() (string, error) { return "/opt/harry/bin/harry", nil }
	if report, err := b.service.Setup(ctx, BootstrapOptions{DryRun: true}); err != nil ||
		!strings.Contains(strings.Join(report.Changes, "\n"), "create rc.d script") {
		t.Fatalf("resolved binary setup = %v, %v", report, err)
	}
}

func TestBootstrapDatasetAndChmodBranches(t *testing.T) {
	ctx := context.Background()
	f := newBootstrapFixture(t)
	f.datasets.created = false
	if undo, err := f.service.datasetAction("zroot/x").apply(ctx); err != nil || undo != nil {
		t.Fatalf("not created = %t, %v", undo != nil, err)
	}
	f.datasets.ensureErr = errors.New("ensure")
	if _, err := f.service.datasetAction("zroot/x").apply(ctx); err == nil {
		t.Fatal("ensure error ignored")
	}
	f.datasets.ensureErr = nil
	f.datasets.created = true
	undo, err := f.service.datasetAction("zroot/x").apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	undo, err = f.service.datasetAction("zroot/x").apply(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.datasets.destroyErr = errors.New("destroy")
	if err := undo(); err == nil {
		t.Fatal("destroy error ignored")
	}
	path := filepath.Join(f.dir, "script")
	if err := os.WriteFile(path, []byte("same"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := BootstrapReport{}
	actions, err := f.service.planFile(&report, path, []byte("same"), 0o755, "script")
	if err != nil || len(actions) != 1 ||
		!strings.Contains(strings.Join(report.Changes, "\n"), "repair script permissions") {
		t.Fatalf("planFile chmod = %v %v", report, err)
	}
}
