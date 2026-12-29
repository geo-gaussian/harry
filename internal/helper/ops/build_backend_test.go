package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

type buildBackendZFS struct {
	*backendDatasets
	cloneErr  error
	getErrors map[string]error
}

func newBuildBackendZFS(root string) *buildBackendZFS {
	datasets := newBackendDatasets()
	datasets.defaultMountpoint = root
	return &buildBackendZFS{backendDatasets: datasets, getErrors: make(map[string]error)}
}

func (z *buildBackendZFS) Clone(ctx context.Context, snapshot, target string) error {
	if z.cloneErr != nil {
		return z.cloneErr
	}
	return z.backendDatasets.Clone(ctx, snapshot, target)
}

func (z *buildBackendZFS) GetProperty(ctx context.Context, dataset, key string) (string, error) {
	if err := z.getErrors[dataset+"|"+key]; err != nil {
		return "", err
	}
	return z.backendDatasets.GetProperty(ctx, dataset, key)
}

func currentBuildOwner(t *testing.T) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "owner-*")
	if err != nil {
		t.Fatal(err)
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := backendOwner(info)
	return fmt.Sprintf("%d:%d", uid, gid)
}

func TestBuildOperationsPrepareAndApplyDirectories(t *testing.T) {
	if _, err := newBuildOperations(nil); err == nil {
		t.Fatal("nil datasets accepted")
	}
	ctx := context.Background()
	root := t.TempDir()
	zfs := newBuildBackendZFS(root)
	zfs.snapshots["tank/harry/images/base@base"] = true
	operations, err := newBuildOperations(zfs)
	if err != nil {
		t.Fatal(err)
	}
	result, err := operations.Prepare(ctx, helper.BuildPrepareParams{
		DatasetRoot: "tank/harry", ParentSnapshot: "tank/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	})
	if err != nil || result.Dataset != "tank/harry/build/a1b2c3d4e5" || result.Mountpoint != root {
		t.Fatalf("Prepare = %+v, %v", result, err)
	}
	zfs.cloneErr = errors.New("clone failed")
	if _, err := operations.Prepare(ctx, helper.BuildPrepareParams{
		DatasetRoot: "tank/harry", ParentSnapshot: "tank/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	}); !errors.Is(err, zfs.cloneErr) {
		t.Fatalf("Prepare error = %v", err)
	}
	zfs.cloneErr = nil
	zfs.mounted["tank/harry/build/a1b2c3d4e5"] = "yes"
	if result, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: "tank/harry/build/a1b2c3d4e5", Kind: "VOLUME",
		Args: []string{"/vol/a", "/vol/b"},
	}, nil, t.TempDir()); err != nil || result.Digest != "" {
		t.Fatalf("Apply directories = %+v, %v", result, err)
	}
	for _, relative := range []string{"vol/a", "vol/b"} {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil || !info.IsDir() {
			t.Fatalf("directory %s = %v, %v", relative, info, err)
		}
	}
	if _, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: "tank/harry/build/a1b2c3d4e5", Kind: "WORKDIR", Args: []string{"/work"},
	}, nil, t.TempDir()); err != nil {
		t.Fatalf("Apply workdir = %v", err)
	}
	if _, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: "tank/harry/build/a1b2c3d4e5", Kind: "VOLUME", Args: []string{"relative"},
	}, nil, t.TempDir()); err == nil {
		t.Fatal("relative directory accepted")
	}
}

func TestBuildOperationsApplyCopyAddAndErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	zfs := newBuildBackendZFS(root)
	operations, _ := newBuildOperations(zfs)
	dataset := "tank/harry/build/a1b2c3d4e5"
	content := []byte("hello")
	owner := currentBuildOwner(t)
	ownerParts := strings.Split(owner, ":")
	manifest := helper.BuildApplyManifest{
		Sources: []helper.BuildApplySource{{
			Source: "ctx",
			Entries: []helper.BuildApplyEntry{
				{Path: "ctx", Type: string(build.EntryDir), Mode: 0o755},
				{Path: "ctx/hello", Type: string(build.EntryFile), Mode: 0o644,
					Size: int64(len(content)), Digest: buildDigest(content), FileID: 1},
				{Path: "ctx/link", Type: string(build.EntrySymlink), Mode: 0o777,
					LinkTarget: "hello"},
			},
		}},
		Passwd: []byte(fmt.Sprintf("app:x:%s:%s::/home/app:/bin/sh\n", ownerParts[0], ownerParts[1])),
		Group:  []byte(fmt.Sprintf("staff:x:%s:\n", ownerParts[1])),
	}
	stream := &buildFakeStream{data: map[uint32][]byte{
		buildManifestStream: mustBuildJSON(t, manifest), 2: content,
	}}
	result, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: dataset, Kind: "COPY", Mode: "docker", Line: 3,
		Args: []string{"ctx", "/dest"}, Chown: "app",
	}, stream, t.TempDir())
	if err != nil || result.Digest == "" {
		t.Fatalf("Apply COPY = %+v, %v", result, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "dest", "hello"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("copied data = %q, %v", data, err)
	}
	if link, err := os.Readlink(filepath.Join(root, "dest", "link")); err != nil || link != "hello" {
		t.Fatalf("copied symlink = %q, %v", link, err)
	}
	archive := backendArchive(t)
	addManifest := helper.BuildApplyManifest{Sources: []helper.BuildApplySource{{
		Source: "archive.tar",
		Entries: []helper.BuildApplyEntry{
			{Path: "archive.tar", Type: string(build.EntryFile), Mode: 0o644,
				Size: int64(len(archive)), Digest: buildDigest(archive), FileID: 1},
		},
	}}}
	addStream := &buildFakeStream{data: map[uint32][]byte{
		buildManifestStream: mustBuildJSON(t, addManifest), 2: archive,
	}}
	if _, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: dataset, Kind: "ADD", Mode: "bsd",
		Args: []string{"archive.tar", "/unpacked"}, Chown: owner,
	}, addStream, t.TempDir()); err != nil {
		t.Fatalf("Apply ADD error = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "unpacked", "file")); err != nil || string(data) != "data" {
		t.Fatalf("unpacked data = %q, %v", data, err)
	}
	failures := []struct {
		name   string
		params helper.BuildApplyParams
		stream helper.RequestStream
		temp   string
		code   protocol.ErrorCode
	}{
		{"kind", helper.BuildApplyParams{Dataset: dataset, Kind: "OTHER"}, stream, t.TempDir(),
			protocol.CodeInvalidArgument},
		{"mode", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "bad"}, stream,
			t.TempDir(), protocol.CodeInvalidArgument},
		{"stream", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "docker"},
			nil, t.TempDir(), protocol.CodeInternal},
		{"cache dir", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "docker",
			Args: []string{"ctx", "/dest"}}, stream, filepath.Join(t.TempDir(), "missing"),
			""},
		{"source", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "docker",
			Args: []string{"missing", "/dest"}}, stream, t.TempDir(), protocol.CodeInvalidArgument},
		{"directory", helper.BuildApplyParams{Dataset: dataset, Kind: "VOLUME",
			Args: []string{"relative"}}, nil, t.TempDir(), ""},
		{"manifest", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "docker",
			Args: []string{"ctx", "/dest"}}, &buildFakeStream{data: map[uint32][]byte{
			buildManifestStream: []byte("{")}}, t.TempDir(), protocol.CodeBadJSON},
		{"manifest entry", helper.BuildApplyParams{Dataset: dataset, Kind: "COPY", Mode: "docker",
			Args: []string{"ctx", "/dest"}}, &buildFakeStream{data: map[uint32][]byte{
			buildManifestStream: mustBuildJSON(t, helper.BuildApplyManifest{
				Sources: []helper.BuildApplySource{{Source: "ctx", Entries: []helper.BuildApplyEntry{{
					Path: "/bad", Type: string(build.EntryDir),
				}}}},
			})}}, t.TempDir(), protocol.CodeInvalidPath},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			_, err := operations.Apply(ctx, tc.params, tc.stream, tc.temp)
			if err == nil {
				t.Fatal("Apply returned no error")
			}
			if tc.code != "" {
				detail, ok := protocol.AsErrorDetail(err)
				if !ok || detail.Code != tc.code {
					t.Fatalf("Apply error = %v, want %s", err, tc.code)
				}
			}
		})
	}
	zfs.mounted[dataset] = "no"
	if _, err := operations.Apply(ctx, helper.BuildApplyParams{
		Dataset: dataset, Kind: "COPY", Mode: "docker", Args: []string{"ctx", "/dest"},
	}, stream, t.TempDir()); errorCodeOf(err) != protocol.CodeUnavailable {
		t.Fatalf("unmounted apply = %v", err)
	}
	zfs.mounted[dataset] = "yes"
}

func TestBuildWorkingRootErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dataset := "tank/harry/build/a1b2c3d4e5"
	boom := errors.New("boom")
	cases := []struct {
		name      string
		dataset   string
		configure func(*buildBackendZFS)
		code      protocol.ErrorCode
	}{
		{"blank", " ", func(*buildBackendZFS) {}, protocol.CodeInvalidArgument},
		{"mounted error", dataset, func(z *buildBackendZFS) {
			z.getErrors[dataset+"|mounted"] = boom
		}, ""},
		{"not mounted", dataset, func(z *buildBackendZFS) { z.mounted[dataset] = "no" },
			protocol.CodeUnavailable},
		{"mountpoint error", dataset, func(z *buildBackendZFS) {
			z.getErrors[dataset+"|mountpoint"] = boom
		}, ""},
		{"empty mountpoint", dataset, func(z *buildBackendZFS) { z.defaultMountpoint = "" },
			protocol.CodeInvalidPath},
		{"none mountpoint", dataset, func(z *buildBackendZFS) { z.defaultMountpoint = "none" },
			protocol.CodeInvalidPath},
		{"legacy mountpoint", dataset, func(z *buildBackendZFS) { z.defaultMountpoint = "legacy" },
			protocol.CodeInvalidPath},
		{"relative mountpoint", dataset, func(z *buildBackendZFS) { z.defaultMountpoint = "rel" },
			protocol.CodeInvalidPath},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := newBuildBackendZFS(root)
			tc.configure(local)
			ops, _ := newBuildOperations(local)
			_, err := ops.Apply(ctx, helper.BuildApplyParams{
				Dataset: tc.dataset, Kind: "VOLUME", Args: []string{"/x"},
			}, nil, t.TempDir())
			if err == nil {
				t.Fatal("Apply returned no error")
			}
			if tc.code != "" {
				detail, ok := protocol.AsErrorDetail(err)
				if !ok || detail.Code != tc.code {
					t.Fatalf("error = %v, want %s", err, tc.code)
				}
			}
		})
	}
}
