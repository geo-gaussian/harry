package ops

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var helperVolumeIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)

// VolumeHandler exposes closed typed volume and mount operations.
type VolumeHandler struct {
	backend volumeBackend
}

// NewVolumeHandler returns production volume operations rooted in the helper.
func NewVolumeHandler(commandRunner runner.CommandRunner) (*VolumeHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("volume handler requires a command runner")
	}
	return &VolumeHandler{backend: &volumeOperations{
		datasets: zfs.New(commandRunner),
		mounter:  volume.NewHostMounter(commandRunner),
		prober:   helper.NewSourceProber(),
	}}, nil
}

// Register adds every closed volume operation to registry.
func (h *VolumeHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("volume handler is not configured")
	}
	handlers := map[string]Handler{
		"volume.create":  HandlerFunc(h.create),
		"volume.remove":  HandlerFunc(h.remove),
		"volume.mount":   HandlerFunc(h.mount),
		"volume.unmount": HandlerFunc(h.unmount),
		"volume.prune":   HandlerFunc(h.prune),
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

func (h *VolumeHandler) create(ctx context.Context, call *Call) (any, error) {
	var params helper.VolumeCreateParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if params.Anonymous && params.Name != "" {
		return nil, invalidBuildArgument("anonymous volume must not specify a name")
	}
	if !params.Anonymous {
		if err := volume.ValidateCreateOptions(volume.CreateOptions{
			Name: params.Name, Driver: params.Driver, Labels: params.Labels, Options: params.Options,
		}); err != nil {
			return nil, volumeOperationError(err)
		}
	}
	return withVolumeLock(ctx, call, []string{"create"}, func() (any, error) {
		file, err := call.Framework.State().LoadOwnership()
		if err != nil {
			return nil, volumeOperationError(err)
		}
		existing := make([]jail.Volume, 0, len(file.Records))
		for _, record := range file.Records {
			if record.Kind == "volume" {
				existing = append(existing, jail.Volume{ID: record.ID, Name: record.Name})
			}
		}
		record, err := h.backend.Create(ctx, params, existing)
		if err != nil {
			return nil, volumeOperationError(err)
		}
		ownership, err := call.Framework.NewOwnership(
			call.Peer, "volume", record.ID, record.Name, "", "active",
		)
		if err != nil {
			return nil, volumeOperationError(errors.Join(err, h.backend.Destroy(ctx, record)))
		}
		if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
			return AddOwnership(file, ownership)
		}); err != nil {
			return nil, volumeOperationError(errors.Join(err, h.backend.Destroy(ctx, record)))
		}
		return helper.VolumeResult{Volume: record}, nil
	})
}

func (h *VolumeHandler) remove(ctx context.Context, call *Call) (any, error) {
	var params helper.VolumeRemoveParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if strings.TrimSpace(params.Ref) == "" || (params.ID != "" && !helperVolumeIDPattern.MatchString(params.ID)) {
		return nil, invalidBuildArgument("volume reference is invalid")
	}
	record, err := h.removeRecord(ctx, call, params.DatasetRoot, params.ID, params.Ref)
	if err != nil {
		return nil, volumeOperationError(err)
	}
	return helper.VolumeResult{Volume: record}, nil
}

func (h *VolumeHandler) prune(ctx context.Context, call *Call) (any, error) {
	var params helper.VolumePruneParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if len(params.Refs) == 0 {
		return nil, invalidBuildArgument("volume prune requires references")
	}
	for _, ref := range params.Refs {
		if strings.TrimSpace(ref) == "" || ref != strings.TrimSpace(ref) {
			return nil, invalidBuildArgument("volume prune reference is invalid")
		}
	}
	result := helper.VolumePruneResult{
		Removed: make([]jail.Volume, 0, len(params.Refs)),
		Failed:  make([]string, 0),
	}
	for _, ref := range params.Refs {
		record, err := h.removeRecord(ctx, call, params.DatasetRoot, "", ref)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			result.Failed = append(result.Failed, ref)
			continue
		}
		result.Removed = append(result.Removed, record)
	}
	return result, nil
}

func (h *VolumeHandler) removeRecord(
	ctx context.Context, call *Call, datasetRoot, id, ref string,
) (jail.Volume, error) {
	if err := ctx.Err(); err != nil {
		return jail.Volume{}, err
	}
	file, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return jail.Volume{}, err
	}
	index := findVolumeRecord(&file, id, ref)
	if index < 0 {
		return jail.Volume{}, protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "volume is not owned by the helper",
		}
	}
	if err := authorizeOwnerUID(call.Peer, file.Records[index].OwnerUID); err != nil {
		return jail.Volume{}, err
	}
	record := file.Records[index]
	volumeRecord, err := volumeRecordFromOwnership(datasetRoot, record)
	if err != nil {
		return jail.Volume{}, err
	}
	_, err = withVolumeLock(ctx, call, []string{record.ID}, func() (any, error) {
		if err := h.backend.Destroy(ctx, volumeRecord); err != nil {
			return nil, err
		}
		if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
			return RemoveOwnership(file, call.Peer, "volume", record.ID)
		}); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
	return volumeRecord, err
}

func withVolumeLock(
	ctx context.Context, call *Call, keys []string, run func() (any, error),
) (any, error) {
	if call == nil || call.Framework == nil {
		return nil, errors.New("operation framework is unavailable")
	}
	locked := make([]string, len(keys))
	for index, key := range keys {
		locked[index] = "volume:" + key
	}
	unlock, err := call.Framework.Locks().Acquire(ctx, locked...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return run()
}

func findVolumeRecord(file *helper.OwnershipFile, id, ref string) int {
	for index, record := range file.Records {
		if record.Kind != "volume" {
			continue
		}
		if id != "" && record.ID != id {
			continue
		}
		if ref != "" && record.Name != ref && record.ID != ref {
			continue
		}
		return index
	}
	return -1
}

func volumeRecordFromOwnership(root string, record helper.OwnershipRecord) (jail.Volume, error) {
	dataset, mountpoint, err := volumeDatasetPaths(root, record.Name)
	if err != nil {
		return jail.Volume{}, err
	}
	return jail.Volume{
		ID: record.ID, Name: record.Name, Driver: "local", Dataset: dataset,
		Mountpoint: mountpoint, Scope: "local", CreatedAt: record.CreatedAt,
	}, nil
}

func volumeDatasetPaths(root, name string) (string, string, error) {
	clean := strings.TrimRight(root, "/")
	encoded, err := encode.Encode(name)
	if err != nil {
		return "", "", fmt.Errorf("%w: volume name %q: %v", volume.ErrInvalidOptions, name, err)
	}
	dataset := clean + "/volumes/" + encoded
	return dataset, "/" + dataset, nil
}

func volumeOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, volume.ErrInvalidOptions), errors.Is(err, volume.ErrInvalidMount),
		errors.Is(err, volume.ErrAmbiguous), errors.Is(err, volume.ErrPruneConfirmationRequired):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, volume.ErrAlreadyExists), errors.Is(err, volume.ErrStorageExists),
		errors.Is(err, volume.ErrInUse):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, volume.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, volume.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: err.Error()}
	case errors.Is(err, volume.ErrUnavailable):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	case errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, zfs.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "zfs resource already exists"}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "zfs resource is busy"}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "zfs operation is not permitted"}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "volume operation failed"}
	}
}
