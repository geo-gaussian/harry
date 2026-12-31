package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func buildJailTestServer(
	t *testing.T, seen *[]protocol.Request, params *BuildRunParams, runErr error,
) *Client {
	t.Helper()
	return pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		*seen = append(*seen, request)
		if runErr != nil && request.Operation == "build.run" {
			detail, _ := protocol.AsErrorDetail(runErr)
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
				Error: &detail,
			})
			return
		}
		switch request.Operation {
		case "build.run":
			_ = json.Unmarshal(request.Params, params)
			imageTestResponse(conn, request.ID, BuildRunResult{
				ExitCode: 7, Stdout: []byte("out"), Stderr: []byte("err"),
			})
		case "build.publish":
			imageTestResponse(conn, request.ID, BuildPublishResult{
				LayerDataset: "tank/harry/layers/x", Published: true,
			})
		case "build.cleanup":
			imageTestResponse(conn, request.ID, map[string]bool{})
		}
	})
}

func TestClientBuildJailOperations(t *testing.T) {
	if _, err := NewBuildJailClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	var seen []protocol.Request
	var params BuildRunParams
	client := buildJailTestServer(t, &seen, &params, nil)
	buildClient, err := NewBuildJailClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uid, gid := 1000, 1001
	spec := build.BuildJailSpec{
		ID: "a1b2c3d4e5", Name: "hp-build-a1b2c3d4e5", Path: "/ignored",
		WorkingDataset: "tank/harry/build/a1b2c3d4e5", DevfsRuleset: "4",
		Address: "10.0.0.2", NetworkCIDR: "10.50.0.0/24",
		Command: []string{"/bin/sh", "-c", "true"},
		Env:     map[string]string{"A": "1"}, WorkDir: "/work", UserID: &uid, GroupID: &gid,
		ResolverConfig: []byte("nameserver 127.0.0.1\n"),
	}
	result, err := buildClient.Run(ctx, spec)
	if err != nil || result.ExitCode != 7 || string(result.Stdout) != "out" ||
		string(result.Stderr) != "err" {
		t.Fatalf("Run = %+v, %v", result, err)
	}
	if params.WorkingDataset != spec.WorkingDataset || params.BuildID != spec.ID ||
		params.DevfsRuleset != spec.DevfsRuleset || params.Address != spec.Address ||
		params.NetworkCIDR != spec.NetworkCIDR ||
		len(params.Command) != 3 || params.Env["A"] != "1" || params.WorkDir != "/work" ||
		params.UserID == nil || *params.UserID != uid || params.GroupID == nil ||
		*params.GroupID != gid || string(params.ResolverConfig) != "nameserver 127.0.0.1\n" {
		t.Fatalf("params = %+v", params)
	}
	if result, err := buildClient.Run(ctx, build.BuildJailSpec{}); err == nil ||
		result.ExitCode != 0 {
		t.Fatal("Run accepted missing dataset")
	}
	if _, err := buildClient.Run(ctx, build.BuildJailSpec{WorkingDataset: "ds"}); err == nil {
		t.Fatal("Run accepted missing id")
	}
	if err := buildClient.Remove(ctx, "hp-build-a1b2c3d4e5"); err != nil {
		t.Fatalf("Remove = %v", err)
	}
	if err := buildClient.Remove(ctx, "other-name"); !errors.Is(err, jail.ErrInvalidParams) {
		t.Fatalf("invalid Remove = %v", err)
	}
	if err := buildClient.Remove(ctx, "hp-build-"); !errors.Is(err, jail.ErrInvalidParams) {
		t.Fatalf("blank Remove = %v", err)
	}
	if err := buildClient.Unmount(ctx, "/tank/dev"); err != nil {
		t.Fatalf("Unmount = %v", err)
	}
	publish, err := buildClient.Publish(ctx, build.PublishRequest{
		DatasetRoot: "tank/harry", WorkingDataset: "tank/harry/build/a1b2c3d4e5",
		LayerIdentity: "sha256:" + strings.Repeat("b", 64), Parent: "sha256:" + strings.Repeat("a", 64),
		Mode: "docker",
	})
	if err != nil || publish.LayerDataset != "tank/harry/layers/x" || !publish.Published {
		t.Fatalf("Publish = %+v, %v", publish, err)
	}
	if err := buildClient.Cleanup(ctx, build.CleanupRequest{
		BuildID: "a1b2c3d4e5", WorkingDataset: "tank/harry/build/a1b2c3d4e5",
		LayerDataset: "tank/harry/layers/x",
	}); err != nil {
		t.Fatalf("Cleanup = %v", err)
	}
	if len(seen) != 4 {
		t.Fatalf("operations = %d %+v", len(seen), seen)
	}
}

func TestClientBuildJailErrorMapping(t *testing.T) {
	ctx := context.Background()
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
	buildClient, _ := NewBuildJailClient(errorClient)
	if _, err := buildClient.Run(ctx, build.BuildJailSpec{
		WorkingDataset: "ds", ID: "id",
	}); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("mapped run error = %v", err)
	}
	if err := buildClient.Remove(ctx, "hp-build-a1b2c3d4e5"); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("mapped remove error = %v", err)
	}
	if _, err := buildClient.Publish(ctx, build.PublishRequest{}); !errors.Is(err, zfs.ErrExists) {
		t.Fatalf("mapped publish error = %v", err)
	}
	if err := buildClient.Cleanup(ctx, build.CleanupRequest{}); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("mapped cleanup error = %v", err)
	}
	runErrorClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad"},
		})
	})
	runError, _ := NewBuildJailClient(runErrorClient)
	if _, err := runError.Run(ctx, build.BuildJailSpec{
		WorkingDataset: "ds", ID: "id",
	}); !errors.Is(err, jail.ErrInvalidParams) {
		t.Fatalf("invalid run error = %v", err)
	}
	if err := mapBuildJailClientError(nil); err != nil {
		t.Fatalf("nil map = %v", err)
	}
	plain := errors.New("plain")
	if err := mapBuildJailClientError(plain); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapBuildJailClientError(unmapped); !errors.Is(err, unmapped) {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, jail.ErrInvalidParams},
		{protocol.CodeInvalidPath, jail.ErrInvalidParams},
		{protocol.CodePathEscape, jail.ErrInvalidParams},
		{protocol.CodeNotFound, jail.ErrNotFound},
		{protocol.CodeConflict, jail.ErrExists},
		{protocol.CodeUnauthorized, jail.ErrPermission},
	} {
		if err := mapBuildJailClientError(protocol.ErrorDetail{Code: tc.code, Message: "x"}); !errors.Is(err, tc.want) {
			t.Fatalf("map %s = %v", tc.code, err)
		}
	}
}
