package helper

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func serveTestServer(t *testing.T, server *Server, ctx context.Context) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		info, err := os.Lstat(server.policy.Socket.Path)
		if err == nil && info.Mode()&os.ModeSocket != 0 {
			return done
		}
		select {
		case err := <-done:
			t.Fatalf("Serve exited before socket: %v", err)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("socket did not appear")
	return nil
}

func waitServe(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not stop")
		return nil
	}
}

func dialServer(t *testing.T, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestServeLifecycleAndDrain(t *testing.T) {
	installTestServerHooks(t)
	t.Run("request and shutdown", func(t *testing.T) {
		server, _ := serverWithHandler(t, testLimits(), func(
			context.Context, PeerIdentity, protocol.Request,
		) (any, error) {
			return map[string]any{"ok": true}, nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := serveTestServer(t, server, ctx)
		client := dialServer(t, server.policy.Socket.Path)
		writeFrame(t, client, validRequest("helper.info"))
		response, _ := readMessage(t, client).(protocol.Response)
		if !response.OK {
			t.Fatalf("response = %#v", response)
		}
		_ = client.Close()
		cancel()
		if err := waitServe(t, done); err != nil {
			t.Fatalf("Serve() = %v", err)
		}
		if _, err := os.Lstat(server.policy.Socket.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("socket remained: %v", err)
		}
	})
	t.Run("drain success", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		server, _ := serverWithHandler(t, testLimits(), func(
			context.Context, PeerIdentity, protocol.Request,
		) (any, error) {
			close(started)
			<-release
			return map[string]any{"ok": true}, nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := serveTestServer(t, server, ctx)
		client := dialServer(t, server.policy.Socket.Path)
		writeFrame(t, client, validRequest("helper.info"))
		<-started
		cancel()
		close(release)
		if response, _ := readMessage(t, client).(protocol.Response); !response.OK {
			t.Fatalf("response = %#v", response)
		}
		if err := waitServe(t, done); err != nil {
			t.Fatalf("Serve() = %v", err)
		}
		_ = client.Close()
	})
	t.Run("drain timeout", func(t *testing.T) {
		started := make(chan struct{})
		server, _ := serverWithHandler(t, testLimits(), func(
			ctx context.Context, _ PeerIdentity, _ protocol.Request,
		) (any, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		serverDrainTimeout = 10 * time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		done := serveTestServer(t, server, ctx)
		client := dialServer(t, server.policy.Socket.Path)
		writeFrame(t, client, validRequest("helper.info"))
		<-started
		cancel()
		if err := waitServe(t, done); err != nil {
			t.Fatalf("Serve() = %v", err)
		}
		_ = client.Close()
	})
}

func TestServeConnectionLimitAndAcceptFailure(t *testing.T) {
	installTestServerHooks(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	limits := testLimits()
	limits.MaxConnections = 1
	limits.UnaryTimeout = 5 * time.Second
	server, _ := serverWithHandler(t, limits, func(
		context.Context, PeerIdentity, protocol.Request,
	) (any, error) {
		calls.Add(1)
		close(started)
		<-release
		return map[string]any{"ok": true}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := serveTestServer(t, server, ctx)
	first := dialServer(t, server.policy.Socket.Path)
	writeFrame(t, first, validRequest("helper.info"))
	<-started
	second := dialServer(t, server.policy.Socket.Path)
	_ = second.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := second.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection over limit was accepted")
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d", calls.Load())
	}
	close(release)
	if response, _ := readMessage(t, first).(protocol.Response); !response.OK {
		t.Fatalf("first response = %#v", response)
	}
	_ = second.Close()
	_ = first.Close()
	cancel()
	if err := waitServe(t, done); err != nil {
		t.Fatalf("Serve() = %v", err)
	}

	listener := &preparedListener{}
	server, _, _ = newTestServer(t, testLimits(), nil)
	if err := server.serveListener(context.Background(), listener); err == nil ||
		!strings.Contains(err.Error(), "accepting") {
		t.Fatalf("serveListener() = %v", err)
	}
	serverGeteuid = func() int { return 1 }
	if err := server.Serve(context.Background()); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("Serve(nonroot) = %v", err)
	}
}
