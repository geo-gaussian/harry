package ops

import (
	"context"
	"path"
	"strings"
	"unicode"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func (h *VolumeHandler) mount(ctx context.Context, call *Call) (any, error) {
	var params helper.VolumeMountParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if params.ValidateOnly {
		if params.Root != "" {
			if err := validateVolumeMountRoot(call, params.Root); err != nil {
				return nil, err
			}
		}
	} else if err := validateVolumeMountRoot(call, params.Root); err != nil {
		return nil, err
	}
	if err := validateVolumeMounts(call, params.DatasetRoot, params.Mounts); err != nil {
		return nil, err
	}
	if err := h.backend.ValidateMounts(ctx, call.Peer, params.Mounts); err != nil {
		return nil, volumeOperationError(err)
	}
	if params.ValidateOnly {
		return struct{}{}, nil
	}
	return withVolumeLock(ctx, call, []string{"mount:" + params.Root}, func() (any, error) {
		if err := h.backend.Mount(ctx, params.Root, params.Mounts); err != nil {
			return nil, volumeOperationError(err)
		}
		return struct{}{}, nil
	})
}

func (h *VolumeHandler) unmount(ctx context.Context, call *Call) (any, error) {
	var params helper.VolumeUnmountParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if err := validateVolumeMountRoot(call, params.Root); err != nil {
		return nil, err
	}
	return withVolumeLock(ctx, call, []string{"mount:" + params.Root}, func() (any, error) {
		if err := h.backend.Unmount(ctx, params.Root, params.Mounts); err != nil {
			return nil, volumeOperationError(err)
		}
		return struct{}{}, nil
	})
}

func validateVolumeMounts(call *Call, datasetRoot string, mounts []jail.Mount) error {
	file, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return volumeOperationError(err)
	}
	for _, mount := range mounts {
		switch mount.Type {
		case jail.MountTypeVolume:
			if mount.VolumeName == "" || mount.VolumeName != strings.TrimSpace(mount.VolumeName) ||
				strings.ContainsFunc(mount.VolumeName, unicode.IsControl) {
				return invalidBuildArgument("volume mount name is invalid")
			}
			index := findVolumeRecord(&file, "", mount.VolumeName)
			if index < 0 {
				return protocol.ErrorDetail{
					Code: protocol.CodeNotFound, Message: "mounted volume is not owned by the helper",
				}
			}
			if err := authorizeOwnerUID(call.Peer, file.Records[index].OwnerUID); err != nil {
				return err
			}
			_, expected, err := volumeDatasetPaths(datasetRoot, file.Records[index].Name)
			if err != nil {
				return volumeOperationError(err)
			}
			if mount.Source != expected {
				return invalidBuildArgument("volume mount source does not match the owned volume")
			}
		case jail.MountTypeBind:
			if mount.VolumeName != "" || mount.Anonymous {
				return invalidBuildArgument("bind mount must not carry volume fields")
			}
		default:
			return invalidBuildArgument("unsupported mount type")
		}
	}
	return nil
}

func validateVolumeMountRoot(call *Call, root string) error {
	if root == "" || !path.IsAbs(root) || path.Clean(root) != root || root == "/" ||
		strings.ContainsFunc(root, unicode.IsControl) {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "volume mount root is invalid"}
	}
	for _, managed := range call.Framework.Policy().Managed.Datasets {
		base := "/" + strings.TrimPrefix(managed, "/")
		if root == base || strings.HasPrefix(root, base+"/") {
			return nil
		}
	}
	return protocol.ErrorDetail{
		Code: protocol.CodeUnauthorized, Message: "volume mount root is not in a managed dataset",
	}
}
