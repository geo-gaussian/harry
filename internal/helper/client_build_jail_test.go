package helper

import (
	"bytes"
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
			writeStream := func(channel protocol.Channel, data []byte, seq uint64, eof bool) {
				writeProto(conn, protocol.StreamFrame{
					Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
					Stream: 1, Channel: channel, Seq: seq, Data: data, EOF: eof,
				})
			}
			writeStream(protocol.ChannelStdout, []byte("out"), 0, false)
			writeStream(protocol.ChannelStdout, nil, 1, true)
			writeStream(protocol.ChannelStderr, []byte("err"), 0, false)
			writeStream(protocol.ChannelStderr, nil, 1, true)
			imageTestResponse(conn, request.ID, BuildRunResult{ExitCode: 7})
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

func buildStreamFrame(
	request protocol.Request, stream uint32, channel protocol.Channel, seq uint64, data string, eof bool,
) protocol.StreamFrame {
	return protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
		Stream: stream, Channel: channel, Seq: seq, Data: []byte(data), EOF: eof,
	}
}

func TestClientBuildJailRunStreamsFramesAndCapture(t *testing.T) {
	t.Run("writer streaming", func(t *testing.T) {
		client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
			request, ok := readClientRequest(conn)
			if !ok {
				return
			}
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 0, "out", false))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 1, "put", false))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 2, "", true))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStderr, 0, "err", false))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStderr, 1, "", true))
			imageTestResponse(conn, request.ID, BuildRunResult{ExitCode: 4})
		})
		buildClient, _ := NewBuildJailClient(client)
		var stdout, stderr bytes.Buffer
		result, err := buildClient.Run(context.Background(), build.BuildJailSpec{
			WorkingDataset: "ds", ID: "id", Stdout: &stdout, Stderr: &stderr,
		})
		if err != nil || result.ExitCode != 4 || stdout.String() != "output" ||
			stderr.String() != "err" || result.Stdout != nil || result.Stderr != nil {
			t.Fatalf("Run = %+v, %v out=%q err=%q", result, err, stdout.String(), stderr.String())
		}
	})
	t.Run("bounded capture", func(t *testing.T) {
		payload := strings.Repeat("x", maxBuildRunClientOutput+100)
		client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
			request, ok := readClientRequest(conn)
			if !ok {
				return
			}
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 0, payload, false))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 1, "tail", false))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 2, "", true))
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStderr, 0, "", true))
			imageTestResponse(conn, request.ID, BuildRunResult{ExitCode: 0})
		})
		buildClient, _ := NewBuildJailClient(client)
		result, err := buildClient.Run(context.Background(), build.BuildJailSpec{
			WorkingDataset: "ds", ID: "id",
		})
		if err != nil || len(result.Stdout) != maxBuildRunClientOutput || result.Stderr != nil {
			t.Fatalf("captured Run = %+v, %v", result, err)
		}
	})
}

func TestClientBuildJailStreamValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		send func(net.Conn, protocol.Request)
	}{
		{"stream id", func(conn net.Conn, request protocol.Request) {
			writeProto(conn, buildStreamFrame(request, 2, protocol.ChannelStdout, 0, "x", false))
		}},
		{"channel", func(conn net.Conn, request protocol.Request) {
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdin, 0, "x", false))
		}},
		{"missing stdout EOF", func(conn net.Conn, request protocol.Request) {
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStderr, 0, "", true))
			imageTestResponse(conn, request.ID, BuildRunResult{})
		}},
		{"missing stderr EOF", func(conn net.Conn, request protocol.Request) {
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 0, "", true))
			imageTestResponse(conn, request.ID, BuildRunResult{})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
				if request, ok := readClientRequest(conn); ok {
					tc.send(conn, request)
				}
			})
			buildClient, _ := NewBuildJailClient(client)
			if _, err := buildClient.Run(ctx, build.BuildJailSpec{
				WorkingDataset: "ds", ID: "id",
			}); err == nil {
				t.Fatal("invalid build stream accepted")
			}
		})
	}
	t.Run("writer failure cancels", func(t *testing.T) {
		canceled := make(chan protocol.CancelFrame, 1)
		client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
			request, ok := readClientRequest(conn)
			if !ok {
				return
			}
			writeProto(conn, buildStreamFrame(request, 1, protocol.ChannelStdout, 0, "x", false))
			if message, err := readProto(conn); err == nil {
				if frame, ok := message.(protocol.CancelFrame); ok {
					canceled <- frame
				}
			}
		})
		buildClient, _ := NewBuildJailClient(client)
		_, err := buildClient.Run(ctx, build.BuildJailSpec{
			WorkingDataset: "ds", ID: "id", Stdout: &jailFailWriter{err: errors.New("closed stdout")},
		})
		if err == nil || !strings.Contains(err.Error(), "closed stdout") {
			t.Fatalf("writer failure = %v", err)
		}
		if frame := <-canceled; frame.ID == "" || frame.Stream != 1 {
			t.Fatalf("cancel frame = %+v", frame)
		}
	})
}
