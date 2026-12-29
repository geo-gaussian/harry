package helper

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// ZFSManager is the full ZFS seam implemented by the helper client.
type ZFSManager interface {
	zfs.Manager
	DiffEntries(ctx context.Context, snapshot, dataset string) ([]zfs.DiffEntry, error)
}

type ZFSEnsureDatasetParams struct {
	Name string `json:"name"`
}
type ZFSEnsureDatasetResult struct {
	Created bool `json:"created"`
}
type ZFSExistsParams struct {
	Name string `json:"name"`
}
type ZFSExistsResult struct {
	Exists bool `json:"exists"`
}
type ZFSListResult struct {
	Datasets []string `json:"datasets"`
}
type ZFSSnapshotParams struct {
	Dataset  string `json:"dataset"`
	Snapshot string `json:"snapshot"`
}
type ZFSSnapshotExistsResult struct {
	Exists bool `json:"exists"`
}
type ZFSListSnapshotsParams struct {
	Dataset string `json:"dataset"`
}
type ZFSListSnapshotsResult struct {
	Snapshots []string `json:"snapshots"`
}
type ZFSCloneParams struct {
	Snapshot string `json:"snapshot"`
	Target   string `json:"target"`
}
type ZFSDiffParams struct {
	Snapshot string `json:"snapshot"`
	Dataset  string `json:"dataset"`
}
type ZFSDiffEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}
type ZFSDiffResult struct {
	Entries []ZFSDiffEntry `json:"entries"`
}
type ZFSDatasetParams struct {
	Dataset string `json:"dataset"`
}
type ZFSUnmountParams struct {
	Dataset string `json:"dataset"`
	Force   bool   `json:"force"`
}
type ZFSDestroyParams struct {
	Dataset   string `json:"dataset"`
	Recursive bool   `json:"recursive"`
}
type ZFSRenameParams struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type ZFSGetPropertyParams struct {
	Dataset string `json:"dataset"`
	Key     string `json:"key"`
}
type ZFSGetPropertyResult struct {
	Value string `json:"value"`
}
type ZFSSetPropertyParams struct {
	Dataset string `json:"dataset"`
	Key     string `json:"key"`
	Value   string `json:"value"`
}

// ClientZFS sends typed ZFS operations to the helper.
type ClientZFS struct {
	client *Client
}

var _ ZFSManager = (*ClientZFS)(nil)

// NewZFSClient returns a helper-backed ZFS adapter.
func NewZFSClient(client *Client) (*ClientZFS, error) {
	if client == nil {
		return nil, errors.New("zfs client requires a helper client")
	}
	return &ClientZFS{client: client}, nil
}

func (z *ClientZFS) call(ctx context.Context, operation string, params any, result any) error {
	return mapZFSClientError(z.client.Call(ctx, CallOptions{Operation: operation, Params: params}, result))
}

func (z *ClientZFS) EnsureDataset(ctx context.Context, name string) (bool, error) {
	var result ZFSEnsureDatasetResult
	err := z.call(ctx, "zfs.ensure_dataset", ZFSEnsureDatasetParams{Name: name}, &result)
	return result.Created, err
}

func (z *ClientZFS) Exists(ctx context.Context, name string) (bool, error) {
	var result ZFSExistsResult
	err := z.call(ctx, "zfs.exists", ZFSExistsParams{Name: name}, &result)
	return result.Exists, err
}

func (z *ClientZFS) List(ctx context.Context) ([]string, error) {
	var result ZFSListResult
	err := z.call(ctx, "zfs.list", nil, &result)
	return result.Datasets, err
}

func (z *ClientZFS) Snapshot(ctx context.Context, dataset, snapshot string) error {
	return z.call(ctx, "zfs.snapshot", ZFSSnapshotParams{Dataset: dataset, Snapshot: snapshot}, nil)
}

func (z *ClientZFS) SnapshotExists(ctx context.Context, dataset, snapshot string) (bool, error) {
	var result ZFSSnapshotExistsResult
	err := z.call(ctx, "zfs.snapshot_exists", ZFSSnapshotParams{Dataset: dataset, Snapshot: snapshot}, &result)
	return result.Exists, err
}

func (z *ClientZFS) ListSnapshots(ctx context.Context, dataset string) ([]string, error) {
	var result ZFSListSnapshotsResult
	err := z.call(ctx, "zfs.list_snapshots", ZFSListSnapshotsParams{Dataset: dataset}, &result)
	return result.Snapshots, err
}

func (z *ClientZFS) Clone(ctx context.Context, snapshot, target string) error {
	return z.call(ctx, "zfs.clone", ZFSCloneParams{Snapshot: snapshot, Target: target}, nil)
}

func (z *ClientZFS) DiffEntries(ctx context.Context, snapshot, dataset string) ([]zfs.DiffEntry, error) {
	var result ZFSDiffResult
	if err := z.call(ctx, "zfs.diff", ZFSDiffParams{Snapshot: snapshot, Dataset: dataset}, &result); err != nil {
		return nil, err
	}
	entries := make([]zfs.DiffEntry, len(result.Entries))
	for index, entry := range result.Entries {
		entries[index] = zfs.DiffEntry{Path: entry.Path, Kind: entry.Kind}
	}
	return entries, nil
}

func (z *ClientZFS) Diff(ctx context.Context, snapshot, dataset string) ([]string, error) {
	entries, err := z.DiffEntries(ctx, snapshot, dataset)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(entries))
	for index, entry := range entries {
		paths[index] = entry.Path
	}
	return paths, nil
}

func (z *ClientZFS) Mount(ctx context.Context, dataset string) error {
	return z.call(ctx, "zfs.mount", ZFSDatasetParams{Dataset: dataset}, nil)
}

func (z *ClientZFS) Unmount(ctx context.Context, dataset string, force bool) error {
	return z.call(ctx, "zfs.unmount", ZFSUnmountParams{Dataset: dataset, Force: force}, nil)
}

func (z *ClientZFS) Destroy(ctx context.Context, dataset string, recursive bool) error {
	return z.call(ctx, "zfs.destroy", ZFSDestroyParams{Dataset: dataset, Recursive: recursive}, nil)
}

func (z *ClientZFS) Rename(ctx context.Context, from, to string) error {
	return z.call(ctx, "zfs.rename", ZFSRenameParams{From: from, To: to}, nil)
}

func (z *ClientZFS) GetProperty(ctx context.Context, dataset, key string) (string, error) {
	var result ZFSGetPropertyResult
	err := z.call(ctx, "zfs.get_property", ZFSGetPropertyParams{Dataset: dataset, Key: key}, &result)
	return result.Value, err
}

func (z *ClientZFS) SetProperty(ctx context.Context, dataset, key, value string) error {
	return z.call(ctx, "zfs.set_property", ZFSSetPropertyParams{Dataset: dataset, Key: key, Value: value}, nil)
}

func mapZFSClientError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeNotFound:
		return fmt.Errorf("%w: %w", zfs.ErrNotFound, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", zfs.ErrExists, detail)
	case protocol.CodeBusy:
		return fmt.Errorf("%w: %w", zfs.ErrBusy, detail)
	case protocol.CodeUnauthorized:
		return fmt.Errorf("%w: %w", zfs.ErrPermission, detail)
	default:
		return err
	}
}
