package ops

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var hostInterfacePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,14}$`)

func hostSetupRoot() bool { return true }

// HostHandler exposes closed typed host probe and setup operations.
type HostHandler struct {
	prober   host.Prober
	newSetup func() host.SetupService
}

// NewHostHandler returns production host operations rooted in the helper.
func NewHostHandler(commandRunner runner.CommandRunner) (*HostHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("host handler requires a command runner")
	}
	files := host.OSFileWriter{}
	pf := network.NewPF(commandRunner)
	prober := host.NewProber(commandRunner)
	return &HostHandler{
		prober: prober,
		newSetup: func() host.SetupService {
			return host.NewSetup(
				prober, zfs.New(commandRunner), network.NewLoopback(commandRunner), pf,
				host.NewPFConf(files, pf), host.NewDevfsRules(files, host.NewDevfsReloader(commandRunner)),
				files, nil, hostSetupRoot,
			)
		},
	}, nil
}

// Register adds host.probe and host.setup.plan/apply to registry.
func (h *HostHandler) Register(registry *Registry) error {
	if h == nil || h.prober == nil || h.newSetup == nil {
		return errors.New("host handler is not configured")
	}
	handlers := map[string]Handler{
		"host.probe": HandlerFunc(h.probe),
		"host.setup.plan": HandlerFunc(func(ctx context.Context, call *Call) (any, error) {
			return h.setup(ctx, call, true)
		}),
		"host.setup.apply": HandlerFunc(func(ctx context.Context, call *Call) (any, error) {
			return h.setup(ctx, call, false)
		}),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *HostHandler) probe(ctx context.Context, call *Call) (any, error) {
	if err := decodeCallParams(call, &struct{}{}); err != nil {
		return nil, err
	}
	version, err := h.prober.Probe(ctx)
	if err != nil {
		return nil, hostOperationError(err)
	}
	return helper.HostProbeResult{
		InstalledKernel: version.InstalledKernel, RunningKernel: version.RunningKernel,
		InstalledUserland: version.InstalledUserland, Machine: version.Machine, Warnings: version.Warnings,
	}, nil
}

func (h *HostHandler) setup(ctx context.Context, call *Call, dryRun bool) (any, error) {
	var params helper.HostSetupParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	options, err := hostSetupOptions(call, params, dryRun)
	if err != nil {
		return nil, err
	}
	service := h.newSetup()
	if service == nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "host setup service is unavailable"}
	}
	report, err := service.Setup(ctx, options)
	if err != nil {
		return nil, hostOperationError(err)
	}
	return helper.HostReport{Checks: report.Checks, Changes: report.Changes, Warnings: report.Warnings}, nil
}

func hostSetupOptions(call *Call, params helper.HostSetupParams, dryRun bool) (host.SetupOptions, error) {
	policy := call.Framework.Policy()
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return host.SetupOptions{}, err
	}
	if !hostInterfacePattern.MatchString(params.Loopback) {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "loopback interface name is invalid",
		}
	}
	prefix, err := netip.ParsePrefix(params.Subnet)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "subnet must be a canonical IPv4 network prefix",
		}
	}
	if !subnetManaged(policy, prefix) {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "subnet is not in a managed network range",
		}
	}
	anchor := params.Anchor
	if anchor == "" {
		anchor = network.DefaultAnchor
	}
	if anchor != network.DefaultAnchor {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "pf anchor must be the managed harry anchor",
		}
	}
	pfPath := params.PFConfPath
	if pfPath == "" {
		pfPath = host.DefaultPFConfPath
	}
	if !hostFileAllowed(policy, pfPath) {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "pf.conf path is not managed by helper policy",
		}
	}
	devfsPath := params.DevfsRulesPath
	if devfsPath == "" {
		devfsPath = host.DevfsRulesPath
	}
	if !hostFileAllowed(policy, devfsPath) {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "devfs rules path is not managed by helper policy",
		}
	}
	if !hostFileAllowed(policy, network.DefaultNetifPath) {
		return host.SetupOptions{}, protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "managed loopback config path is not allowed by helper policy",
		}
	}
	dataDir := params.DataDir
	if dataDir == "" {
		dataDir = policy.State.Dir
	}
	if err := validateHostDataDir(policy, dataDir); err != nil {
		return host.SetupOptions{}, err
	}
	return host.SetupOptions{
		DatasetRoot: params.DatasetRoot, Loopback: params.Loopback, Subnet: params.Subnet,
		DataDir: dataDir, Anchor: anchor, PFConfPath: pfPath, DevfsRulesPath: devfsPath,
		DryRun: dryRun, Force: params.Force, Yes: true,
	}, nil
}

func subnetManaged(policy *helper.Policy, prefix netip.Prefix) bool {
	for _, managed := range policy.Managed.NetworkCIDRs {
		if managed.Contains(prefix.Addr()) && prefix.Bits() >= managed.Bits() {
			return true
		}
	}
	return false
}

func hostFileAllowed(policy *helper.Policy, path string) bool {
	for _, allowed := range policy.Managed.HostFiles {
		if path == allowed {
			return true
		}
	}
	return false
}

func validateHostDataDir(policy *helper.Policy, path string) error {
	if path == "" || strings.TrimSpace(path) != path || filepath.IsAbs(path) == false ||
		filepath.Clean(path) != path || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "data directory path is invalid"}
	}
	roots := append([]string{policy.State.Dir}, policy.Managed.RuntimeDirs...)
	for _, root := range roots {
		cleanRoot := filepath.Clean(root)
		prefix := strings.TrimSuffix(cleanRoot, "/") + "/"
		if path == cleanRoot || strings.HasPrefix(path, prefix) {
			return nil
		}
	}
	return protocol.ErrorDetail{
		Code: protocol.CodeUnauthorized, Message: "data directory is not in a managed runtime root",
	}
}

func hostOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, host.ErrNotRoot):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "host setup requires root"}
	case errors.Is(err, host.ErrInvalidDatasetRoot), errors.Is(err, network.ErrInvalidBlock),
		errors.Is(err, network.ErrInvalidInterface), errors.Is(err, network.ErrPFSyntax):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, host.ErrDatasetRootInUse), errors.Is(err, host.ErrManagedConflict),
		errors.Is(err, network.ErrOverlap), errors.Is(err, network.ErrNetifConflict):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, host.ErrDataDirInsecure):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: err.Error()}
	case errors.Is(err, host.ErrConfirmationRequired), errors.Is(err, host.ErrDeclined):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, host.ErrUnsupportedPlatform), errors.Is(err, host.ErrUnsupportedRelease),
		errors.Is(err, host.ErrVersionMismatch), errors.Is(err, network.ErrPFDisabled),
		errors.Is(err, network.ErrAnchorMissing):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	default:
		return err
	}
}
