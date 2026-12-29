package ops

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var (
	datasetNamePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]*$`)
	snapshotNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]*$`)
	readPropertyPattern  = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{0,63}$`)
	setPropertyPattern   = regexp.MustCompile(`^harry:[a-z][a-z0-9_-]{0,63}$`)
	propertyValuePattern = regexp.MustCompile(`^[A-Za-z0-9_.:/@+-]{1,256}$`)
)

// ZFSHandler exposes closed typed ZFS operations confined to policy roots.
type ZFSHandler struct {
	datasets helper.ZFSManager
}

// NewZFSHandler validates the ZFS backend.
func NewZFSHandler(datasets helper.ZFSManager) (*ZFSHandler, error) {
	if datasets == nil {
		return nil, errors.New("zfs handler requires a dataset manager")
	}
	return &ZFSHandler{datasets: datasets}, nil
}

// Register adds every closed ZFS operation to registry.
func (z *ZFSHandler) Register(registry *Registry) error {
	if z == nil || z.datasets == nil {
		return errors.New("zfs handler is not configured")
	}
	handlers := map[string]Handler{
		"zfs.ensure_dataset":  HandlerFunc(z.ensureDataset),
		"zfs.exists":          HandlerFunc(z.exists),
		"zfs.list":            HandlerFunc(z.list),
		"zfs.snapshot":        HandlerFunc(z.snapshot),
		"zfs.snapshot_exists": HandlerFunc(z.snapshotExists),
		"zfs.list_snapshots":  HandlerFunc(z.listSnapshots),
		"zfs.clone":           HandlerFunc(z.clone),
		"zfs.diff":            HandlerFunc(z.diff),
		"zfs.mount":           HandlerFunc(z.mount),
		"zfs.unmount":         HandlerFunc(z.unmount),
		"zfs.destroy":         HandlerFunc(z.destroy),
		"zfs.rename":          HandlerFunc(z.rename),
		"zfs.get_property":    HandlerFunc(z.getProperty),
		"zfs.set_property":    HandlerFunc(z.setProperty),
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

func decodeCallParams(call *Call, target any) error {
	if call == nil || call.Framework == nil {
		return errors.New("operation framework is unavailable")
	}
	return call.Decode(target)
}

func validateDatasetName(name string) error {
	if !datasetNamePattern.MatchString(name) {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "dataset name is invalid"}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "dataset name is invalid"}
		}
	}
	return nil
}

func datasetManaged(policy *helper.Policy, name string) bool {
	for _, root := range policy.Managed.Datasets {
		if name == root || strings.HasPrefix(name, root+"/") {
			return true
		}
	}
	return false
}

func validateManagedDataset(call *Call, name string) error {
	if err := validateDatasetName(name); err != nil {
		return err
	}
	if !datasetManaged(call.Framework.Policy(), name) {
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "dataset is not in a managed root"}
	}
	return nil
}

func validateSnapshotName(name string) error {
	if !snapshotNamePattern.MatchString(name) {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "snapshot name is invalid"}
	}
	return nil
}

func validateSnapshotReference(call *Call, reference string) error {
	if strings.Count(reference, "@") != 1 {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "snapshot reference is invalid"}
	}
	parts := strings.SplitN(reference, "@", 2)
	if err := validateManagedDataset(call, parts[0]); err != nil {
		return err
	}
	return validateSnapshotName(parts[1])
}

func zfsOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "zfs resource does not exist"}
	case errors.Is(err, zfs.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "zfs resource already exists"}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "zfs resource is busy"}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "zfs operation is not permitted"}
	default:
		return err
	}
}

func (z *ZFSHandler) ensureDataset(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSEnsureDatasetParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Name); err != nil {
		return nil, err
	}
	created, err := z.datasets.EnsureDataset(ctx, params.Name)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	return helper.ZFSEnsureDatasetResult{Created: created}, nil
}

func (z *ZFSHandler) exists(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSExistsParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Name); err != nil {
		return nil, err
	}
	exists, err := z.datasets.Exists(ctx, params.Name)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	return helper.ZFSExistsResult{Exists: exists}, nil
}

func (z *ZFSHandler) list(ctx context.Context, call *Call) (any, error) {
	if call == nil || call.Framework == nil {
		return nil, errors.New("operation framework is unavailable")
	}
	if err := decodeCallParams(call, &struct{}{}); err != nil {
		return nil, err
	}
	names, err := z.datasets.List(ctx)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	visible := make([]string, 0, len(names))
	for _, name := range names {
		if datasetManaged(call.Framework.Policy(), name) {
			visible = append(visible, name)
		}
	}
	return helper.ZFSListResult{Datasets: visible}, nil
}

func (z *ZFSHandler) snapshot(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSSnapshotParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	if err := validateSnapshotName(params.Snapshot); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Snapshot(ctx, params.Dataset, params.Snapshot))
}

func (z *ZFSHandler) snapshotExists(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSSnapshotParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	if err := validateSnapshotName(params.Snapshot); err != nil {
		return nil, err
	}
	exists, err := z.datasets.SnapshotExists(ctx, params.Dataset, params.Snapshot)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	return helper.ZFSSnapshotExistsResult{Exists: exists}, nil
}

func (z *ZFSHandler) listSnapshots(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSListSnapshotsParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	snapshots, err := z.datasets.ListSnapshots(ctx, params.Dataset)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	return helper.ZFSListSnapshotsResult{Snapshots: snapshots}, nil
}

func (z *ZFSHandler) clone(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSCloneParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateSnapshotReference(call, params.Snapshot); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Target); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Clone(ctx, params.Snapshot, params.Target))
}

func (z *ZFSHandler) diff(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSDiffParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateSnapshotReference(call, params.Snapshot); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	entries, err := z.datasets.DiffEntries(ctx, params.Snapshot, params.Dataset)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	converted := make([]helper.ZFSDiffEntry, len(entries))
	for index, entry := range entries {
		converted[index] = helper.ZFSDiffEntry{Path: entry.Path, Kind: entry.Kind}
	}
	return helper.ZFSDiffResult{Entries: converted}, nil
}

func (z *ZFSHandler) mount(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSDatasetParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Mount(ctx, params.Dataset))
}

func (z *ZFSHandler) unmount(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSUnmountParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Unmount(ctx, params.Dataset, params.Force))
}

func (z *ZFSHandler) destroy(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSDestroyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Destroy(ctx, params.Dataset, params.Recursive))
}

func (z *ZFSHandler) rename(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSRenameParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.From); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.To); err != nil {
		return nil, err
	}
	return nil, zfsOperationError(z.datasets.Rename(ctx, params.From, params.To))
}

func (z *ZFSHandler) getProperty(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSGetPropertyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	if !readPropertyPattern.MatchString(params.Key) {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "zfs property key is invalid"}
	}
	value, err := z.datasets.GetProperty(ctx, params.Dataset, params.Key)
	if err != nil {
		return nil, zfsOperationError(err)
	}
	return helper.ZFSGetPropertyResult{Value: value}, nil
}

func (z *ZFSHandler) setProperty(ctx context.Context, call *Call) (any, error) {
	var params helper.ZFSSetPropertyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	if !setPropertyPattern.MatchString(params.Key) {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "zfs property key is not editable"}
	}
	if !propertyValuePattern.MatchString(params.Value) {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "zfs property value is invalid"}
	}
	return nil, zfsOperationError(z.datasets.SetProperty(ctx, params.Dataset, params.Key, params.Value))
}
