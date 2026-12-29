package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeBuildContextReader struct {
	entries    map[string][]build.ContextEntry
	resolveErr error
	openFiles  map[string]io.ReadCloser
	openErr    error
	opened     []string
}

func (r *fakeBuildContextReader) Resolve(sources, _ []string) ([]build.ContextEntry, error) {
	if r.resolveErr != nil {
		return nil, r.resolveErr
	}
	result := make([]build.ContextEntry, 0)
	for _, source := range sources {
		result = append(result, r.entries[source]...)
	}
	return result, nil
}

func (r *fakeBuildContextReader) Open(entry build.ContextEntry) (io.ReadCloser, error) {
	r.opened = append(r.opened, entry.Path)
	if r.openErr != nil {
		return nil, r.openErr
	}
	if file := r.openFiles[entry.Path]; file != nil {
		return file, nil
	}
	return io.NopCloser(strings.NewReader("default")), nil
}

type closeErrorBuildFile struct {
	io.Reader
	closeErr error
}

func (f closeErrorBuildFile) Close() error { return f.closeErr }

func buildTestServer(t *testing.T, manifest *BuildApplyManifest, files map[uint32][]byte,
	requests *[]protocol.Request, params *BuildApplyParams) *Client {
	t.Helper()
	return pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		*requests = append(*requests, request)
		if request.Operation == "build.prepare" {
			imageTestResponse(conn, request.ID, BuildPrepareResult{
				Dataset: "zroot/harry/build/a1b2c3d4e5", Mountpoint: "/zroot/harry/build/a1b2c3d4e5",
			})
			return
		}
		if request.Operation == "build.apply" {
			_ = json.Unmarshal(request.Params, params)
			if params.Kind == "VOLUME" {
				imageTestResponse(conn, request.ID, BuildApplyResult{})
				return
			}
			var data bytes.Buffer
			for {
				message, err := readProto(conn)
				if err != nil {
					return
				}
				frame, ok := message.(protocol.StreamFrame)
				if !ok || frame.Stream != 1 || frame.Channel != protocol.ChannelData {
					return
				}
				data.Write(frame.Data)
				if frame.EOF {
					break
				}
			}
			decoded := BuildApplyManifest{}
			if err := json.Unmarshal(data.Bytes(), &decoded); err != nil {
				return
			}
			if manifest != nil {
				*manifest = decoded
			}
			ids := make([]uint32, 0)
			seen := make(map[uint32]bool)
			for _, source := range decoded.Sources {
				for _, entry := range source.Entries {
					if entry.FileID != 0 && !seen[entry.FileID] {
						seen[entry.FileID] = true
						ids = append(ids, entry.FileID)
					}
				}
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, id := range ids {
				var content bytes.Buffer
				for {
					message, err := readProto(conn)
					if err != nil {
						return
					}
					frame, ok := message.(protocol.StreamFrame)
					if !ok || frame.Stream != id+1 || frame.Channel != protocol.ChannelData {
						return
					}
					content.Write(frame.Data)
					if frame.EOF {
						break
					}
				}
				if files != nil {
					files[id] = content.Bytes()
				}
			}
			imageTestResponse(conn, request.ID, BuildApplyResult{
				Digest: "sha256:digest", Warnings: []string{"warning"},
			})
		}
	})
}

func TestClientBuildPrepareAndDirectories(t *testing.T) {
	if _, err := NewBuildClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	var requests []protocol.Request
	var params BuildApplyParams
	client := buildTestServer(t, nil, nil, &requests, &params)
	buildClient, err := NewBuildClient(client)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := buildClient.PrepareWorkspace(context.Background(), build.WorkspaceRequest{
		DatasetRoot: "zroot/harry", ParentSnapshot: "zroot/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	})
	if err != nil || workspace.Dataset != "zroot/harry/build/a1b2c3d4e5" ||
		workspace.Mountpoint != "/zroot/harry/build/a1b2c3d4e5" {
		t.Fatalf("PrepareWorkspace = %+v, %v", workspace, err)
	}
	if err := buildClient.EnsureDirectories(context.Background(),
		build.ApplyOptions{WorkingDataset: "zroot/harry/build/a1b2c3d4e5"},
		[]string{"/app", "/data"}); err != nil {
		t.Fatalf("EnsureDirectories error = %v", err)
	}
	if params.Kind != "VOLUME" || strings.Join(params.Args, ",") != "/app,/data" {
		t.Fatalf("directory params = %+v", params)
	}
	if len(requests) != 2 || requests[0].Operation != "build.prepare" {
		t.Fatalf("requests = %+v", requests)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := buildClient.EnsureDirectories(cancelled,
		build.ApplyOptions{WorkingDataset: "ds"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled directories = %v", err)
	}
	if err := buildClient.EnsureDirectories(context.Background(), build.ApplyOptions{}, nil); err == nil {
		t.Fatal("empty working dataset accepted")
	}
}

func TestClientBuildApplyCopyAddStreams(t *testing.T) {
	var manifest BuildApplyManifest
	files := map[uint32][]byte{}
	var requests []protocol.Request
	var params BuildApplyParams
	client := buildTestServer(t, &manifest, files, &requests, &params)
	buildClient, _ := NewBuildClient(client)
	reader := &fakeBuildContextReader{
		entries: map[string][]build.ContextEntry{
			"a": {
				{Path: "a", Type: build.EntryDir, Mode: 0o755},
				{Path: "a/file", Type: build.EntryFile, Mode: 0o644, Size: 3, Digest: "sha256:d"},
				{Path: "a/link", Type: build.EntrySymlink, Mode: 0o777, LinkTarget: "file"},
			},
			"dup": {
				{Path: "a/file", Type: build.EntryFile, Mode: 0o644, Size: 3, Digest: "sha256:d"},
			},
		},
		openFiles: map[string]io.ReadCloser{
			"a/file": io.NopCloser(strings.NewReader("abc")),
		},
	}
	options := build.ApplyOptions{
		WorkingDataset: "zroot/harry/build/a1b2c3d4e5", Mode: jailfile.ModeDocker,
		Passwd: []byte("passwd"), Group: []byte("group"),
	}
	instruction := jailfile.Instruction{
		Kind: "COPY", Line: 4, Args: []string{"a", "dup", "/dest"},
		Modifiers: jailfile.Modifiers{Chown: "1:2", Chmod: "0644", Exclude: []string{"*.tmp"}},
	}
	result, err := buildClient.ApplyCopy(context.Background(), reader, instruction, options)
	if err != nil || result.Digest != "sha256:digest" || len(result.Warnings) != 1 ||
		result.Warnings[0] != "warning" {
		t.Fatalf("ApplyCopy = %+v, %v", result, err)
	}
	if len(manifest.Sources) != 2 || manifest.Sources[0].Source != "a" ||
		manifest.Sources[1].Source != "dup" || !bytes.Equal(manifest.Passwd, []byte("passwd")) ||
		!bytes.Equal(manifest.Group, []byte("group")) {
		t.Fatalf("manifest = %+v", manifest)
	}
	if len(files) != 1 || string(files[1]) != "abc" ||
		manifest.Sources[0].Entries[1].FileID != 1 ||
		manifest.Sources[1].Entries[0].FileID != 1 {
		t.Fatalf("files = %+v manifest=%+v", files, manifest)
	}
	if params.Dataset != options.WorkingDataset || params.Kind != "COPY" ||
		params.Line != 4 || params.Chown != "1:2" || params.Chmod != "0644" ||
		strings.Join(params.Exclude, ",") != "*.tmp" {
		t.Fatalf("params = %+v", params)
	}
	if _, err := buildClient.ApplyCopy(context.Background(), reader,
		jailfile.Instruction{Kind: "ADD", Args: []string{"/src", "/dest"}}, options); err == nil {
		t.Fatal("ApplyCopy accepted ADD")
	}
	if _, err := buildClient.ApplyAdd(context.Background(), reader,
		jailfile.Instruction{Kind: "COPY", Args: []string{"/src", "/dest"}}, options); err == nil {
		t.Fatal("ApplyAdd accepted COPY")
	}
	reader.entries["a"] = []build.ContextEntry{{Path: "a/add", Type: build.EntryFile, Size: 2}}
	reader.openFiles["a/add"] = io.NopCloser(strings.NewReader("ad"))
	if _, err := buildClient.ApplyAdd(context.Background(), reader, jailfile.Instruction{
		Kind: "ADD", Args: []string{"a", "/dest"},
	}, options); err != nil {
		t.Fatalf("ApplyAdd error = %v", err)
	}
}

func TestClientBuildApplyValidationAndFailures(t *testing.T) {
	ctx := context.Background()
	var requests []protocol.Request
	var params BuildApplyParams
	client := buildTestServer(t, nil, nil, &requests, &params)
	buildClient, _ := NewBuildClient(client)
	options := build.ApplyOptions{WorkingDataset: "zroot/harry/build/a1b2c3d4e5"}
	instruction := jailfile.Instruction{Kind: "COPY", Args: []string{"src", "/dest"}}
	reader := &fakeBuildContextReader{}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := buildClient.ApplyCopy(cancelled, reader, instruction, options); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled apply = %v", err)
	}
	if _, err := buildClient.ApplyCopy(ctx, nil, instruction, options); err == nil {
		t.Fatal("nil reader accepted")
	}
	if _, err := buildClient.ApplyCopy(ctx, reader, instruction, build.ApplyOptions{}); err == nil {
		t.Fatal("empty dataset accepted")
	}
	reader.resolveErr = errors.New("resolve failed")
	if _, err := buildClient.ApplyCopy(ctx, reader, instruction, options); !errors.Is(
		err, reader.resolveErr,
	) {
		t.Fatalf("resolve error = %v", err)
	}
	reader.resolveErr = nil
	reader.entries = map[string][]build.ContextEntry{
		"src": {{Path: "src", Type: build.EntryFile, Size: 1}},
	}
	reader.openErr = errors.New("open failed")
	if _, err := buildClient.ApplyCopy(ctx, reader, instruction, options); !errors.Is(
		err, reader.openErr,
	) {
		t.Fatalf("open error = %v", err)
	}
	reader.openErr = nil
	reader.openFiles = map[string]io.ReadCloser{
		"src": closeErrorBuildFile{Reader: strings.NewReader("x"), closeErr: errors.New("close failed")},
	}
	if _, err := buildClient.ApplyCopy(ctx, reader, instruction, options); err == nil ||
		!strings.Contains(err.Error(), "close failed") {
		t.Fatalf("close error = %v", err)
	}
	reader.openFiles = map[string]io.ReadCloser{
		"src": io.NopCloser(failingImageReader{err: errors.New("read failed")}),
	}
	if _, err := buildClient.ApplyCopy(ctx, reader, instruction, options); err == nil ||
		!strings.Contains(err.Error(), "read failed") {
		t.Fatalf("read error = %v", err)
	}
	errorClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
		})
	})
	errorBuild, _ := NewBuildClient(errorClient)
	if _, err := errorBuild.PrepareWorkspace(ctx, build.WorkspaceRequest{}); !errors.Is(err, zfs.ErrExists) {
		t.Fatalf("mapped prepare error = %v", err)
	}
	reader.openFiles = nil
	reader.entries = nil
	if _, err := errorBuild.ApplyCopy(ctx, reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"/dest"},
	}, options); !errors.Is(err, zfs.ErrExists) {
		t.Fatalf("mapped apply error = %v", err)
	}
	if err := errorBuild.EnsureDirectories(ctx, options, nil); !errors.Is(err, zfs.ErrExists) {
		t.Fatalf("mapped directory error = %v", err)
	}
	if _, err := errorBuild.ApplyCopy(ctx, reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"/dest"},
	}, options); err == nil {
		t.Fatal("receive error ignored")
	}
	if _, err := errorBuild.ApplyCopy(ctx, reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"/dest"},
	}, options); err == nil {
		t.Fatal("receive error ignored")
	}
	missingClient, _ := NewClient(ClientOptions{SocketPath: filepath.Join(t.TempDir(), "missing.sock")})
	missingBuild, _ := NewBuildClient(missingClient)
	if _, err := missingBuild.ApplyCopy(ctx, reader, instruction, options); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("open error = %v", err)
	}
	dropClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		for {
			message, err := readProto(conn)
			if err != nil {
				return
			}
			frame, ok := message.(protocol.StreamFrame)
			if !ok || frame.ID != request.ID || frame.Stream != 1 || !frame.EOF {
				continue
			}
			return
		}
	})
	dropBuild, _ := NewBuildClient(dropClient)
	reader.entries = map[string][]build.ContextEntry{
		"src": {{Path: "src", Type: build.EntryFile, Size: 1}},
	}
	reader.openFiles = map[string]io.ReadCloser{"src": io.NopCloser(strings.NewReader("x"))}
	if _, err := dropBuild.ApplyCopy(ctx, reader, instruction, options); err == nil {
		t.Fatal("dropped connection error ignored")
	}
	if err := mapBuildClientError(nil); err != nil {
		t.Fatalf("nil map = %v", err)
	}
	plain := errors.New("plain")
	if err := mapBuildClientError(plain); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapBuildClientError(unmapped); !errors.Is(err, unmapped) {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeNotFound, zfs.ErrNotFound},
		{protocol.CodeConflict, zfs.ErrExists},
		{protocol.CodeBusy, zfs.ErrBusy},
		{protocol.CodeUnauthorized, zfs.ErrPermission},
	} {
		if err := mapBuildClientError(protocol.ErrorDetail{Code: tc.code, Message: "x"}); !errors.Is(err, tc.want) {
			t.Fatalf("map %s = %v", tc.code, err)
		}
	}
	closed := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		_, _ = readClientRequest(conn)
	})
	closedBuild, _ := NewBuildClient(closed)
	if err := closedBuild.EnsureDirectories(ctx, options, nil); err == nil {
		t.Fatal("closed helper call succeeded")
	}
}
