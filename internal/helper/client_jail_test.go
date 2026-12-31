package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func TestClientJailUnaryOperations(t *testing.T) {
	if _, err := NewJailClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	var requests []protocol.Request
	var startParams JailStartParams
	var stopParams JailStopParams
	var renameParams JailRenameParams
	var removeParams JailRefParams
	server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		requests = append(requests, request)
		switch request.Operation {
		case "jail.start":
			_ = json.Unmarshal(request.Params, &startParams)
			imageTestResponse(conn, request.ID, JailStartResult{JID: 7})
		case "jail.list":
			imageTestResponse(conn, request.ID, JailListResult{Jails: []jail.Runtime{
				{JID: 7, Name: "demo", Path: "/path", IP: "10.0.0.2"},
			}})
		case "jail.stop":
			stopParams = JailStopParams{}
			_ = json.Unmarshal(request.Params, &stopParams)
			writeProto(conn, response(request.ID, `{}`))
		case "jail.rename":
			_ = json.Unmarshal(request.Params, &renameParams)
			writeProto(conn, response(request.ID, `{}`))
		case "jail.remove":
			_ = json.Unmarshal(request.Params, &removeParams)
			writeProto(conn, response(request.ID, `{}`))
		}
	})
	client, err := NewJailClient(server)
	if err != nil {
		t.Fatal(err)
	}
	if !client.OwnsJailConfig() || client.Unmount(context.Background(), "/x") != nil {
		t.Fatal("config ownership or unmount default is wrong")
	}
	ctx := context.Background()
	uid, gid := 1000, 1001
	pid := &uid
	gidPtr := &gid
	jid, err := client.Start(ctx, jail.Params{
		ID: "a1b2c3d4e5", Name: "demo", Dataset: "tank/harry/jails/a1b2c3d4e5",
		Path: "/ignored", Hostname: "demo-host", IP4Addr: "10.0.0.2",
		NetworkMode:  jail.NetworkModeVNET,
		DevfsRuleset: "10", RuntimeMode: jail.RuntimeEntryPoint,
		Command: []string{"/bin/sh"}, Env: map[string]string{"A": "1"},
		WorkDir: "/work", UserID: pid, GroupID: gidPtr,
		Allow:        []string{"raw_sockets"},
		Capabilities: []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm},
		Attach:       true, ConfigPath: "/ignored.conf",
		PublishedPorts: true, PrimaryNetworkID: "abcdef0123", LogPath: "",
	})
	if err != nil || jid != 7 {
		t.Fatalf("Start = %d, %v", jid, err)
	}
	if startParams.Dataset != "tank/harry/jails/a1b2c3d4e5" || startParams.Hostname != "demo-host" ||
		startParams.Address != "10.0.0.2" || startParams.NetworkMode != jail.NetworkModeVNET ||
		startParams.DevfsRuleset != "10" ||
		startParams.UserID == nil || *startParams.UserID != uid || startParams.GroupID == nil ||
		*startParams.GroupID != gid || startParams.Allow[0] != "raw_sockets" ||
		len(startParams.Capabilities) != 2 ||
		startParams.Capabilities[0] != jail.CapabilitySysVMsg ||
		startParams.Capabilities[1] != jail.CapabilitySysVShm || !startParams.Attach ||
		!startParams.PublishedPorts || startParams.PrimaryNetworkID != "abcdef0123" {
		t.Fatalf("start params = %+v", startParams)
	}
	list, err := client.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "demo" || list[0].JID != 7 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := client.Stop(ctx, "demo", "SIGTERM", 1500*time.Millisecond); err != nil ||
		stopParams.Ref != "demo" || stopParams.Signal != "SIGTERM" || stopParams.TimeoutMS != 1500 {
		t.Fatalf("Stop = %v params=%+v", err, stopParams)
	}
	if err := client.Stop(ctx, "demo", "", 0); err != nil || stopParams.TimeoutMS != 0 {
		t.Fatalf("Stop zero timeout = %v params=%+v", err, stopParams)
	}
	if err := client.Stop(ctx, "demo", "", -time.Second); err != nil || stopParams.TimeoutMS != 0 {
		t.Fatalf("Stop negative timeout = %v params=%+v", err, stopParams)
	}
	if err := client.Rename(ctx, "demo", "renamed"); err != nil || renameParams.NewName != "renamed" {
		t.Fatalf("Rename = %v params=%+v", err, renameParams)
	}
	if err := client.Remove(ctx, "renamed"); err != nil || removeParams.Ref != "renamed" {
		t.Fatalf("Remove = %v params=%+v", err, removeParams)
	}
	if len(requests) != 7 {
		t.Fatalf("requests = %d %+v", len(requests), requests)
	}
}

func TestClientJailStartLogFailuresAndNilClient(t *testing.T) {
	client, _ := NewJailClient(pipeClient(t, ClientOptions{}, func(net.Conn) {}))
	ctx := context.Background()
	blockingFile := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Start(ctx, jail.Params{LogPath: filepath.Join(blockingFile, "log")}); err == nil {
		t.Fatal("log directory failure ignored")
	}
	if _, err := client.Start(ctx, jail.Params{LogPath: t.TempDir()}); err == nil {
		t.Fatal("log open failure ignored")
	}
	var nilClient *ClientJail
	if _, err := nilClient.List(ctx); err == nil {
		t.Fatal("nil List succeeded")
	}
	empty := &ClientJail{}
	if _, err := empty.Start(ctx, jail.Params{}); err == nil {
		t.Fatal("empty Start succeeded")
	}
	if err := empty.Stop(ctx, "x", "", 0); err == nil {
		t.Fatal("empty Stop succeeded")
	}
	if err := empty.Rename(ctx, "x", "y"); err == nil {
		t.Fatal("empty Rename succeeded")
	}
	if err := empty.Remove(ctx, "x"); err == nil {
		t.Fatal("empty Remove succeeded")
	}
}

func TestClientJailErrorMapping(t *testing.T) {
	if mapJailClientError(nil) != nil {
		t.Fatal("nil map failed")
	}
	plain := errors.New("plain")
	if err := mapJailClientError(plain); !errors.Is(err, plain) {
		t.Fatalf("plain map = %v", err)
	}
	internal := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapJailClientError(internal); !errors.Is(err, internal) {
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
		{protocol.CodeNotOwner, jail.ErrPermission},
	} {
		if err := mapJailClientError(protocol.ErrorDetail{Code: tc.code, Message: "x"}); !errors.Is(err, tc.want) {
			t.Fatalf("map %s = %v", tc.code, err)
		}
	}
	errorClient, _ := NewJailClient(pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
		})
	}))
	ctx := context.Background()
	if _, err := errorClient.Start(ctx, jail.Params{}); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Start mapped error = %v", err)
	}
	if _, err := errorClient.List(ctx); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("List mapped error = %v", err)
	}
	if err := errorClient.Stop(ctx, "x", "", 0); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Stop mapped error = %v", err)
	}
	if err := errorClient.Rename(ctx, "x", "y"); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Rename mapped error = %v", err)
	}
	if err := errorClient.Remove(ctx, "x"); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Remove mapped error = %v", err)
	}
}
