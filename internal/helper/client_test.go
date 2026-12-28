package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func writeProto(conn net.Conn, message any) {
	body, err := protocol.EncodeMessage(message)
	if err == nil {
		_ = protocol.WriteFrame(conn, body)
	}
}

func readProto(conn net.Conn) (any, error) {
	body, err := protocol.ReadFrame(conn)
	if err != nil {
		return nil, err
	}
	return protocol.DecodeMessage(body)
}

func readClientRequest(conn net.Conn) (protocol.Request, bool) {
	message, err := readProto(conn)
	if err != nil {
		return protocol.Request{}, false
	}
	request, ok := message.(protocol.Request)
	return request, ok
}

func response(id string, result string) protocol.Response {
	return protocol.Response{
		Kind: protocol.KindResponse, Protocol: protocol.Version, ID: id, OK: true, Result: json.RawMessage(result),
	}
}

func pipeClient(t *testing.T, options ClientOptions, server func(net.Conn)) *Client {
	t.Helper()
	if options.SocketPath == "" {
		options.SocketPath = "/tmp/harry-client-test.sock"
	}
	client, err := NewClient(options)
	if err != nil {
		t.Fatal(err)
	}
	client.dial = func(context.Context, string) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		go func() {
			defer serverConn.Close()
			server(serverConn)
		}()
		return clientConn, nil
	}
	return client
}

func TestClientOptionsAndFailures(t *testing.T) {
	defaults, err := NewClient(ClientOptions{})
	if err != nil || defaults.socketPath != DefaultSocketPath || defaults.unaryTimeout != DefaultClientUnaryTimeout {
		t.Fatalf("defaults = %+v, %v", defaults, err)
	}
	if _, err := NewClient(ClientOptions{SocketPath: "relative"}); err == nil {
		t.Fatal("relative socket path accepted")
	}
	if _, err := NewClient(ClientOptions{UnaryTimeout: -time.Second}); err == nil {
		t.Fatal("negative timeout accepted")
	}
	client, _ := NewClient(ClientOptions{SocketPath: "/tmp/harry-client-test.sock"})
	if err := client.Call(context.Background(), CallOptions{Operation: "bad.operation"}, nil); err == nil {
		t.Fatal("unknown operation accepted")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownOperation {
		t.Fatalf("unknown operation error = %v", err)
	}
	if err := client.Call(context.Background(), CallOptions{
		Operation: "helper.info", Params: make(chan int),
	}, nil); err == nil || !strings.Contains(err.Error(), "encoding helper params") {
		t.Fatalf("params error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.Call(ctx, CallOptions{Operation: "helper.info"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call = %v", err)
	}
	client.idSource = func() (string, error) { return "", errors.New("id source") }
	if err := client.Call(context.Background(), CallOptions{Operation: "helper.info"}, nil); err == nil {
		t.Fatal("id source failure accepted")
	}
	client.idSource = newRequestID
	oldRandom := clientRandom
	clientRandom = iotest.ErrReader(errors.New("random"))
	if _, err := newRequestID(); err == nil {
		t.Fatal("random failure accepted")
	}
	clientRandom = strings.NewReader("1234567890123456")
	if id, err := newRequestID(); err != nil || len(id) != 32 {
		t.Fatalf("newRequestID() = %q, %v", id, err)
	}
	clientRandom = oldRandom
	if err := mapProtocolError(errors.New("plain")); err.Error() != "plain" {
		t.Fatalf("mapProtocolError(plain) = %v", err)
	}
	missing, _ := NewClient(ClientOptions{SocketPath: filepath.Join(shortTempDir(t), "missing.sock")})
	if err := missing.Call(context.Background(), CallOptions{Operation: "helper.info"}, nil); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing socket = %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	client.dial = func(context.Context, string) (net.Conn, error) {
		cancel()
		return nil, errors.New("dial")
	}
	if err := client.Call(ctx, CallOptions{Operation: "helper.info"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled dial = %v", err)
	}
	client.dial = func(context.Context, string) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		_ = serverConn.Close()
		return clientConn, nil
	}
	if err := client.Call(context.Background(), CallOptions{Operation: "helper.info"}, nil); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("write failure = %v", err)
	}
}

func TestClientCancellationDuringReadAndTimeout(t *testing.T) {
	client := pipeClient(t, ClientOptions{UnaryTimeout: time.Second}, func(conn net.Conn) {
		if _, ok := readClientRequest(conn); ok {
			_, _ = io.Copy(io.Discard, conn)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Call(ctx, CallOptions{Operation: "helper.info"}, nil) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read = %v", err)
	}
	timeout := pipeClient(t, ClientOptions{UnaryTimeout: 20 * time.Millisecond}, func(conn net.Conn) {
		if _, ok := readClientRequest(conn); ok {
			_, _ = io.Copy(io.Discard, conn)
		}
	})
	if err := timeout.Call(context.Background(), CallOptions{Operation: "helper.info"}, nil); !errors.Is(
		err, context.DeadlineExceeded,
	) {
		t.Fatalf("read timeout = %v", err)
	}
}

func TestClientWriteCancellation(t *testing.T) {
	client, _ := NewClient(ClientOptions{SocketPath: "/tmp/harry-client-test.sock", UnaryTimeout: time.Second})
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()
	client.dial = func(context.Context, string) (net.Conn, error) { return clientConn, nil }
	client.idSource = func() (string, error) { return "req", nil }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Call(ctx, CallOptions{Operation: "helper.info"}, nil) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write = %v", err)
	}
}

func TestClientUnaryResponses(t *testing.T) {
	cases := []struct {
		name     string
		params   any
		result   any
		respond  func(net.Conn, protocol.Request)
		wantCode protocol.ErrorCode
		wantErr  error
		check    func(error) bool
	}{
		{"success", map[string]any{"x": true}, new(struct {
			Ready bool `json:"ready"`
		}), func(c net.Conn, r protocol.Request) {
			writeProto(c, response(r.ID, `{"ready":true}`))
		}, "", nil, nil},
		{"nil params and result", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, response(r.ID, `{}`))
		}, "", nil, nil},
		{"server error", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: r.ID,
				Error: &protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "denied"},
			})
		}, protocol.CodeUnauthorized, nil, nil},
		{"version error", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: r.ID,
				Error: &protocol.ErrorDetail{Code: protocol.CodeBadVersion, Message: "version"},
			})
		}, protocol.CodeBadVersion, ErrHelperVersion, nil},
		{"id mismatch", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, response("other", `{}`))
		}, protocol.CodeBadFrame, nil, nil},
		{"unexpected stream", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: r.ID,
				Channel: protocol.ChannelStdout,
			})
		}, protocol.CodeBadFrame, nil, nil},
		{"unexpected frame", nil, nil, func(c net.Conn, r protocol.Request) {
			writeProto(c, protocol.CancelFrame{
				Kind: protocol.KindCancel, Protocol: protocol.Version, ID: r.ID,
			})
		}, protocol.CodeBadFrame, nil, nil},
		{"malformed frame", nil, nil, func(c net.Conn, r protocol.Request) {
			_ = protocol.WriteFrame(c, []byte(`[]`))
		}, protocol.CodeBadJSON, nil, nil},
		{"oversize frame", nil, nil, func(c net.Conn, r protocol.Request) {
			_, _ = c.Write([]byte{0, 1, 0, 1})
		}, protocol.CodeTooLarge, nil, nil},
		{"server closes", nil, nil, func(net.Conn, protocol.Request) {}, "", ErrHelperUnavailable, nil},
		{"decode result", nil, new(int), func(c net.Conn, r protocol.Request) {
			writeProto(c, response(r.ID, `"text"`))
		}, "", nil, func(err error) bool { return strings.Contains(err.Error(), "decoding helper result") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
				request, ok := readClientRequest(conn)
				if ok {
					tc.respond(conn, request)
				}
			})
			err := client.Call(context.Background(), CallOptions{
				Operation: "helper.info", Params: tc.params,
			}, tc.result)
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantCode != "" {
				detail, ok := protocol.AsErrorDetail(err)
				if !ok || detail.Code != tc.wantCode {
					t.Fatalf("error = %v, want code %s", err, tc.wantCode)
				}
			}
			if tc.check != nil && !tc.check(err) {
				t.Fatalf("check failed for %v", err)
			}
			if tc.name == "success" {
				result := tc.result.(*struct {
					Ready bool `json:"ready"`
				})
				if err != nil || !result.Ready {
					t.Fatalf("success result = %+v, %v", result, err)
				}
			}
		})
	}
}

func TestClientDescriptorUnsupportedOnPipe(t *testing.T) {
	file, err := os.CreateTemp(shortTempDir(t), "pipe-file")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		_, _ = readClientRequest(conn)
	})
	err = client.Call(context.Background(), CallOptions{
		Operation: "helper.info", Descriptor: file,
	}, nil)
	if !errors.Is(err, ErrDescriptorUnsupported) {
		t.Fatalf("descriptor on pipe = %v", err)
	}
}
