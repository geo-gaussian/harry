// Package zfs defines the dataset operations the domain services depend on.
//
// The concrete adapter calls zfs(8) through CommandRunner with separate
// arguments and returns the typed errors below so callers can choose between a
// retry and a failure.
package zfs

import (
	"context"
	"errors"
)

// Error classes reported by the ZFS adapter.
var (
	// ErrBusy reports that a dataset or snapshot is still in use.
	ErrBusy = errors.New("zfs resource is busy")
	// ErrExists reports that the dataset or snapshot already exists.
	ErrExists = errors.New("zfs resource already exists")
	// ErrNotFound reports that the dataset or snapshot does not exist.
	ErrNotFound = errors.New("zfs resource does not exist")
	// ErrPermission reports that the caller lacks the required privilege.
	ErrPermission = errors.New("zfs permission denied")
)

// Manager creates and inspects datasets and snapshots.
//
// The adapter owns no business rules: it does not decide which datasets to
// create, which snapshots to keep or how to react to a busy dataset.
type Manager interface {
	EnsureDataset(ctx context.Context, name string) (created bool, err error)
	Exists(ctx context.Context, name string) (bool, error)
	List(ctx context.Context) ([]string, error)
	Snapshot(ctx context.Context, dataset, snapshot string) error
	SnapshotExists(ctx context.Context, dataset, snapshot string) (bool, error)
	ListSnapshots(ctx context.Context, dataset string) ([]string, error)
	Clone(ctx context.Context, snapshot, target string) error
	Diff(ctx context.Context, snapshot, dataset string) ([]string, error)
	Mount(ctx context.Context, dataset string) error
	Unmount(ctx context.Context, dataset string, force bool) error
	Destroy(ctx context.Context, dataset string, recursive bool) error
	Rename(ctx context.Context, from, to string) error
	GetProperty(ctx context.Context, dataset, key string) (string, error)
	SetProperty(ctx context.Context, dataset, key, value string) error
}
