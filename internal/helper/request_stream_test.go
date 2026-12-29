package helper

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestRequestStreamContextHelpers(t *testing.T) {
	if RequestStreamFromContext(nil) != nil || RequestStreamFromContext(context.Background()) != nil {
		t.Fatal("missing request stream returned a value")
	}
	fake := &fakeRequestStream{}
	ctx := WithRequestStream(context.Background(), fake)
	if got := RequestStreamFromContext(ctx); got != fake {
		t.Fatalf("RequestStreamFromContext() = %#v, want fake", got)
	}
}

type fakeRequestStream struct{}

func (*fakeRequestStream) SendStream(context.Context, protocol.StreamFrame) error { return nil }
func (*fakeRequestStream) Reader(uint32, protocol.Channel) io.Reader {
	return strings.NewReader("")
}

func TestRequestStreamRoundTrip(t *testing.T) {
	installTestServerHooks(t)
	server, _ := serverWithHandler(t, testLimits(), func(
		ctx context.Context, _ PeerIdentity, request protocol.Request,
	) (any, error) {
		stream := RequestStreamFromContext(ctx)
		if stream == nil {
			return nil, errors.New("request stream missing")
		}
		data, err := io.ReadAll(stream.Reader(2, protocol.ChannelStdin))
		if err != nil {
			return nil, err
		}
		if err := stream.SendStream(ctx, protocol.StreamFrame{
			Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
			Stream: 1, Channel: protocol.ChannelStdout, Seq: 0, Data: data, EOF: true,
		}); err != nil {
			return nil, err
		}
		return map[string]string{"input": string(data)}, nil
	})
	serverConn, clientConn := net.Pipe()
	done := startHandleConn(t, server, serverConn)
	request := validRequest("helper.info")
	writeFrame(t, clientConn, request)
	writeFrame(t, clientConn, protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
		Stream: 2, Channel: protocol.ChannelStdin, Seq: 0, Data: []byte("he"),
	})
	writeFrame(t, clientConn, protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
		Stream: 2, Channel: protocol.ChannelStdin, Seq: 1, Data: []byte("llo"), EOF: true,
	})
	frame, ok := readMessage(t, clientConn).(protocol.StreamFrame)
	if !ok || frame.Stream != 1 || frame.Channel != protocol.ChannelStdout ||
		string(frame.Data) != "hello" || !frame.EOF {
		t.Fatalf("stream frame = %#v", frame)
	}
	response, ok := readMessage(t, clientConn).(protocol.Response)
	if !ok || !response.OK || string(response.Result) != `{"input":"hello"}` {
		t.Fatalf("response = %#v", response)
	}
	_ = clientConn.Close()
	waitChannel(t, done)
}

func TestRequestStreamInboundValidationAndCancellation(t *testing.T) {
	installTestServerHooks(t)
	cases := []struct {
		name    string
		frame   protocol.StreamFrame
		prepare func(*testing.T, net.Conn, protocol.Request)
		code    protocol.ErrorCode
	}{
		{
			name: "wrong id",
			frame: protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: "other",
				Stream: 1, Channel: protocol.ChannelStdin,
			},
			code: protocol.CodeBadFrame,
		},
		{
			name: "sequence gap",
			frame: protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
				Stream: 1, Channel: protocol.ChannelStdin, Seq: 1,
			},
			code: protocol.CodeBadFrame,
		},
		{
			name: "frame after eof",
			frame: protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
				Stream: 1, Channel: protocol.ChannelStdin, Seq: 1,
			},
			prepare: func(t *testing.T, conn net.Conn, request protocol.Request) {
				writeFrame(t, conn, protocol.StreamFrame{
					Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
					Stream: 1, Channel: protocol.ChannelStdin, EOF: true,
				})
			},
			code: protocol.CodeBadFrame,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := serverWithHandler(t, testLimits(), func(
				ctx context.Context, _ PeerIdentity, _ protocol.Request,
			) (any, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			})
			serverConn, clientConn := net.Pipe()
			done := startHandleConn(t, server, serverConn)
			request := validRequest("helper.info")
			writeFrame(t, clientConn, request)
			if tc.prepare != nil {
				tc.prepare(t, clientConn, request)
			}
			writeFrame(t, clientConn, tc.frame)
			response, ok := readMessage(t, clientConn).(protocol.Response)
			if !ok || response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("response = %#v, want %s", response, tc.code)
			}
			_ = clientConn.Close()
			waitChannel(t, done)
		})
	}
}

func TestRequestStreamReaderAndDirectTransport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	extended := atomic.Int32{}
	stream := newServerRequestStream(ctx, nil, "req-1", time.Second, time.Second, func() {
		extended.Add(1)
	})
	reader := stream.Reader(1, protocol.ChannelData)
	if count, err := reader.Read(nil); count != 0 || err != nil {
		t.Fatalf("zero read = %d, %v", count, err)
	}
	stream.queue(streamKey{stream: 1, channel: protocol.ChannelData}) <- protocol.StreamFrame{}
	if count, err := reader.Read(make([]byte, 2)); count != 0 || err != nil {
		t.Fatalf("empty frame read = %d, %v", count, err)
	}
	stream.queue(streamKey{stream: 1, channel: protocol.ChannelData}) <- protocol.StreamFrame{
		Data: []byte("abcd"), EOF: true,
	}
	buffer := make([]byte, 2)
	if count, err := reader.Read(buffer); count != 2 || err != nil || string(buffer) != "ab" {
		t.Fatalf("first chunk = %d %q %v", count, buffer, err)
	}
	if count, err := reader.Read(buffer); count != 2 || err != nil || string(buffer) != "cd" {
		t.Fatalf("pending chunk = %d %q %v", count, buffer, err)
	}
	if count, err := reader.Read(buffer); count != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("eof read = %d, %v", count, err)
	}
	emptyEOF := stream.Reader(3, protocol.ChannelData)
	stream.queue(streamKey{stream: 3, channel: protocol.ChannelData}) <- protocol.StreamFrame{EOF: true}
	if count, err := emptyEOF.Read(buffer); count != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("empty eof read = %d, %v", count, err)
	}
	cancel()
	cancelled := stream.Reader(2, protocol.ChannelData)
	if count, err := cancelled.Read(buffer); count != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read = %d, %v", count, err)
	}
	if extended.Load() != 0 {
		t.Fatalf("unexpected extend calls = %d", extended.Load())
	}

	receiveStream := newServerRequestStream(
		context.Background(), nil, "req-1", time.Second, time.Second, func() {
			extended.Add(1)
		},
	)
	states := make(map[streamKey]*streamState)
	frame := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
		Stream: 3, Channel: protocol.ChannelStdout, Seq: 0, EOF: true,
	}
	if err := receiveStream.receive(frame, states); err != nil || extended.Load() != 1 {
		t.Fatalf("receive() = %v, extend=%d", err, extended.Load())
	}
	if err := receiveStream.receive(frame, states); errorCode(err) != protocol.CodeBadFrame {
		t.Fatalf("duplicate receive = %v", err)
	}
	badID := frame
	badID.ID = "other"
	if err := receiveStream.receive(badID, make(map[streamKey]*streamState)); errorCode(err) != protocol.CodeBadFrame {
		t.Fatalf("receive bad id = %v", err)
	}
	blockedCtx, cancelCause := context.WithCancelCause(context.Background())
	blocked := newServerRequestStream(blockedCtx, nil, "req-1", time.Second, time.Second, nil)
	queued := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
		Stream: 1, Channel: protocol.ChannelStdin,
	}
	blockedStates := make(map[streamKey]*streamState)
	if err := blocked.receive(queued, blockedStates); err != nil {
		t.Fatalf("first receive = %v", err)
	}
	cancelCause(errors.New("stop"))
	second := queued
	second.Seq = 1
	if err := blocked.receive(second, blockedStates); err == nil ||
		err.Error() != "stop" {
		t.Fatalf("blocked receive = %v", err)
	}
}

func errorCode(err error) protocol.ErrorCode {
	detail, _ := protocol.AsErrorDetail(err)
	return detail.Code
}

func TestRequestStreamSendErrors(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	stream := newServerRequestStream(
		context.Background(), serverConn, "req-1", time.Second, time.Second, nil,
	)
	valid := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: "req-1",
		Stream: 1, Channel: protocol.ChannelStdout,
	}
	badID := valid
	badID.ID = "other"
	if err := stream.SendStream(context.Background(), badID); errorCode(err) != protocol.CodeBadFrame {
		t.Fatalf("bad id error = %v", err)
	}
	invalid := valid
	invalid.Channel = protocol.Channel("bad")
	if err := stream.SendStream(context.Background(), invalid); errorCode(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid frame error = %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := stream.SendStream(cancelled, valid); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled send = %v", err)
	}
	go func() {
		message, err := readProto(clientConn)
		if err != nil {
			return
		}
		if frame, ok := message.(protocol.StreamFrame); ok && frame.ID != "req-1" {
			t.Errorf("unexpected frame %#v", frame)
		}
	}()
	if err := stream.SendStream(nil, valid); err != nil {
		t.Fatalf("nil ctx send = %v", err)
	}
	closedClient, closedServer := net.Pipe()
	_ = closedClient.Close()
	closed := newServerRequestStream(
		context.Background(), closedServer, "req-1", time.Second, time.Second, nil,
	)
	if err := closed.SendStream(context.Background(), valid); err == nil {
		t.Fatal("closed send returned nil")
	}
	if err := closed.writeResponse(protocol.Response{
		Kind: protocol.KindResponse, Protocol: protocol.Version, ID: "req-1", OK: true,
		Result: []byte(`{}`),
	}); err == nil {
		t.Fatal("closed response write returned nil")
	}
	_ = closedServer.Close()
}

func TestRequestStreamExtendsDeadline(t *testing.T) {
	installTestServerHooks(t)
	limits := testLimits()
	limits.UnaryTimeout = 30 * time.Millisecond
	limits.StreamIdleTimeout = 500 * time.Millisecond
	server, _ := serverWithHandler(t, limits, func(
		ctx context.Context, _ PeerIdentity, request protocol.Request,
	) (any, error) {
		stream := RequestStreamFromContext(ctx)
		if err := stream.SendStream(ctx, protocol.StreamFrame{
			Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
			Stream: 1, Channel: protocol.ChannelStdout, Data: []byte("progress"),
		}); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
		return map[string]bool{"ok": true}, nil
	})
	serverConn, clientConn := net.Pipe()
	done := startHandleConn(t, server, serverConn)
	writeFrame(t, clientConn, validRequest("helper.info"))
	frame := readMessage(t, clientConn)
	if _, ok := frame.(protocol.StreamFrame); !ok {
		t.Fatalf("first frame = %#v", frame)
	}
	response, ok := readMessage(t, clientConn).(protocol.Response)
	if !ok || !response.OK || string(response.Result) != `{"ok":true}` {
		t.Fatalf("response = %#v", response)
	}
	_ = clientConn.Close()
	waitChannel(t, done)
}

func TestRequestStreamInitialTimeoutStillApplies(t *testing.T) {
	installTestServerHooks(t)
	limits := testLimits()
	limits.UnaryTimeout = 20 * time.Millisecond
	server, _ := serverWithHandler(t, limits, func(
		ctx context.Context, _ PeerIdentity, _ protocol.Request,
	) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	serverConn, clientConn := net.Pipe()
	done := startHandleConn(t, server, serverConn)
	writeFrame(t, clientConn, validRequest("helper.info"))
	response, ok := readMessage(t, clientConn).(protocol.Response)
	if !ok || response.Error == nil || response.Error.Code != protocol.CodeTimeout {
		t.Fatalf("response = %#v", response)
	}
	_ = clientConn.Close()
	waitChannel(t, done)
}

func TestRequestStreamContextCancellationInsideReader(t *testing.T) {
	ctx, cancelCause := context.WithCancelCause(context.Background())
	stream := newServerRequestStream(ctx, nil, "req-1", time.Second, time.Second, nil)
	reader := stream.Reader(9, protocol.ChannelData)
	errCh := make(chan error, 1)
	go func() {
		_, err := reader.Read(make([]byte, 1))
		errCh <- err
	}()
	time.Sleep(10 * time.Millisecond)
	cause := errors.New("reader failed")
	cancelCause(cause)
	if err := <-errCh; !reflect.DeepEqual(err, cause) {
		t.Fatalf("reader error = %v, want %v", err, cause)
	}
}
