package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var jailIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)

type jailBackend interface {
	List(ctx context.Context) ([]jail.Runtime, error)
	Start(
		ctx context.Context, params helper.JailStartParams, log *os.File,
	) (helper.JailStartResult, error)
	Stop(ctx context.Context, params helper.JailStopParams) error
	Remove(ctx context.Context, ref string) error
	Exec(
		ctx context.Context, params helper.JailExecParams,
		stdin io.Reader, stdout, stderr io.Writer,
	) (int, error)
	Top(
		ctx context.Context, ref string, args []string, stdout io.Writer,
	) (helper.JailTopResult, error)
	Pause(ctx context.Context, ref string) error
	Unpause(ctx context.Context, ref string) error
	Wait(ctx context.Context, params helper.JailWaitParams) (helper.JailWaitResult, error)
	Rename(ctx context.Context, params helper.JailRenameParams) error
	CopyIn(
		ctx context.Context, params helper.JailCopyParams, archive io.Reader,
		fallbackUID, fallbackGID int,
	) error
	CopyOut(ctx context.Context, params helper.JailCopyParams, archive io.Writer) error
}

// JailHandler exposes closed typed jail lifecycle operations.
type JailHandler struct {
	backend     jailBackend
	memberships *membershipRuntime
}

// NewJailHandler returns production jail operations rooted in the helper.
func NewJailHandler(commandRunner runner.CommandRunner) (*JailHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("jail handler requires a command runner")
	}
	jails := jail.New(commandRunner)
	operations, _ := newJailOperations(
		zfs.New(commandRunner), jails, helper.DefaultRuntimeJailDir,
	)
	memberships, _ := newMembershipRuntime(network.NewVNet(commandRunner), jails)
	return &JailHandler{backend: operations, memberships: memberships}, nil
}

func validateJailStart(call *Call, params helper.JailStartParams) error {
	if !jailIDPattern.MatchString(params.ID) {
		return invalidBuildArgument("jail id is invalid")
	}
	if !jail.ValidName(params.Name) {
		return invalidBuildArgument("jail name is invalid")
	}
	if err := validateJailCapabilities(call, params.Capabilities); err != nil {
		return err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return err
	}
	if err := validateJailRuntimeDir(call); err != nil {
		return err
	}
	if params.NetworkMode == jail.NetworkLoopbackAlias {
		return invalidBuildArgument(jail.RequireVNETNetwork(jail.Jail{
			Name: params.Name, NetworkMode: params.NetworkMode,
		}).Error())
	}
	if params.NetworkMode != "" && params.NetworkMode != jail.NetworkModeVNET {
		return invalidBuildArgument("jail network mode is invalid")
	}
	if params.NetworkMode == jail.NetworkModeVNET {
		if params.PublishedPorts {
			if err := validatePublishedPrimary(call, params.ID, params.PrimaryNetworkID); err != nil {
				return err
			}
		}
		return nil
	}
	configPath, _ := jail.ConfigPath(helper.DefaultRuntimeJailDir, params.Name)
	mode := params.RuntimeMode
	if mode == "" {
		mode = jail.RuntimeEntryPoint
	}
	_, err := jail.RenderConfig(jail.Params{
		ID: params.ID, Name: params.Name, Path: "/", Hostname: params.Hostname,
		IP4Addr: params.Address, DevfsRuleset: params.DevfsRuleset,
		RuntimeMode: mode, Command: params.Command, Env: params.Env,
		WorkDir: params.WorkDir, UserID: params.UserID, GroupID: params.GroupID,
		Dataset: params.Dataset, ConfigPath: configPath, Allow: params.Allow,
		Capabilities: params.Capabilities, Attach: params.Attach,
	})
	if err != nil {
		return invalidBuildArgument(err.Error())
	}
	return nil
}

func validateJailCapabilities(call *Call, capabilities []jail.Capability) error {
	if err := jail.ValidateCapabilities(capabilities); err != nil {
		return invalidBuildArgument(err.Error())
	}
	if len(capabilities) == 0 {
		return nil
	}
	allowed := call.Framework.Policy().Policy.AllowedCapabilities
	for _, capability := range capabilities {
		permitted := false
		for _, candidate := range allowed {
			if candidate == capability {
				permitted = true
				break
			}
		}
		if !permitted {
			return protocol.ErrorDetail{
				Code:    protocol.CodeUnauthorized,
				Message: fmt.Sprintf("jail capability %q is not allowed by policy", capability),
			}
		}
	}
	return nil
}

func recordJailCapabilityAudit(ctx context.Context, capabilities []jail.Capability) {
	if len(capabilities) == 0 {
		return
	}
	seen := make(map[jail.Capability]bool, len(capabilities))
	safe := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		if seen[capability] || jail.ValidateCapabilities([]jail.Capability{capability}) != nil {
			continue
		}
		seen[capability] = true
		safe = append(safe, string(capability))
	}
	sort.Strings(safe)
	detail := "capabilities=none"
	if len(safe) > 0 {
		detail = "capabilities=" + strings.Join(safe, ",")
	}
	helper.SetAuditDetail(ctx, detail)
}

func validateJailRuntimeDir(call *Call) error {
	dir := helper.DefaultRuntimeJailDir
	for _, root := range call.Framework.Policy().Managed.RuntimeDirs {
		if dir == root || len(dir) > len(root) && dir[:len(root)] == root && dir[len(root)] == '/' {
			return nil
		}
	}
	return protocol.ErrorDetail{
		Code: protocol.CodeInternal, Message: "jail runtime directory is not managed",
	}
}

func validateJailRef(ref string) error {
	if !jail.ValidName(ref) {
		return invalidBuildArgument("jail reference is invalid")
	}
	return nil
}

func validateOptionalJailID(id string) error {
	if id != "" && !jailIDPattern.MatchString(id) {
		return invalidBuildArgument("jail id is invalid")
	}
	return nil
}

func withJailLock(
	ctx context.Context, call *Call, keys []string, run func() (any, error),
) (any, error) {
	if call == nil || call.Framework == nil {
		return nil, errors.New("operation framework is unavailable")
	}
	locked := make([]string, len(keys))
	for index, key := range keys {
		locked[index] = "jail:" + key
	}
	unlock, err := call.Framework.Locks().Acquire(ctx, locked...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return run()
}

func jailOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, zfs.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "zfs resource already exists"}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "zfs resource is busy"}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "zfs operation is not permitted"}
	case errors.Is(err, jail.ErrInvalidParams), errors.Is(err, lifecycle.ErrInvalidOptions):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, jail.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, jail.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, jail.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: err.Error()}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "jail operation failed"}
	}
}
