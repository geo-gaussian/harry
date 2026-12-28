package helper

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func streamFrame(
	request protocol.Request, stream uint32, channel protocol.Channel, seq uint64, eof bool,
) protocol.StreamFrame {
	return protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
		Stream: stream, Channel: channel, Seq: seq, Data: []byte(channel), EOF: eof,
	}
}

func TestClientStreamSuccess(t *testing.T) {
	client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, streamFrame(request, 2, protocol.ChannelStdout, 0, false))
		writeProto(conn, streamFrame(request, 2, protocol.ChannelStderr, 0, true))
		writeProto(conn, streamFrame(request, 2, protocol.ChannelStdout, 1, true))
		writeProto(conn, response(request.ID, `{"done":true}`))
	})
	var frames []string
	var result struct {
		Done bool `json:"done"`
	}
	err := client.Call(context.Background(), CallOptions{
		Operation: "build.run",
		OnStream: func(frame protocol.StreamFrame) error {
			frames = append(frames, string(frame.Data))
			return nil
		},
	}, &result)
	if err != nil || !result.Done || len(frames) != 3 ||
		frames[0] != string(protocol.ChannelStdout) || frames[1] != string(protocol.ChannelStderr) {
		t.Fatalf("frames=%q result=%+v err=%v", frames, result, err)
	}
}

func TestClientStreamValidation(t *testing.T) {
	cases := []struct {
		name string
		send func(net.Conn, protocol.Request)
		code protocol.ErrorCode
	}{
		{"id mismatch", func(c net.Conn, r protocol.Request) {
			frame := streamFrame(r, 1, protocol.ChannelStdout, 0, false)
			frame.ID = "other"
			writeProto(c, frame)
		}, protocol.CodeBadFrame},
		{"sequence gap", func(c net.Conn, r protocol.Request) {
			writeProto(c, streamFrame(r, 1, protocol.ChannelStdout, 1, false))
		}, protocol.CodeBadFrame},
		{"after eof", func(c net.Conn, r protocol.Request) {
			writeProto(c, streamFrame(r, 1, protocol.ChannelStdout, 0, true))
			writeProto(c, streamFrame(r, 1, protocol.ChannelStdout, 1, false))
		}, protocol.CodeBadFrame},
		{"malformed frame", func(c net.Conn, r protocol.Request) {
			_ = protocol.WriteFrame(c, []byte(`[]`))
		}, protocol.CodeBadJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
				if request, ok := readClientRequest(conn); ok {
					tc.send(conn, request)
				}
			})
			err := client.Call(context.Background(), CallOptions{
				Operation: "build.run",
				OnStream:  func(protocol.StreamFrame) error { return nil },
			}, nil)
			if detail, ok := protocol.AsErrorDetail(err); !ok || detail.Code != tc.code {
				t.Fatalf("stream error = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestClientStreamTimeoutAndCancellation(t *testing.T) {
	t.Run("idle timeout", func(t *testing.T) {
		client := pipeClient(t, ClientOptions{StreamIdleTimeout: 20 * time.Millisecond}, func(conn net.Conn) {
			if _, ok := readClientRequest(conn); ok {
				_, _ = io.Copy(io.Discard, conn)
			}
		})
		err := client.Call(context.Background(), CallOptions{
			Operation: "build.run",
			OnStream:  func(protocol.StreamFrame) error { return nil },
		}, nil)
		if detail, ok := protocol.AsErrorDetail(err); !ok || detail.Code != protocol.CodeTimeout {
			t.Fatalf("idle timeout error = %v", err)
		}
	})
	t.Run("handler cancels context", func(t *testing.T) {
		canceled := make(chan protocol.CancelFrame, 1)
		client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
			request, ok := readClientRequest(conn)
			if !ok {
				return
			}
			writeProto(conn, streamFrame(request, 3, protocol.ChannelStdout, 0, false))
			if message, err := readProto(conn); err == nil {
				if frame, ok := message.(protocol.CancelFrame); ok {
					canceled <- frame
				}
			}
		})
		ctx, cancel := context.WithCancel(context.Background())
		err := client.Call(ctx, CallOptions{
			Operation: "build.run",
			OnStream: func(protocol.StreamFrame) error {
				cancel()
				return nil
			},
		}, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled stream = %v", err)
		}
		if frame := <-canceled; frame.ID == "" {
			t.Fatalf("cancel frame = %+v", frame)
		}
	})
}

func TestClientStreamHandlerErrorCancels(t *testing.T) {
	stop := errors.New("stop consuming")
	canceled := make(chan protocol.CancelFrame, 1)
	client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, streamFrame(request, 5, protocol.ChannelStdout, 0, false))
		if message, err := readProto(conn); err == nil {
			if frame, ok := message.(protocol.CancelFrame); ok {
				canceled <- frame
			}
		}
	})
	err := client.Call(context.Background(), CallOptions{
		Operation: "build.run",
		OnStream:  func(protocol.StreamFrame) error { return stop },
	}, nil)
	if !errors.Is(err, stop) {
		t.Fatalf("handler error = %v", err)
	}
	if frame := <-canceled; frame.Stream != 5 || frame.ID == "" {
		t.Fatalf("handler cancel frame = %+v", frame)
	}
}

func TestClientSessionSendAndCancel(t *testing.T) {
	client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		for index := 0; index < 3; index++ {
			message, err := readProto(conn)
			if err != nil {
				return
			}
			switch frame := message.(type) {
			case protocol.StreamFrame:
				if frame.ID != request.ID || frame.Stream != 7 ||
					frame.Channel != protocol.ChannelStdin || frame.Seq != uint64(index) {
					return
				}
			case protocol.CancelFrame:
				if frame.ID != request.ID || frame.Stream != 7 {
					return
				}
			default:
				return
			}
		}
		writeProto(conn, response(request.ID, `true`))
	})
	session, err := client.Open(context.Background(), CallOptions{Operation: "build.prepare"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	deadline, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := session.Send(deadline, 7, protocol.ChannelStdin, []byte("first"), false); err != nil {
		t.Fatalf("Send(first) = %v", err)
	}
	if err := session.Send(context.Background(), 7, protocol.ChannelStdin, []byte("last"), true); err != nil {
		t.Fatalf("Send(last) = %v", err)
	}
	if err := session.Send(context.Background(), 7, protocol.ChannelStdin, []byte("after"), false); err == nil {
		t.Fatal("Send after EOF accepted")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeBadFrame {
		t.Fatalf("Send after EOF = %v", err)
	}
	if err := session.Send(context.Background(), 7, protocol.Channel("bad"), nil, false); err == nil {
		t.Fatal("invalid channel accepted")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeInvalidArgument {
		t.Fatalf("invalid channel = %v", err)
	}
	canceledCtx, cancelSend := context.WithCancel(context.Background())
	cancelSend()
	if err := session.Send(canceledCtx, 7, protocol.ChannelStdin, nil, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send cancelled = %v", err)
	}
	if err := session.Cancel(canceledCtx, 7); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancel cancelled = %v", err)
	}
	if err := session.Cancel(context.Background(), 7); err != nil {
		t.Fatalf("Cancel() = %v", err)
	}
	if err := session.Send(context.Background(), 7, protocol.ChannelStdin, nil, false); err == nil {
		t.Fatal("Send after Cancel accepted")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeCancelled {
		t.Fatalf("Send after Cancel = %v", err)
	}
	var result bool
	if err := session.Receive(context.Background(), nil, &result); err != nil || !result {
		t.Fatalf("Receive() = %v, %v", result, err)
	}
}

func TestClientSessionWriteFailures(t *testing.T) {
	client := pipeClient(t, ClientOptions{StreamIdleTimeout: time.Second}, func(conn net.Conn) {
		_, _ = readClientRequest(conn)
	})
	session, err := client.Open(context.Background(), CallOptions{Operation: "build.prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Send(context.Background(), 1, protocol.ChannelStdin, []byte("x"), false); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("Send closed session = %v", err)
	}
	if err := session.Cancel(context.Background(), 1); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("Cancel closed session = %v", err)
	}
	if err := session.writeFrame(context.Background(), []byte(`{}`)); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("writeFrame closed session = %v", err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := session.writeFrame(canceledCtx, []byte(`{}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("writeFrame canceled = %v", err)
	}
	var bad Session
	if err := bad.Cancel(context.Background(), 0); err == nil {
		t.Fatal("Cancel with invalid session id accepted")
	}
	ctx, cancelWrite := context.WithCancel(context.Background())
	conn := &cancelOnWriteConn{cancel: cancelWrite}
	var race Session
	race.conn = conn
	if err := race.writeFrame(ctx, []byte(`{}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("writeFrame write cancellation = %v", err)
	}
}

type cancelOnWriteConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *cancelOnWriteConn) Write([]byte) (int, error) {
	c.cancel()
	return 0, errors.New("write")
}

func (c *cancelOnWriteConn) SetWriteDeadline(time.Time) error { return nil }
