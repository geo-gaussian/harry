package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

// Error classes reported by host setup.
var (
	// ErrNotRoot reports a caller without the required privilege.
	ErrNotRoot = errors.New("host-setup requires root")
	// ErrInvalidDatasetRoot reports a malformed dataset root.
	ErrInvalidDatasetRoot = errors.New("invalid dataset root")
	// ErrDatasetRootInUse reports a root that needs --force.
	ErrDatasetRootInUse = errors.New("dataset root is not safe to reuse")
	// ErrDataDirInsecure reports a data directory readable by another user.
	ErrDataDirInsecure = errors.New("data directory is not private")
)

var datasetNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]*$`)

// SetupOptions is everything host-setup needs to prepare a host.
type SetupOptions struct {
	DatasetRoot    string
	Loopback       string
	Subnet         string
	DataDir        string
	Anchor         string
	PFConfPath     string
	DevfsRulesPath string
	DryRun         bool
	Force          bool
	Yes            bool
}

// Report lists what host-setup checked and what it changed.
type Report struct {
	Checks   []string
	Changes  []string
	Warnings []string
}

// SetupService prepares the host.
type SetupService interface {
	Setup(ctx context.Context, options SetupOptions) (Report, error)
}

// Setup validates the host before changing anything.
type Setup struct {
	prober     Prober
	zfs        zfs.Manager
	loopback   network.LoopbackManager
	anchor     network.AnchorVerifier
	pfConf     PFConfManager
	devfsRules DevfsRulesManager
	files      FileWriter
	confirmer  Confirmer
	isRoot     func() bool
	stat       func(string) (os.FileInfo, error)
	mkdirAll   func(string, os.FileMode) error
	chmod      func(string, os.FileMode) error
	probeDir   func(string) error
}

var _ SetupService = (*Setup)(nil)

// NewSetup returns the host-setup service.
func NewSetup(
	prober Prober,
	datasets zfs.Manager,
	loopback network.LoopbackManager,
	anchor network.AnchorVerifier,
	pfConf PFConfManager,
	devfsRules DevfsRulesManager,
	files FileWriter,
	confirmer Confirmer,
	isRoot func() bool,
) *Setup {
	return &Setup{
		prober:     prober,
		zfs:        datasets,
		loopback:   loopback,
		anchor:     anchor,
		pfConf:     pfConf,
		devfsRules: devfsRules,
		files:      files,
		confirmer:  confirmer,
		isRoot:     isRoot,
		stat:       os.Stat,
		mkdirAll:   os.MkdirAll,
		chmod:      os.Chmod,
		probeDir:   writable,
	}
}

// Setup validates every prerequisite, plans every change, asks for
// confirmation and then applies only what is missing.
func (s *Setup) Setup(ctx context.Context, options SetupOptions) (Report, error) {
	report := Report{}
	if !s.isRoot() {
		return report, ErrNotRoot
	}
	if options.PFConfPath == "" {
		options.PFConfPath = DefaultPFConfPath
	}
	if options.DevfsRulesPath == "" {
		options.DevfsRulesPath = DevfsRulesPath
	}

	version, err := s.prober.Probe(ctx)
	if err != nil {
		return report, err
	}
	assessment, err := Assess(version)
	if err != nil {
		return report, err
	}
	report.Warnings = append(report.Warnings, version.Warnings...)
	report.Warnings = append(report.Warnings, assessment.Warnings...)
	report.Checks = append(report.Checks,
		fmt.Sprintf("host: FreeBSD %s on %s", version.InstalledKernel, version.Machine))

	datasets, err := s.zfs.List(ctx)
	if err != nil {
		return report, err
	}
	missing, warnings, err := planDatasets(options.DatasetRoot, datasets, options.Force)
	if err != nil {
		return report, err
	}
	report.Warnings = append(report.Warnings, warnings...)
	for _, name := range missing {
		report.Changes = append(report.Changes, "create dataset "+name)
	}
	if len(missing) == 0 {
		report.Checks = append(report.Checks, "datasets: "+options.DatasetRoot+" is initialised")
	}

	dataMissing, err := s.checkDataDir(options.DataDir, options.DryRun)
	if err != nil {
		return report, err
	}
	if dataMissing {
		report.Changes = append(report.Changes, "create data directory "+options.DataDir)
	} else {
		report.Checks = append(report.Checks, "data directory: "+options.DataDir)
	}

	pfBlock, pfAction, err := s.pfConf.Plan(options.PFConfPath)
	if err != nil {
		return report, err
	}
	pfChanged := pfAction != ActionUnchanged
	if pfChanged {
		report.Changes = append(report.Changes, fmt.Sprintf(
			"update %s (managed harry-potter anchors; backup %s)",
			pfBlock.Path, pfBlock.BackupPath))
	} else {
		if err := s.anchor.VerifyAnchor(ctx, options.Anchor); err != nil {
			return report, err
		}
		report.Checks = append(report.Checks, "pf anchor: "+options.Anchor)
	}

	if err := s.loopback.CheckOverlap(ctx, options.Loopback, options.Subnet); err != nil {
		return report, err
	}
	loopPlan, err := s.loopback.EnsureLoopback(ctx, options.Loopback, options.Subnet, true)
	if err != nil {
		return report, err
	}
	report.Changes = append(report.Changes, loopPlan.Changes...)
	if len(loopPlan.Changes) == 0 {
		report.Checks = append(report.Checks,
			fmt.Sprintf("loopback: %s on %s", options.Subnet, options.Loopback))
	}

	devfsBlock, devfsNumber, err := s.devfsRules.Plan(options.DevfsRulesPath)
	if err != nil {
		return report, err
	}
	devfsCurrent, _, err := s.files.Read(options.DevfsRulesPath)
	if err != nil {
		return report, err
	}
	devfsChanged := !bytes.Equal(devfsCurrent, devfsBlock.Content)
	if devfsChanged {
		report.Changes = append(report.Changes, fmt.Sprintf(
			"update %s (harry-potter ruleset %d; backup %s)",
			devfsBlock.Path, devfsNumber, devfsBlock.BackupPath))
	} else {
		report.Checks = append(report.Checks, "devfs ruleset: "+DevfsRulesetName)
	}

	if !options.Yes {
		if !s.confirmer.IsTerminal() {
			return report, fmt.Errorf("%w: pass -y/--yes to run non-interactively", ErrConfirmationRequired)
		}
		ok, err := s.confirmer.Confirm(ctx, report.Checks, report.Changes, report.Warnings)
		if err != nil {
			return report, err
		}
		if !ok {
			return report, ErrDeclined
		}
	}

	if options.DryRun {
		return report, nil
	}

	for _, name := range missing {
		if _, err := s.zfs.EnsureDataset(ctx, name); err != nil {
			return report, err
		}
	}
	if dataMissing {
		if err := s.ensureDataDir(options.DataDir); err != nil {
			return report, err
		}
	}
	if _, err := s.loopback.EnsureLoopback(ctx, options.Loopback, options.Subnet, false); err != nil {
		return report, err
	}
	if pfChanged {
		if err := s.applyPF(ctx, pfBlock); err != nil {
			return report, err
		}
		if err := s.anchor.VerifyAnchor(ctx, options.Anchor); err != nil {
			return report, err
		}
	}
	if devfsChanged {
		if err := s.applyDevfs(ctx, devfsBlock); err != nil {
			return report, err
		}
	}
	return report, nil
}

// planDatasets decides which datasets are missing and whether the root needs
// --force. It never mutates the host.
func planDatasets(root string, datasets []string, force bool) ([]string, []string, error) {
	if !datasetNamePattern.MatchString(root) || strings.HasSuffix(root, "/") || strings.Contains(root, "//") {
		return nil, nil, fmt.Errorf("%w: %q", ErrInvalidDatasetRoot, root)
	}

	existing := make(map[string]bool, len(datasets))
	for _, name := range datasets {
		existing[name] = true
	}

	unrelated := make([]string, 0)
	prefix := root + "/"
	for _, name := range datasets {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		remainder := strings.TrimPrefix(name, prefix)
		if strings.Contains(remainder, "/") || isExpectedChild(remainder) {
			continue
		}
		unrelated = append(unrelated, name)
	}

	poolRoot := !strings.Contains(root, "/")
	var warnings []string
	if poolRoot || len(unrelated) > 0 {
		if !force {
			reason := "the dataset root is a pool root"
			if len(unrelated) > 0 {
				reason = "it contains unrelated datasets: " + strings.Join(unrelated, ", ")
			}
			return nil, nil, fmt.Errorf("%w: %s; pass --force to use %q",
				ErrDatasetRootInUse, reason, root)
		}
		affected := append([]string{root}, unrelated...)
		warnings = append(warnings, fmt.Sprintf("forcing %q; it shares a tree with %s",
			root, strings.Join(affected, ", ")))
	}

	names := []string{root}
	for _, child := range []string{"potions", "jails", "layers", "build"} {
		names = append(names, prefix+child)
	}
	missing := make([]string, 0, len(names))
	for _, name := range names {
		if !existing[name] {
			missing = append(missing, name)
		}
	}
	return missing, warnings, nil
}

func isExpectedChild(name string) bool {
	switch name {
	case "potions", "jails", "layers", "build":
		return true
	default:
		return false
	}
}

func (s *Setup) checkDataDir(path string, dryRun bool) (bool, error) {
	info, err := s.stat(path)
	if err == nil {
		if !info.IsDir() {
			return false, fmt.Errorf("%w: %s is not a directory", ErrDataDirInsecure, path)
		}
		if info.Mode().Perm()&0o077 != 0 {
			return false, fmt.Errorf("%w: %s has mode %04o; require 0700",
				ErrDataDirInsecure, path, info.Mode().Perm())
		}
		if !dryRun {
			if err := s.probeDir(path); err != nil {
				return false, fmt.Errorf("%w: %s is not writable: %v",
					ErrDataDirInsecure, path, err)
			}
		}
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("checking %s: %w", path, err)
	}
	return true, nil
}

func (s *Setup) ensureDataDir(path string) error {
	if err := s.mkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	if err := s.chmod(path, 0o700); err != nil {
		return fmt.Errorf("securing %s: %w", path, err)
	}
	return nil
}
