package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

var (
	// ErrBootstrapRoot reports a non-root helper setup invocation.
	ErrBootstrapRoot = errors.New("helper setup requires root")
	// ErrBootstrapConfirmationRequired reports non-interactive setup.
	ErrBootstrapConfirmationRequired = errors.New("helper setup requires confirmation from a terminal")
	// ErrBootstrapDeclined reports a declined setup confirmation.
	ErrBootstrapDeclined = errors.New("helper setup changes declined")
)

// Confirmer renders a setup plan and asks for confirmation.
type Confirmer interface {
	Confirm(ctx context.Context, checks, changes, warnings []string) (bool, error)
	IsTerminal() bool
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
	confirmer      Confirmer
	policyPath     string
	policyTemplate []byte
	statPath       func(string) (os.FileInfo, error)
	readFile       func(string) ([]byte, error)
	writeFile      func(string, []byte, os.FileMode) error
	mkdirAll       func(string, os.FileMode) error
	chmod          func(string, os.FileMode) error
	remove         func(string) error
}

var _ BootstrapService = (*Bootstrap)(nil)

// NewBootstrap returns a helper setup service with production dependencies.
func NewBootstrap(confirmer Confirmer, isRoot func() bool) *Bootstrap {
	service := &Bootstrap{
		isRoot: isRoot, lookupGroup: lookupGroupID, lookupUser: lookupUserID,
		ownerUID: fileOwnerUID, confirmer: confirmer, policyPath: DefaultPolicyPath,
		policyTemplate: DefaultPolicyTemplate(), statPath: os.Lstat, readFile: os.ReadFile,
		mkdirAll: os.MkdirAll, chmod: os.Chmod, remove: os.Remove,
	}
	service.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if err := writeStateFile(path, data); err != nil {
			return err
		}
		return service.chmod(path, mode)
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
	if err := ctx.Err(); err != nil {
		return report, err
	}
	var actions []bootstrapAction
	policy, policyActions, err := b.planPolicy(&report)
	if err != nil {
		return report, err
	}
	dirActions, err := b.planDirectories(&report, policy)
	if err != nil {
		return report, err
	}
	actions = append(actions, dirActions...)
	actions = append(actions, policyActions...)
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

func (b *Bootstrap) planPolicy(report *BootstrapReport) (*Policy, []bootstrapAction, error) {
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
	policy, err := parsePolicy(data, b.lookupUser, b.lookupGroup)
	if err != nil {
		return nil, nil, fmt.Errorf("validating policy %s: %w", path, err)
	}
	return policy, actions, nil
}

func (b *Bootstrap) planDirectories(report *BootstrapReport, policy *Policy) ([]bootstrapAction, error) {
	dirs := map[string]os.FileMode{
		filepath.Dir(b.policyPath):       0o700,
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
