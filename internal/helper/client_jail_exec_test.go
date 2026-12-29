package helper

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

type jailFailWriter struct{ err error }

func (w jailFailWriter) Write([]byte) (int, error) { return 0, w.err }

type jailFailReader struct{ err error }

func (r jailFailReader) Read([]byte) (int, error) { return 0, r.err }

func writeJailStreamFrame(conn net.Conn, id string, channel protocol.Channel, seq uint64, data string, eof bool) {
	writeProto(conn, protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: id,
		Stream: jailStream, Channel: channel, Seq: seq, Data: []byte(data), EOF: eof,
	})
}

func TestClientJailExecNilClient(t *testing.T) {
	empty := &ClientJail{}
	if _, err := empty.Exec(context.Background(), "x", []string{"true"}, false); err == nil {
		t.Fatal("empty Exec succeeded")
	}
}

func TestClientJailExecErrorMapping(t *testing.T) {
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
	if _, err := errorClient.Exec(context.Background(), "x", []string{"true"}, false); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("Exec mapped error = %v", err)
	}
}

func jailClientFor(t *testing.T, conn net.Conn) *Client {
	t.Helper()
	client, err := NewClient(ClientOptions{SocketPath: "/tmp/harry-jail-ops.sock"})
	if err != nil {
		t.Fatal(err)
	}
	client.dial = func(context.Context, string) (net.Conn, error) { return conn, nil }
	return client
}

func readJailStdin(conn net.Conn) ([]protocol.StreamFrame, error) {
	frames := make([]protocol.StreamFrame, 0)
	for {
		body, err := protocol.ReadFrame(conn)
		if err != nil {
			return frames, err
		}
		message, err := protocol.DecodeMessage(body)
		if err != nil {
			return frames, err
		}
		frame, ok := message.(protocol.StreamFrame)
		if !ok {
			return frames, errors.New("expected stream frame")
		}
		frames = append(frames, frame)
		if frame.Stream == jailStream && frame.Channel == protocol.ChannelStdin && frame.EOF {
			return frames, nil
		}
	}
}

func TestClientJailExecAttachedAndStreamFailures(t *testing.T) {
	ctx := context.Background()
	var frames []protocol.StreamFrame
	server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		var err error
		frames, err = readJailStdin(conn)
		if err != nil {
			return
		}
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "out", false)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStderr, 0, "err", false)
		writeProto(conn, response(request.ID, `{"exit_code":5}`))
	})
	client, _ := NewJailClient(server)
	var stdout, stderr bytes.Buffer
	client.stdin = strings.NewReader("input")
	client.stdout, client.stderr = &stdout, &stderr
	result, err := client.Exec(ctx, "demo", []string{"/bin/sh"}, true)
	if err != nil || result.ExitCode != 5 || result.Stdout != nil || result.Stderr != nil ||
		stdout.String() != "out" || stderr.String() != "err" || len(frames) != 2 ||
		string(frames[0].Data) != "input" || frames[0].Channel != protocol.ChannelStdin ||
		!frames[1].EOF {
		t.Fatalf("attached Exec = %+v, %v frames=%+v", result, err, frames)
	}

	for _, tc := range []struct {
		name  string
		frame func(net.Conn, string)
	}{
		{"stream id", func(conn net.Conn, id string) {
			writeProto(conn, protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: id,
				Stream: jailStream + 1, Channel: protocol.ChannelStdout,
			})
		}},
		{"stream channel", func(conn net.Conn, id string) {
			writeProto(conn, protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: id,
				Stream: jailStream, Channel: protocol.ChannelData,
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
				request, ok := readClientRequest(conn)
				if !ok {
					return
				}
				tc.frame(conn, request.ID)
				writeProto(conn, response(request.ID, `{"exit_code":0}`))
			})
			badClient, _ := NewJailClient(badServer)
			if _, err := badClient.Exec(ctx, "demo", []string{"true"}, false); err == nil {
				t.Fatal("unexpected stream frame accepted")
			}
		})
	}

	errorServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		if _, err := readJailStdin(conn); err != nil {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
		})
	})
	errorClient, _ := NewJailClient(errorServer)
	errorClient.stdin = strings.NewReader("")
	if _, err := errorClient.Exec(ctx, "demo", []string{"true"}, true); !errors.Is(err, jail.ErrExists) {
		t.Fatalf("attached Exec error = %v", err)
	}

	inputServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		if _, ok := readClientRequest(conn); !ok {
			return
		}
		for {
			if _, err := protocol.ReadFrame(conn); err != nil {
				return
			}
		}
	})
	inputClient, _ := NewJailClient(inputServer)
	inputClient.stdin = jailFailReader{err: errors.New("stdin")}
	if _, err := inputClient.Exec(ctx, "demo", []string{"true"}, true); err == nil ||
		!strings.Contains(err.Error(), "reading jail input") {
		t.Fatalf("input read error = %v", err)
	}

}

type jailWriteErrConn struct {
	net.Conn
	writes    int
	failAfter int
	failed    chan struct{}
	once      sync.Once
	err       error
}

func (c *jailWriteErrConn) Write(data []byte) (int, error) {
	c.writes++
	if c.writes > c.failAfter {
		c.once.Do(func() { close(c.failed) })
		return 0, c.err
	}
	return c.Conn.Write(data)
}

func TestCallJailStreamEdgeCases(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	client, _ := NewClient(ClientOptions{SocketPath: "/tmp/harry-jail-edge.sock"})
	client.dial = func(context.Context, string) (net.Conn, error) {
		return nil, errors.New("should not dial")
	}
	if _, err := callJailStream(canceled, client, "jail.exec", JailExecParams{},
		strings.NewReader("x"), nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open = %v", err)
	}

	emptyServer := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "", false)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 1, "data", false)
		writeProto(conn, response(request.ID, `{"exit_code":0}`))
	})
	emptyClient, _ := NewJailClient(emptyServer)
	code, err := callJailStream(ctx, emptyClient.client, "jail.exec", JailExecParams{}, nil, nil, nil)
	if err != nil || code != 0 {
		t.Fatalf("nil writer stream = %d, %v", code, err)
	}
	out := jailFailWriter{err: errors.New("write")}
	if _, err := callJailStream(ctx, emptyClient.client, "jail.exec", JailExecParams{}, nil, out, nil); err == nil {
		t.Fatal("stream write error ignored")
	}

	// Input write failure with a response that arrives after the failure.
	clientConn, serverConn := net.Pipe()
	wrapped := &jailWriteErrConn{
		Conn: clientConn, failAfter: 1, failed: make(chan struct{}), err: errors.New("write fail"),
	}
	writeClient := jailClientFor(t, wrapped)
	go func() {
		request, ok := readClientRequest(serverConn)
		if !ok {
			return
		}
		<-wrapped.failed
		writeProto(serverConn, response(request.ID, `{"exit_code":0}`))
	}()
	if _, err := callJailStream(ctx, writeClient, "jail.exec", JailExecParams{},
		strings.NewReader("x"), nil, nil); err == nil || !strings.Contains(err.Error(), "write fail") {
		t.Fatalf("input send error = %v", err)
	}
	_ = serverConn.Close()

	clientConn, serverErrConn := net.Pipe()
	errWrapped := &jailWriteErrConn{
		Conn: clientConn, failAfter: 1, failed: make(chan struct{}), err: errors.New("write fail"),
	}
	errWriteClient := jailClientFor(t, errWrapped)
	go func() {
		request, ok := readClientRequest(serverErrConn)
		if !ok {
			return
		}
		<-errWrapped.failed
		writeProto(serverErrConn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"},
		})
	}()
	if _, err := callJailStream(ctx, errWriteClient, "jail.exec", JailExecParams{},
		strings.NewReader("x"), nil, nil); err == nil {
		t.Fatal("input send server error ignored")
	} else if detail, ok := protocol.AsErrorDetail(err); !ok || detail.Code != protocol.CodeConflict {
		t.Fatalf("input send server error = %v", err)
	}
	_ = serverErrConn.Close()

	inputErr := &jailInputError{err: errors.New("inner")}
	if inputErr.Error() != "inner" || !errors.Is(inputErr, inputErr.err) {
		t.Fatal("jailInputError wrapping is wrong")
	}
}

func TestClientJailExecNonAttachedAndStreamErrors(t *testing.T) {
	ctx := context.Background()
	server := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 0, "out", false)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStdout, 1, "", false)
		writeJailStreamFrame(conn, request.ID, protocol.ChannelStderr, 0, "err", true)
		writeProto(conn, response(request.ID, `{"exit_code":4}`))
	})
	client, _ := NewJailClient(server)
	result, err := client.Exec(ctx, "demo", []string{"/bin/echo", "hi"}, false)
	if err != nil || result.ExitCode != 4 || string(result.Stdout) != "out" ||
		string(result.Stderr) != "err" {
		t.Fatalf("Exec = %+v, %v", result, err)
	}
}
