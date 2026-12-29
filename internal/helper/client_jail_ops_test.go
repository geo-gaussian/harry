package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
)

func TestClientJailAttachTopPauseWaitAndPrune(t *testing.T) {
	ctx := context.Background()
	var attachParams JailAttachParams
	var topParams JailTopParams
	var pauseRef, unpauseRef string
	var waitParams JailWaitParams
	var pruneParams JailPruneParams
	server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		switch request.Operation {
		case "jail.attach":
			attachParams = JailAttachParams{}
			_ = json.Unmarshal(request.Params, &attachParams)
			if _, err := readJailStdin(conn); err != nil {
				return
			}
			writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "shell", false)
			writeJailStreamFrame(conn, request.ID, protocol.ChannelStderr, 0, "warning", false)
			writeProto(conn, response(request.ID, `{"exit_code":3}`))
		case "jail.top":
			topParams = JailTopParams{}
			_ = json.Unmarshal(request.Params, &topParams)
			writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "", false)
			writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 1, "pid", false)
			writeProto(conn, response(request.ID, `{"exit_code":2,"stderr":"warn"}`))
		case "jail.pause":
			var params JailRefParams
			_ = json.Unmarshal(request.Params, &params)
			pauseRef = params.Ref
			writeProto(conn, response(request.ID, `{}`))
		case "jail.unpause":
			var params JailRefParams
			_ = json.Unmarshal(request.Params, &params)
			unpauseRef = params.Ref
			writeProto(conn, response(request.ID, `{}`))
		case "jail.wait":
			waitParams = JailWaitParams{}
			_ = json.Unmarshal(request.Params, &waitParams)
			writeProto(conn, response(request.ID, `{"exit_code":6}`))
		case "jail.prune":
			_ = json.Unmarshal(request.Params, &pruneParams)
			writeProto(conn, response(request.ID, `{"removed":["a"],"failed":["b"]}`))
		}
	})
	client, _ := NewJailClient(server)
	var stdin, stdout, stderr bytes.Buffer
	stdin.WriteString("input")
	client.stdin, client.stdout, client.stderr = &stdin, &stdout, &stderr
	code, err := client.AttachShell(ctx, "demo", false, nil, nil, nil)
	if err != nil || code != 3 || stdout.String() != "shell" || stderr.String() != "warning" ||
		attachParams.Ref != "demo" || attachParams.NoStdin {
		t.Fatalf("AttachShell = %d, %v params=%+v out=%q err=%q",
			code, err, attachParams, stdout.String(), stderr.String())
	}
	var topOut bytes.Buffer
	top, err := client.Top(ctx, "demo", []string{"-ax"}, &topOut)
	if err != nil || top.ExitCode != 2 || string(top.Stderr) != "warn" || topOut.String() != "pid" ||
		topParams.Ref != "demo" || len(topParams.Args) != 1 {
		t.Fatalf("Top = %+v, %v out=%q params=%+v", top, err, topOut.String(), topParams)
	}
	if _, err := client.Top(ctx, "demo", nil, nil); err != nil {
		t.Fatalf("Top discard = %v", err)
	}
	if err := client.Pause(ctx, "demo"); err != nil || pauseRef != "demo" {
		t.Fatalf("Pause = %v ref=%q", err, pauseRef)
	}
	if err := client.Unpause(ctx, "demo"); err != nil || unpauseRef != "demo" {
		t.Fatalf("Unpause = %v ref=%q", err, unpauseRef)
	}
	code, err = client.Wait(ctx, "demo", "tank/harry/jails/demo")
	if err != nil || code != 6 || waitParams.Ref != "demo" || waitParams.Dataset != "tank/harry/jails/demo" {
		t.Fatalf("Wait = %d, %v params=%+v", code, err, waitParams)
	}
	pruned, err := client.Prune(ctx, []string{"a", "b"})
	if err != nil || len(pruned.Removed) != 1 || len(pruned.Failed) != 1 ||
		len(pruneParams.Refs) != 2 {
		t.Fatalf("Prune = %+v, %v params=%+v", pruned, err, pruneParams)
	}
}

func TestClientJailTopAndCopyStreamErrors(t *testing.T) {
	ctx := context.Background()
	badTop := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.StreamFrame{
			Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
			Stream: jailStream + 1, Channel: protocol.ChannelStdout,
		})
	})
	client, _ := NewJailClient(badTop)
	if _, err := client.Top(ctx, "demo", nil, io.Discard); err == nil {
		t.Fatal("bad top stream accepted")
	}
	badWriteTop := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "data", false)
		writeProto(conn, response(request.ID, `{"exit_code":0}`))
	})
	writeClient, _ := NewJailClient(badWriteTop)
	if _, err := writeClient.Top(ctx, "demo", nil, jailFailWriter{err: errors.New("write")}); err == nil {
		t.Fatal("top write error ignored")
	}

	var copyOutParams JailCopyParams
	successOut := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		_ = json.Unmarshal(request.Params, &copyOutParams)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelData, 0, "", false)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelData, 1, "archive", false)
		writeProto(conn, response(request.ID, `{}`))
	})
	outClient, _ := NewJailClient(successOut)
	var archive bytes.Buffer
	err := outClient.CopyOutOfJail(ctx, lifecycle.CopyRemoteRequest{
		ID: "id", Ref: "demo", Dataset: "tank/ds", Path: "/x", Stream: true,
		Archive: true, FollowLink: true, BaseName: "base",
	}, &archive)
	if err != nil || archive.String() != "archive" || copyOutParams.Direction != "out" ||
		copyOutParams.ID != "id" || !copyOutParams.Stream || !copyOutParams.Archive ||
		!copyOutParams.FollowLink || copyOutParams.BaseName != "base" {
		t.Fatalf("CopyOut = %v params=%+v archive=%q", err, copyOutParams, archive.String())
	}
	if err := outClient.CopyOutOfJail(
		ctx, lifecycle.CopyRemoteRequest{}, jailFailWriter{err: errors.New("w")},
	); err == nil {
		t.Fatal("copy output write error ignored")
	}
	for _, tc := range []struct {
		name  string
		frame protocol.StreamFrame
	}{
		{"stream", protocol.StreamFrame{Kind: protocol.KindStream, Protocol: protocol.Version,
			ID: "req-1", Stream: jailStream + 1, Channel: protocol.ChannelData}},
		{"channel", protocol.StreamFrame{Kind: protocol.KindStream, Protocol: protocol.Version,
			ID: "req-1", Stream: jailStream, Channel: protocol.ChannelStdout}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badOut := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
				request, ok := readClientRequest(conn)
				if !ok {
					return
				}
				frame := tc.frame
				frame.ID = request.ID
				writeProto(conn, frame)
			})
			badClient, _ := NewJailClient(badOut)
			if err := badClient.CopyOutOfJail(ctx, lifecycle.CopyRemoteRequest{}, io.Discard); err == nil {
				t.Fatal("unexpected copy stream accepted")
			}
		})
	}
}

func TestClientJailCopyIntoAndInputErrors(t *testing.T) {
	ctx := context.Background()
	var copyInParams JailCopyParams
	var received bytes.Buffer
	server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		_ = json.Unmarshal(request.Params, &copyInParams)
		for {
			body, err := protocol.ReadFrame(conn)
			if err != nil {
				return
			}
			message, err := protocol.DecodeMessage(body)
			if err != nil {
				return
			}
			frame := message.(protocol.StreamFrame)
			received.Write(frame.Data)
			if frame.EOF {
				break
			}
		}
		writeProto(conn, response(request.ID, `{}`))
	})
	client, _ := NewJailClient(server)
	err := client.CopyIntoJail(ctx, lifecycle.CopyRemoteRequest{
		ID: "id", Ref: "demo", Dataset: "tank/ds", Path: "/x", Stream: true,
		Archive: true, FollowLink: true, BaseName: "base",
	}, strings.NewReader("archive"))
	if err != nil || received.String() != "archive" || copyInParams.Direction != "in" ||
		copyInParams.ID != "id" || !copyInParams.Stream || !copyInParams.Archive ||
		!copyInParams.FollowLink || copyInParams.BaseName != "base" {
		t.Fatalf("CopyIn = %v received=%q params=%+v", err, received.String(), copyInParams)
	}
	if err := client.CopyIntoJail(ctx, lifecycle.CopyRemoteRequest{}, strings.NewReader("x")); err != nil {
		t.Fatalf("empty copy input = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := client.CopyIntoJail(
		canceled, lifecycle.CopyRemoteRequest{}, strings.NewReader("x"),
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled copy input = %v", err)
	}
	readErrorServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		if _, ok := readClientRequest(conn); !ok {
			return
		}
		for {
			if _, err := protocol.ReadFrame(conn); err != nil {
				return
			}
		}
	})
	readErrorClient, _ := NewJailClient(readErrorServer)
	if err := readErrorClient.CopyIntoJail(ctx, lifecycle.CopyRemoteRequest{},
		jailFailReader{err: errors.New("input")}); err == nil ||
		!strings.Contains(err.Error(), "reading jail copy stream") {
		t.Fatalf("copy input read error = %v", err)
	}
	errorServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		for {
			body, err := protocol.ReadFrame(conn)
			if err != nil {
				return
			}
			message, _ := protocol.DecodeMessage(body)
			if frame, ok := message.(protocol.StreamFrame); ok && frame.EOF {
				break
			}
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
		})
	})
	errorClient, _ := NewJailClient(errorServer)
	if err := errorClient.CopyIntoJail(
		ctx, lifecycle.CopyRemoteRequest{}, strings.NewReader("x"),
	); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("copy response error = %v", err)
	}
	clientConn, serverConn := net.Pipe()
	wrapped := &jailWriteErrConn{
		Conn: clientConn, failAfter: 1, failed: make(chan struct{}), err: errors.New("send fail"),
	}
	writeClient, _ := NewJailClient(jailClientFor(t, wrapped))
	go func() {
		request, ok := readClientRequest(serverConn)
		if !ok {
			return
		}
		<-wrapped.failed
		writeProto(serverConn, response(request.ID, `{}`))
	}()
	if err := writeClient.CopyIntoJail(
		ctx, lifecycle.CopyRemoteRequest{}, strings.NewReader("x"),
	); err == nil || !strings.Contains(err.Error(), "send fail") {
		t.Fatalf("copy send error = %v", err)
	}
	_ = serverConn.Close()
}

func TestClientJailOpsNilClientAndMapping(t *testing.T) {
	ctx := context.Background()
	empty := &ClientJail{}
	if _, err := empty.AttachShell(ctx, "x", false, nil, nil, nil); err == nil {
		t.Fatal("empty AttachShell succeeded")
	}
	if _, err := empty.Top(ctx, "x", nil, nil); err == nil {
		t.Fatal("empty Top succeeded")
	}
	if err := empty.Pause(ctx, "x"); err == nil {
		t.Fatal("empty Pause succeeded")
	}
	if _, err := empty.Wait(ctx, "x", "tank/x"); err == nil {
		t.Fatal("empty Wait succeeded")
	}
	if _, err := empty.Prune(ctx, []string{"x"}); err == nil {
		t.Fatal("empty Prune succeeded")
	}
	if err := empty.CopyIntoJail(ctx, lifecycle.CopyRemoteRequest{}, strings.NewReader("x")); err == nil {
		t.Fatal("empty CopyIntoJail succeeded")
	}
	if err := empty.CopyOutOfJail(ctx, lifecycle.CopyRemoteRequest{}, io.Discard); err == nil {
		t.Fatal("empty CopyOutOfJail succeeded")
	}
	client, _ := NewJailClient(pipeClient(t, ClientOptions{}, func(net.Conn) {}))
	if err := client.CopyIntoJail(ctx, lifecycle.CopyRemoteRequest{}, nil); err == nil {
		t.Fatal("nil copy input accepted")
	}
	if err := client.CopyOutOfJail(ctx, lifecycle.CopyRemoteRequest{}, nil); err == nil {
		t.Fatal("nil copy output accepted")
	}
	if _, err := client.Wait(ctx, "x", "tank/x"); err == nil {
		t.Fatal("unresponsive Wait succeeded")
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
	if _, err := errorClient.AttachShell(ctx, "x", true, nil, nil, nil); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Attach mapped error = %v", err)
	}
	if _, err := errorClient.Top(ctx, "x", nil, nil); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Top mapped error = %v", err)
	}
	if err := errorClient.Pause(ctx, "x"); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Pause mapped error = %v", err)
	}
	if _, err := errorClient.Wait(ctx, "x", "d"); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Wait mapped error = %v", err)
	}
	if _, err := errorClient.Prune(ctx, []string{"x"}); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Prune mapped error = %v", err)
	}
	if err := errorClient.CopyIntoJail(
		ctx, lifecycle.CopyRemoteRequest{}, strings.NewReader("x"),
	); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("CopyIn mapped error = %v", err)
	}
	if err := errorClient.CopyOutOfJail(
		ctx, lifecycle.CopyRemoteRequest{}, io.Discard,
	); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("CopyOut mapped error = %v", err)
	}
}
