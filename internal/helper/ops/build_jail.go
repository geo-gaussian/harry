package ops

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	buildpkg "github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var buildDevfsRulesetPattern = regexp.MustCompile(`^[0-9]+$`)

type buildJailBackend interface {
	Run(ctx context.Context, params helper.BuildRunParams) (helper.BuildRunResult, error)
	Publish(
		ctx context.Context, params helper.BuildPublishParams,
	) (helper.BuildPublishResult, error)
	Cleanup(ctx context.Context, params helper.BuildCleanupParams) error
}

// BuildJailHandler exposes closed typed build jail, publish and cleanup
// operations.
type BuildJailHandler struct {
	backend     buildJailBackend
	memberships *membershipRuntime
	networks    networkBackend
}

// NewBuildJailHandler returns production build session operations rooted in the
// helper.
func NewBuildJailHandler(commandRunner runner.CommandRunner) (*BuildJailHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("build jail handler requires a command runner")
	}
	vnetManager := network.NewVNet(commandRunner)
	jails := jail.New(commandRunner)
	memberships, _ := newMembershipRuntime(vnetManager, jails)
	networks, _ := newNetworkOperations(
		vnetManager, network.NewPF(commandRunner), network.NewForwarding(commandRunner),
	)
	return &BuildJailHandler{
		backend: &buildJailOperations{
			datasets: zfs.New(commandRunner), jails: jails,
			runtimeDir: helper.DefaultRuntimeJailDir,
		},
		memberships: memberships, networks: networks,
	}, nil
}

// Register adds build.run, build.publish and build.cleanup to registry.
func (h *BuildJailHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("build jail handler is not configured")
	}
	handlers := map[string]Handler{
		"build.run":     HandlerFunc(h.run),
		"build.publish": HandlerFunc(h.publish),
		"build.cleanup": HandlerFunc(h.cleanup),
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

func (h *BuildJailHandler) run(ctx context.Context, call *Call) (any, error) {
	var params helper.BuildRunParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if !buildpkg.ValidBuildID(params.BuildID) {
		return nil, invalidBuildArgument("build id is invalid")
	}
	return withJailLock(ctx, call, []string{"build:" + params.BuildID}, func() (any, error) {
		return h.runLocked(ctx, call, params)
	})
}

func (h *BuildJailHandler) runLocked(
	ctx context.Context, call *Call, params helper.BuildRunParams,
) (any, error) {
	if err := validateManagedDataset(call, params.WorkingDataset); err != nil {
		return nil, err
	}
	if err := validateBuildRuntimeDir(call); err != nil {
		return nil, err
	}
	if params.Address != "" || h.memberships == nil {
		address, err := netip.ParseAddr(params.Address)
		if err != nil || !address.Is4() {
			return nil, invalidBuildArgument("build jail address must be an IPv4 address")
		}
	}
	if !buildDevfsRulesetPattern.MatchString(params.DevfsRuleset) {
		return nil, invalidBuildArgument("build devfs ruleset must be numeric")
	}
	if _, err := jail.WrapCommand(params.Command, jail.LaunchOptions{
		Env: params.Env, WorkDir: params.WorkDir, UserID: params.UserID, GroupID: params.GroupID,
	}); err != nil {
		return nil, invalidBuildArgument(err.Error())
	}
	streamer, err := newJailStreamer(ctx, call)
	if err != nil {
		return nil, buildOperationError(err)
	}
	params.Stdout = &jailStreamWriter{
		ctx: ctx, streamer: streamer, channel: protocol.ChannelStdout,
	}
	params.Stderr = &jailStreamWriter{
		ctx: ctx, streamer: streamer, channel: protocol.ChannelStderr,
	}
	if h.memberships == nil {
		result, err := h.backend.Run(ctx, params)
		if err != nil {
			return nil, buildOperationError(err)
		}
		if err := closeBuildStreams(ctx, streamer); err != nil {
			return nil, buildOperationError(err)
		}
		return result, nil
	}
	if err := validateBuildNetworkCIDR(call, params.NetworkCIDR); err != nil {
		return nil, err
	}
	prepared, err := h.prepareBuildNetwork(ctx, call, params)
	if err != nil {
		return nil, buildOperationError(err)
	}
	params.NetworkMode = jail.NetworkModeVNET
	params.NetworkEndpoints = []jail.NetworkEndpoint{
		endpointFromMembership(prepared.network, prepared.membership),
	}
	params.NetworkCIDR = prepared.network.Subnet
	result, runErr := h.backend.Run(ctx, params)
	cleanupErr := h.cleanupBuildNetwork(ctx, call, prepared)
	if runErr != nil || cleanupErr != nil {
		return nil, buildOperationError(errors.Join(runErr, cleanupErr))
	}
	if err := closeBuildStreams(ctx, streamer); err != nil {
		return nil, buildOperationError(err)
	}
	return result, nil
}

func closeBuildStreams(ctx context.Context, streamer *Streamer) error {
	if err := streamer.Close(ctx, jailOperationStream, protocol.ChannelStdout); err != nil {
		return err
	}
	return streamer.Close(ctx, jailOperationStream, protocol.ChannelStderr)
}

func (h *BuildJailHandler) publish(ctx context.Context, call *Call) (any, error) {
	var params helper.BuildPublishParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.WorkingDataset); err != nil {
		return nil, err
	}
	if !buildpkg.ValidLayerIdentity(params.LayerIdentity) {
		return nil, invalidBuildArgument("build layer identity is invalid")
	}
	if params.Parent != jail.ScratchParent && !buildpkg.ValidLayerIdentity(params.Parent) {
		return nil, invalidBuildArgument("build parent layer identity is invalid")
	}
	if params.Mode != "docker" && params.Mode != "bsd" {
		return nil, invalidBuildArgument("build mode is invalid")
	}
	result, err := h.backend.Publish(ctx, params)
	if err != nil {
		return nil, buildOperationError(err)
	}
	return result, nil
}

func (h *BuildJailHandler) cleanup(ctx context.Context, call *Call) (any, error) {
	var params helper.BuildCleanupParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if !buildpkg.ValidBuildID(params.BuildID) {
		return nil, invalidBuildArgument("build id is invalid")
	}
	if err := validateBuildRuntimeDir(call); err != nil {
		return nil, err
	}
	if strings.TrimSpace(params.WorkingDataset) != "" {
		if err := validateManagedDataset(call, params.WorkingDataset); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(params.LayerDataset) != "" {
		if err := validateManagedDataset(call, params.LayerDataset); err != nil {
			return nil, err
		}
	}
	return withJailLock(ctx, call, []string{"build:" + params.BuildID}, func() (any, error) {
		if err := h.backend.Cleanup(ctx, params); err != nil {
			return nil, buildOperationError(err)
		}
		return struct{}{}, nil
	})
}

func validateBuildRuntimeDir(call *Call) error {
	policy := call.Framework.Policy()
	dir := filepath.Clean(helper.DefaultRuntimeJailDir)
	for _, root := range policy.Managed.RuntimeDirs {
		clean := filepath.Clean(root)
		if dir == clean || strings.HasPrefix(dir, clean+"/") {
			return nil
		}
	}
	return protocol.ErrorDetail{
		Code: protocol.CodeInternal, Message: "build jail runtime directory is not managed",
	}
}
