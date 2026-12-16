package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/network"
)

type pathRecordingPFConf struct {
	path   string
	block  ManagedBlock
	action string
	err    error
}

func (p *pathRecordingPFConf) Plan(path string) (ManagedBlock, string, error) {
	p.path = path
	if p.block.Path == "" {
		p.block.Path = path
		p.block.BackupPath = path + BackupSuffix
	}
	return p.block, p.action, p.err
}
func (p *pathRecordingPFConf) Validate(context.Context, string) error { return nil }
func (p *pathRecordingPFConf) Reload(context.Context, string) error   { return nil }

type pathRecordingDevfs struct {
	path   string
	block  ManagedBlock
	number int
	err    error
}

func (d *pathRecordingDevfs) Plan(path string) (ManagedBlock, int, error) {
	d.path = path
	if d.block.Path == "" {
		d.block.Path = path
		d.block.BackupPath = path + BackupSuffix
	}
	return d.block, d.number, d.err
}
func (d *pathRecordingDevfs) Reload(context.Context) error { return nil }

func TestSetupConfirmationBranches(t *testing.T) {
	ctx := context.Background()

	f := newFixture(t)
	f.options.Yes = false
	f.options.DryRun = true
	f.confirmer.terminal = false
	if _, err := f.setup.Setup(ctx, f.options); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("non-terminal Setup error = %v, want ErrConfirmationRequired", err)
	}
	if f.confirmer.calls != 0 {
		t.Errorf("confirmer calls = %d, want 0", f.confirmer.calls)
	}

	f = newFixture(t)
	f.options.Yes = false
	f.options.DryRun = true
	f.confirmer.err = errors.New("prompt failed")
	if _, err := f.setup.Setup(ctx, f.options); !errors.Is(err, f.confirmer.err) {
		t.Fatalf("confirm error = %v, want prompt failure", err)
	}

	f = newFixture(t)
	f.options.Yes = false
	f.options.DryRun = true
	f.confirmer.confirm = false
	if _, err := f.setup.Setup(ctx, f.options); !errors.Is(err, ErrDeclined) {
		t.Fatalf("declined Setup error = %v, want ErrDeclined", err)
	}
	if f.confirmer.calls != 1 {
		t.Errorf("confirmer calls = %d, want 1", f.confirmer.calls)
	}
	if len(f.confirmer.checks) == 0 || len(f.confirmer.changes) == 0 {
		t.Errorf("confirmer did not receive the plan: %+v", f.confirmer)
	}

	f = newFixture(t)
	f.options.Yes = false
	f.options.DryRun = true
	f.confirmer.confirm = true
	if _, err := f.setup.Setup(ctx, f.options); err != nil {
		t.Fatalf("confirmed dry-run error: %v", err)
	}
	if len(f.datasets.ensured) != 0 || f.loopback.applies != 0 {
		t.Error("confirmed dry-run applied changes")
	}
}

func TestSetupUsesDefaultManagedPaths(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "state")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	devfsBlock := []byte(canonicalDevfs)
	pf := &pathRecordingPFConf{action: ActionUnchanged}
	devfs := &pathRecordingDevfs{block: ManagedBlock{Content: devfsBlock}, number: 10}
	files := &fakeFileWriter{readFn: func(path string) ([]byte, bool, error) {
		if path == DevfsRulesPath {
			return devfsBlock, true, nil
		}
		return nil, false, nil
	}}
	service := &Setup{
		prober:     &stubProber{version: supportedVersion()},
		zfs:        &stubZFS{datasets: []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails", "zroot/azkaban/layers", "zroot/azkaban/build"}},
		loopback:   &stubLoopback{plan: network.Report{}},
		anchor:     &stubAnchor{},
		pfConf:     pf,
		devfsRules: devfs,
		files:      files,
		confirmer:  &stubConfirmer{terminal: true, confirm: true},
		isRoot:     func() bool { return true },
		stat:       os.Stat,
		mkdirAll:   os.MkdirAll,
		chmod:      os.Chmod,
		probeDir:   writable,
	}
	report, err := service.Setup(context.Background(), SetupOptions{
		DatasetRoot: "zroot/azkaban",
		Loopback:    "lo1",
		Subnet:      "10.0.0.0/24",
		DataDir:     dataDir,
		Anchor:      "harry-potter",
		Yes:         true,
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("Setup error: %v", err)
	}
	if pf.path != DefaultPFConfPath {
		t.Errorf("pf path = %q, want %q", pf.path, DefaultPFConfPath)
	}
	if devfs.path != DevfsRulesPath {
		t.Errorf("devfs path = %q, want %q", devfs.path, DevfsRulesPath)
	}
	checks := strings.Join(report.Checks, "\n")
	if !strings.Contains(checks, "pf anchor: harry-potter") || !strings.Contains(checks, "devfs ruleset: harry-potter") {
		t.Errorf("checks = %q", checks)
	}
}

func TestSetupReportsDevfsReadAndPostApplyAnchorErrors(t *testing.T) {
	ctx := context.Background()

	f := newFixture(t)
	f.setup.pfConf = &pathRecordingPFConf{action: ActionUnchanged}
	f.setup.devfsRules = &pathRecordingDevfs{block: ManagedBlock{Content: []byte(canonicalDevfs)}, number: 10}
	f.setup.files = &fakeFileWriter{readFn: func(string) ([]byte, bool, error) {
		return nil, false, errors.New("devfs read boom")
	}}
	if _, err := f.setup.Setup(ctx, f.options); err == nil || !strings.Contains(err.Error(), "devfs read boom") {
		t.Fatalf("Setup devfs read error = %v", err)
	}

	f = newFixture(t)
	if err := os.Remove(f.options.PFConfPath); err != nil {
		t.Fatalf("remove pf.conf: %v", err)
	}
	f.anchor.err = errors.New("post-apply anchor failed")
	if _, err := f.setup.Setup(ctx, f.options); err == nil ||
		!strings.Contains(err.Error(), "post-apply anchor failed") {
		t.Fatalf("Setup post-apply error = %v", err)
	}
}
