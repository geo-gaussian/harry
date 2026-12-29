package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidBuildID(t *testing.T) {
	if !ValidBuildID("a1b2c3d4e5") || ValidBuildID("A1B2C3D4E5") || ValidBuildID("short") {
		t.Fatal("ValidBuildID returned unexpected result")
	}
}

func TestPrepareWorkspaceSuccessAndValidation(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := PrepareWorkspace(cancelled, newFakeEngineZFS(), WorkspaceRequest{}); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled error = %v", err)
	}
	if _, err := PrepareWorkspace(ctx, nil, WorkspaceRequest{}); err == nil {
		t.Fatal("nil datasets accepted")
	}
	invalid := []WorkspaceRequest{
		{DatasetRoot: "/", ParentSnapshot: "zroot/harry@base", BuildID: "a1b2c3d4e5"},
		{DatasetRoot: "zroot/harry", ParentSnapshot: "zroot/harry@base", BuildID: "bad"},
		{DatasetRoot: "zroot/harry", ParentSnapshot: "missing-at", BuildID: "a1b2c3d4e5"},
		{DatasetRoot: "zroot/harry", ParentSnapshot: "@base", BuildID: "a1b2c3d4e5"},
		{DatasetRoot: "zroot/harry", ParentSnapshot: "dataset@", BuildID: "a1b2c3d4e5"},
		{DatasetRoot: "zroot/harry", ParentSnapshot: "a@b@c", BuildID: "a1b2c3d4e5"},
	}
	for _, request := range invalid {
		if _, err := PrepareWorkspace(ctx, newFakeEngineZFS(), request); err == nil {
			t.Fatalf("invalid request %+v accepted", request)
		}
	}
	zfs := newFakeEngineZFS()
	zfs.fail("ensure:zroot/harry/layers", errors.New("ensure failed"))
	if _, err := PrepareWorkspace(ctx, zfs, WorkspaceRequest{
		DatasetRoot: "zroot/harry", ParentSnapshot: "zroot/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	}); err == nil {
		t.Fatal("ensure error ignored")
	}
}

func TestPrepareWorkspaceWorkingTreeErrors(t *testing.T) {
	ctx := context.Background()
	request := WorkspaceRequest{
		DatasetRoot: "zroot/harry", ParentSnapshot: "zroot/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	}
	work := "zroot/harry/build/a1b2c3d4e5"
	t.Run("clone failure cleanup", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		zfs.fail("clone", errors.New("clone failed"))
		if _, err := PrepareWorkspace(ctx, zfs, request); err == nil ||
			!strings.Contains(err.Error(), "clone failed") {
			t.Fatalf("clone error = %v", err)
		}
	})
	t.Run("clone failure cleanup error", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		zfs.fail("clone", errors.New("clone failed"))
		zfs.fail("destroy", errors.New("destroy failed"))
		if _, err := PrepareWorkspace(ctx, zfs, request); err == nil ||
			!strings.Contains(err.Error(), "destroy failed") {
			t.Fatalf("cleanup join error = %v", err)
		}
	})
	t.Run("mount failure", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		zfs.fail("mount:"+work, errors.New("mount failed"))
		if _, err := PrepareWorkspace(ctx, zfs, request); err == nil ||
			!strings.Contains(err.Error(), "mount failed") {
			t.Fatalf("mount error = %v", err)
		}
	})
	t.Run("mountpoint error", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		zfs.onGetProperty = func(_ context.Context, dataset, key string) (string, error) {
			if dataset == work && key == "mountpoint" {
				return "", errors.New("property failed")
			}
			return "", nil
		}
		if _, err := PrepareWorkspace(ctx, zfs, request); err == nil ||
			!strings.Contains(err.Error(), "property failed") {
			t.Fatalf("mountpoint error = %v", err)
		}
	})
	t.Run("unusable mountpoint", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		zfs.onClone = func(_ context.Context, _, target string) error {
			zfs.setProperty(target, "mounted", "yes")
			zfs.setProperty(target, "mountpoint", "relative")
			return nil
		}
		if _, err := PrepareWorkspace(ctx, zfs, request); err == nil ||
			!strings.Contains(err.Error(), "unusable mountpoint") {
			t.Fatalf("unusable mountpoint error = %v", err)
		}
	})
	t.Run("success", func(t *testing.T) {
		zfs := newFakeEngineZFS()
		mountpoint := t.TempDir()
		zfs.onClone = func(_ context.Context, _, target string) error {
			zfs.setProperty(target, "mountpoint", mountpoint)
			return nil
		}
		workspace, err := PrepareWorkspace(ctx, zfs, request)
		if err != nil || workspace.Dataset != work || workspace.Mountpoint != mountpoint {
			t.Fatalf("workspace = %+v, %v", workspace, err)
		}
	})
}

func TestApplyDirectories(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := ApplyDirectories(ctx, ApplyOptions{DestinationRoot: root}, []string{"/a/b", "/c"}); err != nil {
		t.Fatalf("ApplyDirectories success = %v", err)
	}
	for _, relative := range []string{"a/b", "c"} {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil || !info.IsDir() {
			t.Fatalf("directory %s = %v, %v", relative, info, err)
		}
	}
	if err := ApplyDirectories(ctx, ApplyOptions{DestinationRoot: root}, nil); err != nil {
		t.Fatalf("empty paths = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := ApplyDirectories(cancelled, ApplyOptions{DestinationRoot: root}, nil); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled error = %v", err)
	}
	if err := ApplyDirectories(ctx, ApplyOptions{}, nil); err == nil {
		t.Fatal("empty root accepted")
	}
	oldAbsolute := absolutePath
	t.Cleanup(func() { absolutePath = oldAbsolute })
	absolutePath = func(string) (string, error) { return "", errors.New("absolute failed") }
	if err := ApplyDirectories(ctx, ApplyOptions{DestinationRoot: root}, nil); err == nil {
		t.Fatal("absolutePath error ignored")
	}
	absolutePath = oldAbsolute
	if err := ApplyDirectories(ctx, ApplyOptions{
		DestinationRoot: filepath.Join(root, "missing"),
	}, nil); err == nil {
		t.Fatal("missing root accepted")
	}
	if err := ApplyDirectories(ctx, ApplyOptions{DestinationRoot: root}, []string{"/new", "relative"}); err == nil {
		t.Fatal("relative path accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup left created directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyDirectories(ctx, ApplyOptions{DestinationRoot: root}, []string{"/file/child"}); err == nil {
		t.Fatal("nondirectory parent accepted")
	}
}
