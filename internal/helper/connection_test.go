package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func startHandleConn(t *testing.T, server *Server, conn net.Conn) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.handleConn(context.Background(), conn)
	}()
	return done
}

func TestHandleConnAuthAndRequestErrors(t *testing.T) {
	t.Run("auth denied", func(t *testing.T) {
		installTestServerHooks(t)
		server, _, state := newTestServer(t, testLimits(), nil)
		serverAuthenticate = func(net.Conn, *Policy) (PeerIdentity, error) {
			return PeerIdentity{UID: 1001, GID: 7}, protocol.ErrorDetail{
				Code: protocol.CodeUnauthorized, Message: "denied",
			}
		}
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		if _, err := protocol.ReadFrame(clientConn); err == nil {
			t.Fatal("unauthorised connection stayed open")
		}
		_ = clientConn.Close()
		waitChannel(t, done)
		records := auditRecords(t, state)
		if len(records) != 1 || records[0].Outcome != AuditOutcomeDenied ||
			records[0].Operation != "connect" || records[0].PeerUID != 1001 {
			t.Fatalf("audit = %+v", records)
		}
	})

	t.Run("request errors", func(t *testing.T) {
		installTestServerHooks(t)
		cases := []struct {
			name  string
			body  func(t *testing.T, client net.Conn)
			code  protocol.ErrorCode
			small bool
		}{
			{"control too large", func(t *testing.T, client net.Conn) {
				writeFrame(t, client, protocol.Request{
					Kind: protocol.KindRequest, Protocol: protocol.Version, ID: "req-1",
					Operation: "helper.info", Params: json.RawMessage(`{"pad":"` + strings.Repeat("x", 80) + `"}`),
				})
			}, protocol.CodeTooLarge, true},
			{"bad version with id", func(t *testing.T, client net.Conn) {
				_ = protocol.WriteFrame(client, []byte(
					`{"kind":"request","protocol":2,"id":"req-1","operation":"helper.info","params":{}}`))
			}, protocol.CodeBadVersion, false},
			{"non request frame", func(t *testing.T, client net.Conn) {
				writeFrame(t, client, protocol.StreamFrame{
					Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
					Channel: protocol.ChannelStdout,
				})
			}, protocol.CodeBadFrame, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server, _, _ := newTestServer(t, testLimits(), nil)
				if tc.small {
					server.policy.Limits.MaxControlBytes = 60
				}
				serverConn, clientConn := net.Pipe()
				done := startHandleConn(t, server, serverConn)
				tc.body(t, clientConn)
				message := readMessage(t, clientConn)
				response, ok := message.(protocol.Response)
				if !ok || response.Error == nil || response.Error.Code != tc.code {
					t.Fatalf("response = %#v, want %s", message, tc.code)
				}
				waitChannel(t, done)
				_ = clientConn.Close()
			})
		}
		server, _, _ := newTestServer(t, testLimits(), nil)
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		_ = clientConn.Close()
		waitChannel(t, done)
	})
	t.Run("read error", func(t *testing.T) {
		installTestServerHooks(t)
		server, _, _ := newTestServer(t, testLimits(), nil)
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		writeFrame(t, clientConn, validRequest("helper.info"))
		_ = clientConn.Close()
		waitChannel(t, done)
	})
}

func TestDispatchRequestResultsAndErrors(t *testing.T) {
	installTestServerHooks(t)
	cases := []struct {
		name    string
		result  any
		err     error
		code    protocol.ErrorCode
		outcome string
	}{
		{"success", map[string]any{"ok": true}, nil, "", AuditOutcomeSuccess},
		{"nil result", nil, nil, "", AuditOutcomeSuccess},
		{"error detail", nil, protocol.ErrorDetail{Code: protocol.CodeNotOwner, Message: "denied"},
			protocol.CodeNotOwner, AuditOutcomeDenied},
		{"deadline", nil, context.DeadlineExceeded, protocol.CodeTimeout, AuditOutcomeFailure},
		{"cancelled", nil, context.Canceled, protocol.CodeCancelled, AuditOutcomeFailure},
		{"generic", nil, errors.New("boom"), protocol.CodeInternal, AuditOutcomeFailure},
		{"marshal", make(chan int), nil, protocol.CodeInternal, AuditOutcomeFailure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, state := serverWithHandler(t, testLimits(), func(
				context.Context, PeerIdentity, protocol.Request,
			) (any, error) {
				return tc.result, tc.err
			})
			serverConn, clientConn := net.Pipe()
			done := startHandleConn(t, server, serverConn)
			writeFrame(t, clientConn, validRequest("helper.info"))
			response, ok := readMessage(t, clientConn).(protocol.Response)
			if !ok {
				t.Fatal("expected response")
			}
			if tc.code == "" {
				if !response.OK {
					t.Fatalf("response = %#v", response)
				}
				if tc.result == nil && string(response.Result) != "null" {
					t.Fatalf("nil result = %s", response.Result)
				}
			} else if response.OK || response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("response = %#v, want %s", response, tc.code)
			}
			_ = clientConn.Close()
			waitChannel(t, done)
			records := auditRecords(t, state)
			if len(records) != 1 || records[0].Outcome != tc.outcome {
				t.Fatalf("audit = %+v, want %s", records, tc.outcome)
			}
		})
	}
	t.Run("audit failure", func(t *testing.T) {
		server, state := serverWithHandler(t, testLimits(), func(
			context.Context, PeerIdentity, protocol.Request,
		) (any, error) {
			return map[string]any{"ok": true}, nil
		})
		if err := os.RemoveAll(state.dir); err != nil {
			t.Fatal(err)
		}
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		writeFrame(t, clientConn, validRequest("helper.info"))
		response, _ := readMessage(t, clientConn).(protocol.Response)
		if response.Error == nil || response.Error.Code != protocol.CodeInternal ||
			!strings.Contains(response.Error.Message, "audit") {
			t.Fatalf("audit failure response = %#v", response)
		}
		_ = clientConn.Close()
		waitChannel(t, done)
	})
}

func TestDispatchTimeoutCancellationAndWatcher(t *testing.T) {
	installTestServerHooks(t)
	newBlocking := func(t *testing.T) (*Server, chan struct{}) {
		t.Helper()
		started := make(chan struct{})
		server, _ := serverWithHandler(t, testLimits(), func(
			ctx context.Context, _ PeerIdentity, _ protocol.Request,
		) (any, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		return server, started
	}
	t.Run("timeout", func(t *testing.T) {
		server, started := newBlocking(t)
		server.policy.Limits.UnaryTimeout = 20 * time.Millisecond
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		writeFrame(t, clientConn, validRequest("helper.info"))
		<-started
		response, _ := readMessage(t, clientConn).(protocol.Response)
		if response.Error == nil || response.Error.Code != protocol.CodeTimeout {
			t.Fatalf("timeout response = %#v", response)
		}
		_ = clientConn.Close()
		waitChannel(t, done)
	})
	for _, tc := range []struct {
		name  string
		frame any
		code  protocol.ErrorCode
	}{
		{"cancel", protocol.CancelFrame{
			Kind: protocol.KindCancel, Protocol: protocol.Version, ID: "req-1",
		}, protocol.CodeCancelled},
		{"wrong cancel id", protocol.CancelFrame{
			Kind: protocol.KindCancel, Protocol: protocol.Version, ID: "other",
		}, protocol.CodeBadFrame},
		{"unexpected frame", validRequest("helper.info"), protocol.CodeBadFrame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, started := newBlocking(t)
			serverConn, clientConn := net.Pipe()
			done := startHandleConn(t, server, serverConn)
			writeFrame(t, clientConn, validRequest("helper.info"))
			<-started
			writeFrame(t, clientConn, tc.frame)
			response, _ := readMessage(t, clientConn).(protocol.Response)
			if response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("response = %#v, want %s", response, tc.code)
			}
			_ = clientConn.Close()
			waitChannel(t, done)
		})
	}
	t.Run("malformed watcher frame", func(t *testing.T) {
		server, started := newBlocking(t)
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		writeFrame(t, clientConn, validRequest("helper.info"))
		<-started
		if err := protocol.WriteFrame(clientConn, []byte(`[]`)); err != nil {
			t.Fatal(err)
		}
		response, _ := readMessage(t, clientConn).(protocol.Response)
		if response.Error == nil || response.Error.Code != protocol.CodeBadJSON {
			t.Fatalf("malformed response = %#v", response)
		}
		_ = clientConn.Close()
		waitChannel(t, done)
	})
	t.Run("disconnect", func(t *testing.T) {
		server, started := newBlocking(t)
		serverConn, clientConn := net.Pipe()
		done := startHandleConn(t, server, serverConn)
		writeFrame(t, clientConn, validRequest("helper.info"))
		<-started
		_ = clientConn.Close()
		waitChannel(t, done)
	})
}

func TestConnectionHelpers(t *testing.T) {
	if requestID([]byte(`{"id":"req-1"}`)) != "req-1" || requestID([]byte(`{`)) != "" {
		t.Fatal("requestID returned unexpected value")
	}
	response := protocol.Response{
		Kind: protocol.KindResponse, Protocol: protocol.Version, ID: "r", OK: true, Result: []byte(`{}`),
	}
	for _, tc := range []struct {
		message any
		id      string
	}{
		{validRequest("helper.info"), "req-1"}, {response, "r"},
		{protocol.StreamFrame{Kind: protocol.KindStream, Protocol: protocol.Version, ID: "s"}, "s"},
		{protocol.CancelFrame{Kind: protocol.KindCancel, Protocol: protocol.Version, ID: "c"}, "c"},
		{"other", ""},
	} {
		if got := frameID(tc.message); got != tc.id {
			t.Fatalf("frameID(%T) = %q, want %q", tc.message, got, tc.id)
		}
	}
	if err := writeMessage(nil, time.Time{}, "bad"); err == nil {
		t.Fatal("writeMessage accepted unsupported message")
	}
	timeout, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if got := requestFailureDetail(timeout); got.Code != protocol.CodeTimeout {
		t.Fatalf("deadline detail = %+v", got)
	}
	ctx, cancelCause := context.WithCancelCause(context.Background())
	cancelCause(errors.New("other"))
	if got := requestFailureDetail(ctx); got.Code == "" {
		t.Fatalf("unknown cause detail = %+v", got)
	}
	ctx, cancelCause = context.WithCancelCause(context.Background())
	cancelCause(protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "bad"})
	if got := requestFailureDetail(ctx); got.Code != protocol.CodeBadFrame {
		t.Fatalf("detail cause = %+v", got)
	}
}

func TestAuditDetailCollector(t *testing.T) {
	SetAuditDetail(context.Background(), "ignored")
	if got := ReadAuditDetail(context.Background()); got != "" {
		t.Fatalf("background audit detail = %q", got)
	}
	ctx := WithAuditDetail(context.Background())
	SetAuditDetail(ctx, "first")
	SetAuditDetail(ctx, "second")
	if got := ReadAuditDetail(ctx); got != "second" {
		t.Fatalf("audit detail = %q, want second", got)
	}
}

func TestAuditDetailRecordedForRequest(t *testing.T) {
	installTestServerHooks(t)
	server, state := serverWithHandler(t, testLimits(), func(
		ctx context.Context, _ PeerIdentity, _ protocol.Request,
	) (any, error) {
		SetAuditDetail(ctx, "capabilities=sysvshm,sysvsem")
		return map[string]any{"ok": true}, nil
	})
	serverConn, clientConn := net.Pipe()
	done := startHandleConn(t, server, serverConn)
	writeFrame(t, clientConn, validRequest("helper.info"))
	if _, ok := readMessage(t, clientConn).(protocol.Response); !ok {
		t.Fatal("expected a response")
	}
	_ = clientConn.Close()
	waitChannel(t, done)
	records := auditRecords(t, state)
	if len(records) != 1 ||
		records[0].Detail != "capabilities=sysvshm,sysvsem; outcome=success" {
		t.Fatalf("audit = %+v", records)
	}
}
