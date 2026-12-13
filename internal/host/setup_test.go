package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/network"
)

type stubProber struct {
	version Version
	err     error
	calls   int
}

func (s *stubProber) Probe(context.Context) (Version, error) {
	s.calls++
	return s.version, s.err
}

type stubZFS struct {
	datasets  []string
	listErr   error
	ensureErr error
	ensured   []string
}

func (s *stubZFS) EnsureDataset(_ context.Context, name string) (bool, error) {
	s.ensured = append(s.ensured, name)
	return true, s.ensureErr
}

func (s *stubZFS) Exists(context.Context, string) (bool, error) { return false, nil }
func (s *stubZFS) List(context.Context) ([]string, error)       { return s.datasets, s.listErr }
func (s *stubZFS) Snapshot(context.Context, string, string) error {
	return nil
}
func (s *stubZFS) Clone(context.Context, string, string) error  { return nil }
func (s *stubZFS) Mount(context.Context, string) error          { return nil }
func (s *stubZFS) Unmount(context.Context, string, bool) error  { return nil }
func (s *stubZFS) Destroy(context.Context, string, bool) error  { return nil }
func (s *stubZFS) Rename(context.Context, string, string) error { return nil }
func (s *stubZFS) GetProperty(context.Context, string, string) (string, error) {
	return "", nil
}
func (s *stubZFS) SetProperty(context.Context, string, string, string) error { return nil }

type stubLoopback struct {
	overlapErr error
	plan       network.Report
	planErr    error
	applyErr   error
	plans      int
	applies    int
}

func (s *stubLoopback) CheckOverlap(context.Context, string, string) error {
	return s.overlapErr
}

func (s *stubLoopback) CheckLoopback(context.Context, string, string) (network.Report, error) {
	return s.plan, nil
}

func (s *stubLoopback) EnsureLoopback(_ context.Context, _, _ string, dryRun bool) (network.Report, error) {
	if dryRun {
		s.plans++
		return s.plan, s.planErr
	}
	s.applies++
	return s.plan, s.applyErr
}

type stubAnchor struct {
	err error
}

func (s *stubAnchor) VerifyAnchor(context.Context, string) error { return s.err }

type fixture struct {
	setup    *Setup
	options  SetupOptions
	prober   *stubProber
	datasets *stubZFS
	loopback *stubLoopback
	anchor   *stubAnchor
	dir      string
}

func supportedVersion() Version {
	return Version{
		InstalledKernel:   "14.5-RELEASE-p5",
		RunningKernel:     "14.5-RELEASE-p5",
		InstalledUserland: "14.5-RELEASE-p5",
		Machine:           "amd64",
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	dir := t.TempDir()
	devfsPath := filepath.Join(dir, "devfs.rules")
	if err := os.WriteFile(devfsPath, []byte("[harry-potter=10]\n"), 0o644); err != nil {
		t.Fatalf("write devfs rules: %v", err)
	}

	f := &fixture{
		prober:   &stubProber{version: supportedVersion()},
		datasets: &stubZFS{},
		loopback: &stubLoopback{plan: network.Report{Changes: []string{
			"create interface lo1",
			"add 10.0.0.1/24 to lo1",
			"update /etc/rc.conf.d/netif",
		}}},
		anchor: &stubAnchor{},
		dir:    dir,
	}
	f.setup = NewSetup(f.prober, f.datasets, f.loopback, f.anchor, func() bool { return true })
	f.options = SetupOptions{
		DatasetRoot:    "zroot/azkaban",
		Loopback:       "lo1",
		Subnet:         "10.0.0.0/24",
		DataDir:        filepath.Join(dir, "state"),
		Anchor:         "harry-potter",
		DevfsRulesPath: devfsPath,
	}
	return f
}

func TestSetupPreparesAFreshHost(t *testing.T) {
	f := newFixture(t)

	report, err := f.setup.Setup(context.Background(), f.options)
	if err != nil {
		t.Fatalf("Setup error: %v", err)
	}

	wantEnsured := []string{
		"zroot/azkaban",
		"zroot/azkaban/potions",
		"zroot/azkaban/jails",
	}
	if strings.Join(f.datasets.ensured, ",") != strings.Join(wantEnsured, ",") {
		t.Errorf("ensured datasets = %v, want %v", f.datasets.ensured, wantEnsured)
	}
	if f.loopback.plans != 1 || f.loopback.applies != 1 {
		t.Errorf("loopback plans/applies = %d/%d, want 1/1", f.loopback.plans, f.loopback.applies)
	}

	info, err := os.Stat(f.options.DataDir)
	if err != nil {
		t.Fatalf("stat data dir: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("data dir mode = %04o, want 0700", info.Mode().Perm())
	}

	changes := strings.Join(report.Changes, "\n")
	for _, want := range []string{
		"create dataset zroot/azkaban",
		"create data directory",
		"create interface lo1",
	} {
		if !strings.Contains(changes, want) {
			t.Errorf("changes %q do not contain %q", changes, want)
		}
	}
	checks := strings.Join(report.Checks, "\n")
	for _, want := range []string{"host: FreeBSD", "pf anchor: harry-potter", "devfs ruleset: harry-potter"} {
		if !strings.Contains(checks, want) {
			t.Errorf("checks %q do not contain %q", checks, want)
		}
	}
}

func TestSetupIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.datasets.datasets = []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"}
	f.loopback.plan = network.Report{}
	if err := os.Mkdir(f.options.DataDir, 0o700); err != nil {
		t.Fatalf("create data dir: %v", err)
	}

	report, err := f.setup.Setup(context.Background(), f.options)
	if err != nil {
		t.Fatalf("Setup error: %v", err)
	}
	if len(report.Changes) != 0 {
		t.Errorf("changes = %v, want none", report.Changes)
	}
	if len(f.datasets.ensured) != 0 {
		t.Errorf("ensured datasets = %v, want none", f.datasets.ensured)
	}
	checks := strings.Join(report.Checks, "\n")
	for _, want := range []string{"datasets:", "data directory:", "loopback:"} {
		if !strings.Contains(checks, want) {
			t.Errorf("checks %q do not contain %q", checks, want)
		}
	}
}

func TestSetupDryRunAppliesNothing(t *testing.T) {
	f := newFixture(t)
	f.options.DryRun = true

	report, err := f.setup.Setup(context.Background(), f.options)
	if err != nil {
		t.Fatalf("Setup error: %v", err)
	}
	if len(report.Changes) == 0 {
		t.Error("dry run reported no intended changes")
	}
	if len(f.datasets.ensured) != 0 {
		t.Errorf("dry run created datasets: %v", f.datasets.ensured)
	}
	if f.loopback.applies != 0 {
		t.Error("dry run applied the loopback")
	}
	if _, err := os.Stat(f.options.DataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry run created the data directory: %v", err)
	}
}

func TestSetupDryRunSkipsTheWritabilityProbe(t *testing.T) {
	f := newFixture(t)
	f.datasets.datasets = []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"}
	f.loopback.plan = network.Report{}
	if err := os.Mkdir(f.options.DataDir, 0o700); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	f.options.DryRun = true
	f.setup.probeDir = func(string) error { return errors.New("must not be called") }

	if _, err := f.setup.Setup(context.Background(), f.options); err != nil {
		t.Fatalf("Setup error: %v", err)
	}
}

func TestSetupRequiresRoot(t *testing.T) {
	f := newFixture(t)
	f.setup.isRoot = func() bool { return false }

	if _, err := f.setup.Setup(context.Background(), f.options); !errors.Is(err, ErrNotRoot) {
		t.Fatalf("Setup error = %v, want ErrNotRoot", err)
	}
	if f.prober.calls != 0 {
		t.Errorf("prober called %d times without root", f.prober.calls)
	}
}

func TestSetupReportsFailures(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*fixture)
		wantErr error
	}{
		{
			name:   "probe failure",
			mutate: func(f *fixture) { f.prober.err = errors.New("probe failed") },
		},
		{
			name:    "unsupported release",
			mutate:  func(f *fixture) { f.prober.version = Version{InstalledKernel: "15.0-RELEASE", Machine: "amd64"} },
			wantErr: ErrUnsupportedRelease,
		},
		{
			name:   "list failure",
			mutate: func(f *fixture) { f.datasets.listErr = errors.New("list failed") },
		},
		{
			name:    "root in use",
			mutate:  func(f *fixture) { f.datasets.datasets = []string{"zroot/azkaban/other"} },
			wantErr: ErrDatasetRootInUse,
		},
		{
			name: "data dir is a file",
			mutate: func(f *fixture) {
				if err := os.WriteFile(f.options.DataDir, []byte("x"), 0o600); err != nil {
					t.Fatalf("write data dir file: %v", err)
				}
			},
			wantErr: ErrDataDirInsecure,
		},
		{
			name: "data dir is readable",
			mutate: func(f *fixture) {
				if err := os.Mkdir(f.options.DataDir, 0o755); err != nil {
					t.Fatalf("create data dir: %v", err)
				}
			},
			wantErr: ErrDataDirInsecure,
		},
		{
			name: "stat failure",
			mutate: func(f *fixture) {
				f.setup.stat = func(string) (os.FileInfo, error) { return nil, errors.New("stat failed") }
			},
		},
		{
			name: "writability failure",
			mutate: func(f *fixture) {
				if err := os.Mkdir(f.options.DataDir, 0o700); err != nil {
					t.Fatalf("create data dir: %v", err)
				}
				f.setup.probeDir = func(string) error { return errors.New("read only") }
			},
			wantErr: ErrDataDirInsecure,
		},
		{
			name:   "anchor failure",
			mutate: func(f *fixture) { f.anchor.err = errors.New("anchor missing") },
		},
		{
			name:   "overlap failure",
			mutate: func(f *fixture) { f.loopback.overlapErr = errors.New("overlap") },
		},
		{
			name:   "loopback plan failure",
			mutate: func(f *fixture) { f.loopback.planErr = errors.New("plan failed") },
		},
		{
			name: "devfs missing",
			mutate: func(f *fixture) {
				f.options.DevfsRulesPath = filepath.Join(f.dir, "absent.rules")
			},
			wantErr: ErrDevfsRulesetMissing,
		},
		{
			name:   "dataset creation failure",
			mutate: func(f *fixture) { f.datasets.ensureErr = errors.New("create failed") },
		},
		{
			name: "data dir creation failure",
			mutate: func(f *fixture) {
				f.setup.mkdirAll = func(string, os.FileMode) error { return errors.New("mkdir failed") }
			},
		},
		{
			name: "data dir chmod failure",
			mutate: func(f *fixture) {
				f.setup.chmod = func(string, os.FileMode) error { return errors.New("chmod failed") }
			},
		},
		{
			name:   "loopback apply failure",
			mutate: func(f *fixture) { f.loopback.applyErr = errors.New("apply failed") },
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			f := newFixture(t)
			testCase.mutate(f)

			_, err := f.setup.Setup(context.Background(), f.options)
			if err == nil {
				t.Fatal("Setup returned no error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Errorf("error = %v, want %v", err, testCase.wantErr)
			}
		})
	}
}

func TestSetupForceWarnsAndContinues(t *testing.T) {
	f := newFixture(t)
	f.datasets.datasets = []string{"zroot/azkaban", "zroot/azkaban/other"}
	f.options.Force = true

	report, err := f.setup.Setup(context.Background(), f.options)
	if err != nil {
		t.Fatalf("Setup error: %v", err)
	}
	warnings := strings.Join(report.Warnings, "\n")
	if !strings.Contains(warnings, "forcing") || !strings.Contains(warnings, "other") {
		t.Errorf("warnings = %q, want the forced datasets", warnings)
	}
	if strings.Join(f.datasets.ensured, ",") != "zroot/azkaban/potions,zroot/azkaban/jails" {
		t.Errorf("ensured datasets = %v", f.datasets.ensured)
	}
}

func TestPlanDatasets(t *testing.T) {
	cases := []struct {
		name     string
		root     string
		datasets []string
		force    bool
		wantMiss []string
		warnings int
		wantErr  error
	}{
		{
			name:     "empty host",
			root:     "zroot/azkaban",
			wantMiss: []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"},
		},
		{
			name:     "root exists",
			root:     "zroot/azkaban",
			datasets: []string{"zroot/azkaban", "zroot/azkaban/potions"},
			wantMiss: []string{"zroot/azkaban/jails"},
		},
		{
			name:     "initialised",
			root:     "zroot/azkaban",
			datasets: []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"},
		},
		{
			name:     "pool root",
			root:     "zroot",
			datasets: []string{"zroot"},
			wantErr:  ErrDatasetRootInUse,
		},
		{
			name:     "pool root forced",
			root:     "zroot",
			datasets: []string{"zroot"},
			force:    true,
			wantMiss: []string{"zroot/potions", "zroot/jails"},
			warnings: 1,
		},
		{
			name:     "unrelated child",
			root:     "zroot/azkaban",
			datasets: []string{"zroot/azkaban/other"},
			wantErr:  ErrDatasetRootInUse,
		},
		{
			name:     "unrelated child forced",
			root:     "zroot/azkaban",
			datasets: []string{"zroot/azkaban/other"},
			force:    true,
			wantMiss: []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"},
			warnings: 1,
		},
		{
			name:     "nested child ignored",
			root:     "zroot/azkaban",
			datasets: []string{"zroot/azkaban/deep/child", "zroot/other"},
			wantMiss: []string{"zroot/azkaban", "zroot/azkaban/potions", "zroot/azkaban/jails"},
		},
		{
			name:    "invalid root",
			root:    "bad root",
			wantErr: ErrInvalidDatasetRoot,
		},
		{
			name:    "trailing slash",
			root:    "zroot/azkaban/",
			wantErr: ErrInvalidDatasetRoot,
		},
		{
			name:    "double slash",
			root:    "zroot//azkaban",
			wantErr: ErrInvalidDatasetRoot,
		},
		{
			name:    "empty root",
			root:    "",
			wantErr: ErrInvalidDatasetRoot,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			missing, warnings, err := planDatasets(testCase.root, testCase.datasets, testCase.force)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("planDatasets error = %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("planDatasets error: %v", err)
			}
			if strings.Join(missing, ",") != strings.Join(testCase.wantMiss, ",") {
				t.Errorf("missing = %v, want %v", missing, testCase.wantMiss)
			}
			if len(warnings) != testCase.warnings {
				t.Errorf("warnings = %v, want %d", warnings, testCase.warnings)
			}
		})
	}
}

func TestWritable(t *testing.T) {
	if err := writable(t.TempDir()); err != nil {
		t.Fatalf("writable(temp dir) error: %v", err)
	}
	if err := writable(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("writable(missing) returned no error")
	}
}
