package helper

import (
	"context"
	"io"
	"net"
	"sync"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// RequestStream carries ordered stream frames for one in-flight helper request.
type RequestStream interface {
	SendStream(ctx context.Context, frame protocol.StreamFrame) error
	Reader(stream uint32, channel protocol.Channel) io.Reader
}

type requestStreamKey struct{}

// WithRequestStream attaches a request stream transport to ctx.
func WithRequestStream(ctx context.Context, stream RequestStream) context.Context {
	return context.WithValue(ctx, requestStreamKey{}, stream)
}

// RequestStreamFromContext returns the request stream transport attached to ctx.
func RequestStreamFromContext(ctx context.Context) RequestStream {
	if ctx == nil {
		return nil
	}
	stream, _ := ctx.Value(requestStreamKey{}).(RequestStream)
	return stream
}

type serverRequestStream struct {
	conn          net.Conn
	id            string
	ctx           context.Context
	unaryTimeout  time.Duration
	streamTimeout time.Duration
	extend        func()
	writeMu       sync.Mutex
	queueMu       sync.Mutex
	queues        map[streamKey]chan protocol.StreamFrame
}

type inboundStreamReader struct {
	stream  *serverRequestStream
	key     streamKey
	pending []byte
	eof     bool
}

func newServerRequestStream(
	ctx context.Context,
	conn net.Conn,
	id string,
	unaryTimeout, streamTimeout time.Duration,
	extend func(),
) *serverRequestStream {
	return &serverRequestStream{
		conn: conn, id: id, ctx: ctx, unaryTimeout: unaryTimeout,
		streamTimeout: streamTimeout, extend: extend,
		queues: make(map[streamKey]chan protocol.StreamFrame),
	}
}

func (s *serverRequestStream) queue(key streamKey) chan protocol.StreamFrame {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	queue := s.queues[key]
	if queue == nil {
		queue = make(chan protocol.StreamFrame, 1)
		s.queues[key] = queue
	}
	return queue
}

func (s *serverRequestStream) receive(
	frame protocol.StreamFrame, states map[streamKey]*streamState,
) error {
	if frame.ID != s.id {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper stream id mismatch"}
	}
	key := streamKey{stream: frame.Stream, channel: frame.Channel}
	state := states[key]
	if state == nil {
		state = &streamState{}
		states[key] = state
	}
	if state.eof || frame.Seq != state.nextSeq {
		return protocol.ErrorDetail{
			Code: protocol.CodeBadFrame, Message: "helper stream sequence or EOF is invalid",
		}
	}
	state.nextSeq++
	state.eof = frame.EOF
	if s.extend != nil {
		s.extend()
	}
	select {
	case s.queue(key) <- frame:
		return nil
	case <-s.ctx.Done():
		return s.contextError()
	}
}

func (s *serverRequestStream) contextError() error {
	return context.Cause(s.ctx)
}

// SendStream writes one validated stream frame to the request connection.
func (s *serverRequestStream) SendStream(ctx context.Context, frame protocol.StreamFrame) error {
	if frame.ID != s.id {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper stream id mismatch"}
	}
	if err := frame.Validate(); err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if s.extend != nil {
		s.extend()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeMessage(s.conn, time.Now().Add(s.streamTimeout), frame)
}

// Reader returns a blocking reader over one inbound stream channel.
func (s *serverRequestStream) Reader(stream uint32, channel protocol.Channel) io.Reader {
	return &inboundStreamReader{
		stream: s, key: streamKey{stream: stream, channel: channel},
	}
}

func (s *serverRequestStream) writeResponse(response protocol.Response) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeMessage(s.conn, time.Now().Add(s.unaryTimeout), response)
}

func (r *inboundStreamReader) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if len(r.pending) > 0 {
		count := copy(buffer, r.pending)
		r.pending = r.pending[count:]
		return count, nil
	}
	if r.eof {
		return 0, io.EOF
	}
	select {
	case <-r.stream.ctx.Done():
		return 0, r.stream.contextError()
	case frame := <-r.stream.queue(r.key):
		r.eof = frame.EOF
		if len(frame.Data) == 0 {
			if r.eof {
				return 0, io.EOF
			}
			return 0, nil
		}
		count := copy(buffer, frame.Data)
		if count < len(frame.Data) {
			r.pending = append(r.pending[:0], frame.Data[count:]...)
		}
		return count, nil
	}
}

type requestDeadline struct {
	mu     sync.Mutex
	timer  *time.Timer
	cancel context.CancelCauseFunc
}

func newRequestDeadline(timeout time.Duration, cancel context.CancelCauseFunc) *requestDeadline {
	deadline := &requestDeadline{cancel: cancel}
	deadline.timer = time.AfterFunc(timeout, func() { cancel(errRequestTimeout) })
	return deadline
}

func (d *requestDeadline) extend(timeout time.Duration) {
	d.mu.Lock()
	d.timer.Reset(timeout)
	d.mu.Unlock()
}

func (d *requestDeadline) stop() {
	d.mu.Lock()
	d.timer.Stop()
	d.mu.Unlock()
}

func watchRequest(
	ctx context.Context, conn net.Conn, requestID string,
	cancel context.CancelCauseFunc, transport *serverRequestStream,
) {
	states := make(map[streamKey]*streamState)
	for {
		body, err := protocol.ReadFrame(conn)
		if err != nil {
			cancel(readFailureCause(err))
			return
		}
		message, err := protocol.DecodeMessage(body)
		if err != nil {
			cancel(readFailureCause(err))
			return
		}
		switch frame := message.(type) {
		case protocol.CancelFrame:
			if frame.ID != requestID {
				cancel(protocol.ErrorDetail{
					Code: protocol.CodeBadFrame, Message: "expected a matching cancel frame",
				})
				return
			}
			cancel(errRequestCancelled)
			return
		case protocol.StreamFrame:
			if err := transport.receive(frame, states); err != nil {
				cancel(err)
				return
			}
		default:
			cancel(protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "expected a matching cancel frame"})
			return
		}
	}
}
