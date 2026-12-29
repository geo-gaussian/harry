package ops

import (
	"context"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeZFS struct {
	helper.ZFSManager
	err error
}

func (f *fakeZFS) EnsureDataset(context.Context, string) (bool, error) { return true, f.err }
func (f *fakeZFS) Exists(context.Context, string) (bool, error)        { return true, f.err }
func (f *fakeZFS) List(context.Context) ([]string, error) {
	return []string{"zroot/harry", "zroot/harry2", "other", "zroot/harry/images"}, f.err
}
func (f *fakeZFS) Snapshot(context.Context, string, string) error { return f.err }
func (f *fakeZFS) SnapshotExists(context.Context, string, string) (bool, error) {
	return true, f.err
}
func (f *fakeZFS) ListSnapshots(context.Context, string) ([]string, error) {
	return []string{"base"}, f.err
}
func (f *fakeZFS) Clone(context.Context, string, string) error { return f.err }
func (f *fakeZFS) DiffEntries(context.Context, string, string) ([]zfs.DiffEntry, error) {
	return []zfs.DiffEntry{{Path: "/a", Kind: "added"}}, f.err
}
func (f *fakeZFS) Mount(context.Context, string) error          { return f.err }
func (f *fakeZFS) Unmount(context.Context, string, bool) error  { return f.err }
func (f *fakeZFS) Destroy(context.Context, string, bool) error  { return f.err }
func (f *fakeZFS) Rename(context.Context, string, string) error { return f.err }
func (f *fakeZFS) GetProperty(context.Context, string, string) (string, error) {
	return "value", f.err
}
func (f *fakeZFS) SetProperty(context.Context, string, string, string) error { return f.err }

func zfsRegistry(t *testing.T, backend helper.ZFSManager) *Registry {
	t.Helper()
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"zroot/harry"}
	handler, err := NewZFSHandler(backend)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(registry); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	return registry
}

func dispatchZFS(t *testing.T, registry *Registry, operation, params string) (any, error) {
	t.Helper()
	return registry.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest(operation, params))
}

func TestZFSHandlerRegistrationAndSuccess(t *testing.T) {
	if _, err := NewZFSHandler(nil); err == nil {
		t.Fatal("nil backend accepted")
	}
	var nilHandler *ZFSHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	var empty ZFSHandler
	if err := empty.Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := decodeCallParams(nil, &struct{}{}); err == nil {
		t.Fatal("nil call decoded")
	}
	if err := decodeCallParams(&Call{}, &struct{}{}); err == nil {
		t.Fatal("frameworkless call decoded")
	}
	registry := zfsRegistry(t, &fakeZFS{})
	requests := []struct {
		operation string
		params    string
	}{
		{"zfs.ensure_dataset", `{"name":"zroot/harry/images/img"}`},
		{"zfs.exists", `{"name":"zroot/harry"}`},
		{"zfs.list", `{}`},
		{"zfs.snapshot", `{"dataset":"zroot/harry","snapshot":"base"}`},
		{"zfs.snapshot_exists", `{"dataset":"zroot/harry","snapshot":"base"}`},
		{"zfs.list_snapshots", `{"dataset":"zroot/harry"}`},
		{"zfs.clone", `{"snapshot":"zroot/harry@base","target":"zroot/harry/clone"}`},
		{"zfs.diff", `{"snapshot":"zroot/harry@base","dataset":"zroot/harry/clone"}`},
		{"zfs.mount", `{"dataset":"zroot/harry"}`},
		{"zfs.unmount", `{"dataset":"zroot/harry","force":true}`},
		{"zfs.destroy", `{"dataset":"zroot/harry","recursive":true}`},
		{"zfs.rename", `{"from":"zroot/harry","to":"zroot/harry/renamed"}`},
		{"zfs.get_property", `{"dataset":"zroot/harry","key":"mounted"}`},
		{"zfs.set_property", `{"dataset":"zroot/harry","key":"harry:mode","value":"docker"}`},
	}
	for _, request := range requests {
		result, err := dispatchZFS(t, registry, request.operation, request.params)
		if err != nil {
			t.Fatalf("%s = %v", request.operation, err)
		}
		switch request.operation {
		case "zfs.ensure_dataset":
			if !result.(helper.ZFSEnsureDatasetResult).Created {
				t.Fatal("ensure created = false")
			}
		case "zfs.exists":
			if !result.(helper.ZFSExistsResult).Exists {
				t.Fatal("exists = false")
			}
		case "zfs.list":
			list := result.(helper.ZFSListResult).Datasets
			if len(list) != 2 || list[0] != "zroot/harry" || list[1] != "zroot/harry/images" {
				t.Fatalf("list = %v", list)
			}
		case "zfs.snapshot_exists":
			if !result.(helper.ZFSSnapshotExistsResult).Exists {
				t.Fatal("snapshot exists = false")
			}
		case "zfs.list_snapshots":
			if len(result.(helper.ZFSListSnapshotsResult).Snapshots) != 1 {
				t.Fatal("list snapshots mismatch")
			}
		case "zfs.diff":
			if len(result.(helper.ZFSDiffResult).Entries) != 1 {
				t.Fatal("diff mismatch")
			}
		case "zfs.get_property":
			if result.(helper.ZFSGetPropertyResult).Value != "value" {
				t.Fatal("property value mismatch")
			}
		}
	}
}

func TestZFSHandlerValidationAndErrors(t *testing.T) {
	registry := zfsRegistry(t, &fakeZFS{})
	invalid := []struct {
		operation string
		params    string
		code      protocol.ErrorCode
	}{
		{"zfs.exists", `{"name":"bad name"}`, protocol.CodeInvalidArgument},
		{"zfs.exists", `{"name":"zroot/harry//x"}`, protocol.CodeInvalidArgument},
		{"zfs.exists", `{"name":"other/dataset"}`, protocol.CodeUnauthorized},
		{"zfs.ensure_dataset", `{"name":"other"}`, protocol.CodeUnauthorized},
		{"zfs.ensure_dataset", `{"extra":true}`, protocol.CodeUnknownField},
		{"zfs.snapshot", `{"dataset":"zroot/harry","snapshot":"bad/name"}`, protocol.CodeInvalidArgument},
		{"zfs.snapshot", `{"dataset":"other","snapshot":"base"}`, protocol.CodeUnauthorized},
		{"zfs.snapshot_exists", `{"dataset":"zroot/harry","snapshot":""}`, protocol.CodeInvalidArgument},
		{"zfs.snapshot_exists", `{"dataset":"other","snapshot":"base"}`, protocol.CodeUnauthorized},
		{"zfs.list_snapshots", `{"dataset":"other"}`, protocol.CodeUnauthorized},
		{"zfs.clone", `{"snapshot":"no-at","target":"zroot/harry/x"}`, protocol.CodeInvalidArgument},
		{"zfs.clone", `{"snapshot":"a@b@c","target":"zroot/harry/x"}`, protocol.CodeInvalidArgument},
		{"zfs.clone", `{"snapshot":"other@base","target":"zroot/harry/x"}`, protocol.CodeUnauthorized},
		{"zfs.clone", `{"snapshot":"zroot/harry@base","target":"outside"}`, protocol.CodeUnauthorized},
		{"zfs.clone", `{"snapshot":"zroot/harry@bad/snap","target":"zroot/harry/x"}`, protocol.CodeInvalidArgument},
		{"zfs.diff", `{"snapshot":"no-at","dataset":"zroot/harry"}`, protocol.CodeInvalidArgument},
		{"zfs.diff", `{"snapshot":"zroot/harry@base","dataset":"other"}`, protocol.CodeUnauthorized},
		{"zfs.mount", `{"dataset":"other"}`, protocol.CodeUnauthorized},
		{"zfs.unmount", `{"dataset":"other"}`, protocol.CodeUnauthorized},
		{"zfs.destroy", `{"dataset":"other"}`, protocol.CodeUnauthorized},
		{"zfs.rename", `{"from":"other","to":"zroot/harry/x"}`, protocol.CodeUnauthorized},
		{"zfs.rename", `{"from":"zroot/harry/x","to":"other"}`, protocol.CodeUnauthorized},
		{"zfs.get_property", `{"dataset":"other","key":"mounted"}`, protocol.CodeUnauthorized},
		{"zfs.get_property", `{"dataset":"zroot/harry","key":"Bad Key"}`, protocol.CodeInvalidArgument},
		{"zfs.set_property", `{"dataset":"other","key":"harry:mode","value":"docker"}`, protocol.CodeUnauthorized},
		{"zfs.set_property", `{"dataset":"zroot/harry","key":"mountpoint","value":"/x"}`, protocol.CodeInvalidArgument},
		{
			"zfs.set_property", `{"dataset":"zroot/harry","key":"harry:mode","value":"bad value"}`,
			protocol.CodeInvalidArgument,
		},
		{"zfs.list", `{"unexpected":true}`, protocol.CodeUnknownField},
	}
	for _, tc := range invalid {
		_, err := dispatchZFS(t, registry, tc.operation, tc.params)
		detail, ok := protocol.AsErrorDetail(err)
		if !ok || detail.Code != tc.code {
			t.Fatalf("%s %s error = %v, want %s", tc.operation, tc.params, err, tc.code)
		}
	}
	for _, operation := range []string{
		"zfs.exists", "zfs.snapshot", "zfs.snapshot_exists", "zfs.list_snapshots",
		"zfs.clone", "zfs.diff", "zfs.mount", "zfs.unmount", "zfs.destroy",
		"zfs.rename", "zfs.get_property", "zfs.set_property",
	} {
		if _, err := dispatchZFS(t, registry, operation, `{"unexpected":true}`); err == nil {
			t.Fatalf("%s accepted unknown field", operation)
		}
	}
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"zroot/harry"}
	handler, _ := NewZFSHandler(&fakeZFS{})
	if _, err := handler.list(context.Background(), &Call{}); err == nil {
		t.Fatal("list accepted frameworkless call")
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{zfs.ErrNotFound, protocol.CodeNotFound},
		{zfs.ErrExists, protocol.CodeConflict},
		{zfs.ErrBusy, protocol.CodeBusy},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
		{protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}, protocol.CodeConflict},
	} {
		backend := &fakeZFS{err: tc.err}
		err := zfsOperationError(backend.err)
		detail, ok := protocol.AsErrorDetail(err)
		if !ok || detail.Code != tc.code {
			t.Fatalf("zfsOperationError(%v) = %v, want %s", tc.err, err, tc.code)
		}
	}
	generic := errors.New("generic")
	if err := zfsOperationError(generic); !errors.Is(err, generic) {
		t.Fatalf("generic error = %v", err)
	}
	errorRegistry := zfsRegistry(t, &fakeZFS{err: zfs.ErrNotFound})
	for _, request := range []struct{ operation, params string }{
		{"zfs.ensure_dataset", `{"name":"zroot/harry"}`},
		{"zfs.exists", `{"name":"zroot/harry"}`},
		{"zfs.list", `{}`},
		{"zfs.snapshot", `{"dataset":"zroot/harry","snapshot":"base"}`},
		{"zfs.snapshot_exists", `{"dataset":"zroot/harry","snapshot":"base"}`},
		{"zfs.list_snapshots", `{"dataset":"zroot/harry"}`},
		{"zfs.clone", `{"snapshot":"zroot/harry@base","target":"zroot/harry/x"}`},
		{"zfs.diff", `{"snapshot":"zroot/harry@base","dataset":"zroot/harry/x"}`},
		{"zfs.mount", `{"dataset":"zroot/harry"}`},
		{"zfs.unmount", `{"dataset":"zroot/harry"}`},
		{"zfs.destroy", `{"dataset":"zroot/harry"}`},
		{"zfs.rename", `{"from":"zroot/harry","to":"zroot/harry/renamed"}`},
		{"zfs.get_property", `{"dataset":"zroot/harry","key":"mounted"}`},
		{"zfs.set_property", `{"dataset":"zroot/harry","key":"harry:mode","value":"docker"}`},
	} {
		if _, err := dispatchZFS(t, errorRegistry, request.operation, request.params); err == nil {
			t.Fatalf("%s ignored backend error", request.operation)
		}
	}
}
