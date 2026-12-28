package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// StreamHandler receives each validated inbound stream frame in order.
type StreamHandler func(protocol.StreamFrame) error

type streamKey struct {
	stream  uint32
	channel protocol.Channel
}

type streamState struct {
	nextSeq uint64
	eof     bool
}

// Session is one operation connection with ordered outgoing and incoming
// stream frames, cancellation and a terminal Receive call.
type Session struct {
	conn              net.Conn
	id                string
	streamIdleTimeout time.Duration
	writeMu           sync.Mutex
	outgoing          map[streamKey]*streamState
	incoming          map[streamKey]*streamState
	canceled          map[uint32]bool
}

// Send writes one bounded stream frame with the next sequence number for its
// stream and channel.
func (s *Session) Send(
	ctx context.Context, stream uint32, channel protocol.Channel, data []byte, eof bool,
) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.canceled[stream] {
		return protocol.ErrorDetail{Code: protocol.CodeCancelled, Message: "helper stream is cancelled"}
	}
	key := streamKey{stream: stream, channel: channel}
	state := s.outgoing[key]
	if state == nil {
		state = &streamState{}
		s.outgoing[key] = state
	}
	if state.eof {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper stream is already closed"}
	}
	frame := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: s.id,
		Stream: stream, Channel: channel, Seq: state.nextSeq, Data: data, EOF: eof,
	}
	body, err := protocol.EncodeMessage(frame)
	if err != nil {
		return mapProtocolError(err)
	}
	if err := s.writeFrame(ctx, body); err != nil {
		return err
	}
	state.nextSeq++
	state.eof = eof
	return nil
}

// Cancel sends a cancellation frame for stream.
func (s *Session) Cancel(ctx context.Context, stream uint32) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.writeCancel(ctx, stream); err != nil {
		return err
	}
	s.canceled[stream] = true
	return nil
}

func (s *Session) writeCancel(ctx context.Context, stream uint32) error {
	frame := protocol.CancelFrame{
		Kind: protocol.KindCancel, Protocol: protocol.Version, ID: s.id, Stream: stream,
	}
	body, err := protocol.EncodeMessage(frame)
	if err != nil {
		return mapProtocolError(err)
	}
	return s.writeFrame(ctx, body)
}

func (s *Session) cancelBestEffort(stream uint32) {
	ctx, cancel := context.WithTimeout(context.Background(), clientCancelTimeout)
	defer cancel()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.writeCancel(ctx, stream)
}

func (s *Session) writeFrame(ctx context.Context, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(s.streamIdleTimeout)
	if set, ok := ctx.Deadline(); ok && set.Before(deadline) {
		deadline = set
	}
	_ = s.conn.SetWriteDeadline(deadline)
	if err := protocol.WriteFrame(s.conn, body); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: writing helper frame: %v", ErrHelperUnavailable, err)
	}
	_ = s.conn.SetWriteDeadline(time.Time{})
	return nil
}

// Close closes the session connection.
func (s *Session) Close() error { return s.conn.Close() }

// Receive delivers inbound stream frames to handler and returns the decoded
// response result. Receive is terminal and closes the session on return.
func (s *Session) Receive(ctx context.Context, handler StreamHandler, result any) error {
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetReadDeadline(time.Now()) })
	defer stop()
	for {
		if err := ctx.Err(); err != nil {
			s.cancelBestEffort(0)
			return err
		}
		deadline := time.Now().Add(s.streamIdleTimeout)
		_ = s.conn.SetReadDeadline(deadline)
		body, err := protocol.ReadFrame(s.conn)
		if err != nil {
			if ctx.Err() != nil {
				s.cancelBestEffort(0)
				return ctx.Err()
			}
			if !time.Now().Before(deadline) {
				return protocol.ErrorDetail{
					Code: protocol.CodeTimeout, Message: "helper stream timed out", Retryable: true,
				}
			}
			return clientReadError(err)
		}
		message, err := protocol.DecodeMessage(body)
		if err != nil {
			return mapProtocolError(err)
		}
		switch message := message.(type) {
		case protocol.StreamFrame:
			if err := s.acceptStream(message); err != nil {
				return err
			}
			if handler == nil {
				return protocol.ErrorDetail{
					Code: protocol.CodeBadFrame, Message: "unexpected helper stream frame",
				}
			}
			if err := handler(message); err != nil {
				s.cancelBestEffort(message.Stream)
				return err
			}
		case protocol.Response:
			return s.finishResponse(message, result)
		default:
			return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unexpected helper frame"}
		}
	}
}

func (s *Session) acceptStream(frame protocol.StreamFrame) error {
	if frame.ID != s.id {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper stream id mismatch"}
	}
	key := streamKey{stream: frame.Stream, channel: frame.Channel}
	state := s.incoming[key]
	if state == nil {
		state = &streamState{}
		s.incoming[key] = state
	}
	if state.eof || frame.Seq != state.nextSeq {
		return protocol.ErrorDetail{
			Code: protocol.CodeBadFrame, Message: "helper stream sequence or EOF is invalid",
		}
	}
	state.nextSeq++
	state.eof = frame.EOF
	return nil
}

func (s *Session) finishResponse(response protocol.Response, result any) error {
	if response.ID != s.id {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper response id mismatch"}
	}
	if response.Error != nil {
		return mapProtocolError(*response.Error)
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		return fmt.Errorf("decoding helper result: %w", err)
	}
	return nil
}
