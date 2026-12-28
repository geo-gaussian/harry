package helper

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/runner"
)

const (
	// DefaultRCPath is the installed rc.d service script.
	DefaultRCPath = "/usr/local/etc/rc.d/potter"
	// DefaultServiceCommand is the fixed service(8) binary.
	DefaultServiceCommand = "/usr/sbin/service"
	// DefaultPWCommand is the fixed pw(8) binary.
	DefaultPWCommand = "/usr/sbin/pw"
	// DefaultRCConfPath enables the service in rc.conf.d.
	DefaultRCConfPath = "/etc/rc.conf.d/potter"
	// DefaultRuntimeJailDir stores helper-owned runtime jail configuration.
	DefaultRuntimeJailDir = "/var/run/harry/jails"
)

var (
	// ErrBootstrapRoot reports a non-root helper setup invocation.
	ErrBootstrapRoot = errors.New("helper setup requires root")
	// ErrBootstrapConfirmationRequired reports non-interactive setup.
	ErrBootstrapConfirmationRequired = errors.New("helper setup requires confirmation from a terminal")
	// ErrBootstrapDeclined reports a declined setup confirmation.
	ErrBootstrapDeclined = errors.New("helper setup changes declined")

	binaryPathPattern = regexp.MustCompile(`^/[A-Za-z0-9_./+-]+$`)
)

//go:embed templates/potter.rc.in
var rcScriptTemplate []byte

//go:embed templates/potter.rc.conf.in
var rcConfTemplate []byte

// Confirmer renders a setup plan and asks for confirmation.
type Confirmer interface {
	Confirm(ctx context.Context, checks, changes, warnings []string) (bool, error)
	IsTerminal() bool
}

type DatasetEnsurer interface {
	Exists(ctx context.Context, name string) (bool, error)
	EnsureDataset(ctx context.Context, name string) (bool, error)
	Destroy(ctx context.Context, name string, recursive bool) error
}

// BootstrapOptions controls helper setup mode.
type BootstrapOptions struct {
	DryRun bool
	Yes    bool
}

// BootstrapReport lists checks, planned or applied changes and warnings.
type BootstrapReport struct {
	Checks   []string
	Changes  []string
	Warnings []string
}

// BootstrapService prepares the helper service installation.
type BootstrapService interface {
	Setup(ctx context.Context, options BootstrapOptions) (BootstrapReport, error)
}

// Bootstrap plans, confirms, applies and rolls back helper setup changes.
type Bootstrap struct {
	isRoot         func() bool
	lookupGroup    func(string) (uint32, error)
	lookupUser     func(string) (uint32, error)
	ownerUID       func(os.FileInfo) (uint32, bool)
	runner         runner.CommandRunner
	datasets       DatasetEnsurer
	confirmer      Confirmer
	serviceStatus  func(context.Context) (bool, error)
	executable     func() (string, error)
	policyPath     string
	rcPath         string
	rcConfPath     string
	binaryPath     string
	policyTemplate []byte
	serviceCommand string
	pwCommand      string
	statPath       func(string) (os.FileInfo, error)
	readFile       func(string) ([]byte, error)
	writeFile      func(string, []byte, os.FileMode) error
	mkdirAll       func(string, os.FileMode) error
	chmod          func(string, os.FileMode) error
	remove         func(string) error
}

var _ BootstrapService = (*Bootstrap)(nil)

// NewBootstrap returns a helper setup service with production dependencies.
func NewBootstrap(
	commandRunner runner.CommandRunner, datasets DatasetEnsurer, confirmer Confirmer, isRoot func() bool,
) *Bootstrap {
	service := &Bootstrap{
		isRoot: isRoot, lookupGroup: lookupGroupID, lookupUser: lookupUserID,
		ownerUID: fileOwnerUID, runner: commandRunner, datasets: datasets, confirmer: confirmer,
		executable: os.Executable, policyPath: DefaultPolicyPath, rcPath: DefaultRCPath,
		rcConfPath: DefaultRCConfPath, policyTemplate: DefaultPolicyTemplate(),
		serviceCommand: DefaultServiceCommand, pwCommand: DefaultPWCommand,
		statPath: os.Lstat, readFile: os.ReadFile, mkdirAll: os.MkdirAll,
		chmod: os.Chmod, remove: os.Remove,
	}
	service.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if err := writeStateFile(path, data); err != nil {
			return err
		}
		return service.chmod(path, mode)
	}
	service.serviceStatus = func(ctx context.Context) (bool, error) {
		result, err := service.runner.Run(ctx, service.serviceCommand, "potter", "status")
		if err != nil {
			return false, err
		}
		return result.ExitCode == 0, nil
	}
	return service
}

type bootstrapAction struct {
	apply func(context.Context) (func() error, error)
}

// Setup validates prerequisites, reports planned changes, applies them with
// confirmation and rolls back earlier actions when a later step fails.
func (b *Bootstrap) Setup(ctx context.Context, options BootstrapOptions) (BootstrapReport, error) {
	report := BootstrapReport{}
	if b == nil || b.isRoot == nil || !b.isRoot() {
		return report, ErrBootstrapRoot
	}
	if b.runner == nil || b.datasets == nil {
		return report, errors.New("helper setup dependencies are not configured")
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	var actions []bootstrapAction
	groupMissing := false
	if _, err := b.lookupGroup(DefaultSocketGroup); err != nil {
		groupMissing = true
		report.Changes = append(report.Changes, "create group "+DefaultSocketGroup)
		actions = append(actions, b.groupCreateAction())
	} else {
		report.Checks = append(report.Checks, "group: "+DefaultSocketGroup)
	}
	policy, policyActions, err := b.planPolicy(&report, groupMissing)
	if err != nil {
		return report, err
	}
	dirActions, err := b.planDirectories(&report, policy)
	if err != nil {
		return report, err
	}
	actions = append(actions, dirActions...)
	actions = append(actions, policyActions...)
	rcActions, err := b.planRCAndEnable(&report, policy)
	if err != nil {
		return report, err
	}
	actions = append(actions, rcActions...)
	datasetActions, err := b.planDatasets(ctx, &report, policy)
	if err != nil {
		return report, err
	}
	actions = append(actions, datasetActions...)
	running, err := b.serviceStatus(ctx)
	if err != nil {
		return report, fmt.Errorf("checking potter service: %w", err)
	}
	changed := len(report.Changes) > 0
	switch {
	case !running:
		report.Changes = append(report.Changes, "start potter service")
		actions = append(actions, b.serviceAction("start"))
	case changed:
		report.Changes = append(report.Changes, "restart potter service")
		actions = append(actions, b.serviceAction("restart"))
	default:
		report.Checks = append(report.Checks, "service: potter is running")
	}
	if options.DryRun {
		return report, nil
	}
	if !options.Yes {
		if b.confirmer == nil || !b.confirmer.IsTerminal() {
			return report, fmt.Errorf("%w: pass -y/--yes to run non-interactively", ErrBootstrapConfirmationRequired)
		}
		confirmed, err := b.confirmer.Confirm(ctx, report.Checks, report.Changes, report.Warnings)
		if err != nil {
			return report, err
		}
		if !confirmed {
			return report, ErrBootstrapDeclined
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := applyBootstrapActions(ctx, actions); err != nil {
		return report, err
	}
	return report, nil
}
func (b *Bootstrap) planPolicy(report *BootstrapReport, groupMissing bool) (*Policy, []bootstrapAction, error) {
	path := b.policyPath
	if _, err := validatePath("policy path", path); err != nil {
		return nil, nil, err
	}
	info, err := b.statPath(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, nil, fmt.Errorf("inspecting policy %s: %w", path, err)
	}
	var data []byte
	var actions []bootstrapAction
	if missing {
		data = append([]byte(nil), b.policyTemplate...)
		report.Changes = append(report.Changes, fmt.Sprintf("create policy %s (0600)", path))
		actions = append(actions, b.writeAction(path, data, 0o600, false, nil, 0))
	} else {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("policy %s must be a regular file", path)
		}
		if uid, ok := b.ownerUID(info); !ok || uid != 0 {
			return nil, nil, fmt.Errorf("policy %s must be owned by root", path)
		}
		data, err = b.readFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("reading policy %s: %w", path, err)
		}
		if info.Mode().Perm() != 0o600 {
			report.Changes = append(report.Changes, fmt.Sprintf("repair policy permissions %s (0600)", path))
			actions = append(actions, b.chmodAction(path, 0o600, info.Mode().Perm()))
		} else {
			report.Checks = append(report.Checks, "policy: "+path)
		}
	}
	lookupGroup := func(name string) (uint32, error) {
		if groupMissing && name == DefaultSocketGroup {
			return 0, nil
		}
		return b.lookupGroup(name)
	}
	policy, err := parsePolicy(data, b.lookupUser, lookupGroup)
	if err != nil {
		return nil, nil, fmt.Errorf("validating policy %s: %w", path, err)
	}
	return policy, actions, nil
}
func (b *Bootstrap) planDirectories(report *BootstrapReport, policy *Policy) ([]bootstrapAction, error) {
	dirs := map[string]os.FileMode{
		filepath.Dir(b.policyPath):       0o700,
		filepath.Dir(b.rcPath):           0o755,
		filepath.Dir(b.rcConfPath):       0o755,
		policy.State.Dir:                 0o700,
		filepath.Dir(policy.Socket.Path): 0o755,
	}
	for _, path := range policy.Managed.RuntimeDirs {
		mode := os.FileMode(0o755)
		if filepath.Base(path) == "jails" {
			mode = 0o700
		}
		if existing, ok := dirs[path]; !ok || mode < existing {
			dirs[path] = mode
		}
	}
	paths := make([]string, 0, len(dirs))
	for path := range dirs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var actions []bootstrapAction
	for _, path := range paths {
		mode := dirs[path]
		info, err := b.statPath(path)
		if errors.Is(err, os.ErrNotExist) {
			report.Changes = append(report.Changes, fmt.Sprintf("create directory %s (%04o)", path, mode))
			actions = append(actions, b.mkdirAction(path, mode))
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("inspecting directory %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("helper path %s must be a real directory", path)
		}
		if uid, ok := b.ownerUID(info); !ok || uid != 0 {
			return nil, fmt.Errorf("directory %s must be owned by root", path)
		}
		if info.Mode().Perm() != mode {
			report.Changes = append(report.Changes, fmt.Sprintf("repair directory permissions %s (%04o)", path, mode))
			actions = append(actions, b.chmodAction(path, mode, info.Mode().Perm()))
		} else {
			report.Checks = append(report.Checks, "directory: "+path)
		}
	}
	return actions, nil
}

func (b *Bootstrap) planRCAndEnable(report *BootstrapReport, policy *Policy) ([]bootstrapAction, error) {
	binary := b.binaryPath
	if binary == "" {
		resolved, err := b.executable()
		if err != nil {
			return nil, fmt.Errorf("resolving harry binary: %w", err)
		}
		binary = resolved
	}
	if !binaryPathPattern.MatchString(binary) {
		return nil, protocol.ErrorDetail{
			Code: protocol.CodeInvalidPath, Message: fmt.Sprintf("harry binary path %q is unsafe", binary),
		}
	}
	rcData := bytes.ReplaceAll(rcScriptTemplate, []byte("@HARRY_BINARY@"), []byte(binary))
	rcData = bytes.ReplaceAll(rcData, []byte("@HARRY_POLICY@"), []byte(b.policyPath))
	rcActions, err := b.planFile(report, b.rcPath, rcData, 0o755, "rc.d script")
	if err != nil {
		return nil, err
	}
	confActions, err := b.planFile(
		report, b.rcConfPath, append([]byte(nil), rcConfTemplate...), 0o644, "rc.conf enable flag",
	)
	if err != nil {
		return nil, err
	}
	return append(rcActions, confActions...), nil
}

func (b *Bootstrap) planDatasets(
	ctx context.Context, report *BootstrapReport, policy *Policy,
) ([]bootstrapAction, error) {
	names := append([]string(nil), policy.Managed.Datasets...)
	sort.Strings(names)
	var actions []bootstrapAction
	for _, name := range names {
		exists, err := b.datasets.Exists(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("checking managed dataset %s: %w", name, err)
		}
		if exists {
			report.Checks = append(report.Checks, "managed dataset: "+name)
			continue
		}
		report.Changes = append(report.Changes, "create managed dataset "+name)
		actions = append(actions, b.datasetAction(name))
	}
	return actions, nil
}

func (b *Bootstrap) planFile(
	report *BootstrapReport, path string, desired []byte, mode os.FileMode, label string,
) ([]bootstrapAction, error) {
	if _, err := validatePath(label+" path", path); err != nil {
		return nil, err
	}
	info, err := b.statPath(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, fmt.Errorf("inspecting %s %s: %w", label, path, err)
	}
	if missing {
		report.Changes = append(report.Changes, fmt.Sprintf("create %s %s", label, path))
		return []bootstrapAction{b.writeAction(path, desired, mode, false, nil, 0)}, nil
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s %s must be a regular file", label, path)
	}
	if uid, ok := b.ownerUID(info); !ok || uid != 0 {
		return nil, fmt.Errorf("%s %s must be owned by root", label, path)
	}
	oldData, err := b.readFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", label, path, err)
	}
	if !bytes.Equal(oldData, desired) {
		report.Changes = append(report.Changes, fmt.Sprintf("update %s %s", label, path))
		return []bootstrapAction{b.writeAction(path, desired, mode, true, oldData, info.Mode().Perm())}, nil
	}
	if info.Mode().Perm() != mode {
		report.Changes = append(report.Changes, fmt.Sprintf("repair %s permissions %s (%04o)", label, path, mode))
		return []bootstrapAction{b.chmodAction(path, mode, info.Mode().Perm())}, nil
	}
	report.Checks = append(report.Checks, label+": "+path)
	return nil, nil
}
