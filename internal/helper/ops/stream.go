package ops

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// StreamSink delivers one validated stream frame to the helper transport.
type StreamSink func(context.Context, protocol.StreamFrame) error

type streamKey struct {
	stream  uint32
	channel protocol.Channel
}

type streamState struct {
	nextSeq uint64
	eof     bool
}

// Streamer frames bounded, ordered domain output or input chunks for one
// helper request and delivers them to a transport sink.
type Streamer struct {
	id       string
	maxBytes int
	emit     StreamSink
	mu       sync.Mutex
	states   map[streamKey]*streamState
}

// NewStreamer validates the request ID, chunk limit and sink.
func NewStreamer(id string, maxBytes int, emit StreamSink) (*Streamer, error) {
	if emit == nil {
		return nil, errors.New("stream sink must not be nil")
	}
	if maxBytes <= 0 || maxBytes > protocol.MaxStreamBytes {
		return nil, protocol.ErrorDetail{
			Code:    protocol.CodeInvalidArgument,
			Message: fmt.Sprintf("stream chunk limit must be between 1 and %d", protocol.MaxStreamBytes),
		}
	}
	probe := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: id, Channel: protocol.ChannelStdout,
	}
	if err := probe.Validate(); err != nil {
		return nil, err
	}
	return &Streamer{
		id: id, maxBytes: maxBytes, emit: emit, states: make(map[streamKey]*streamState),
	}, nil
}

// Write splits data into bounded frames with increasing per-stream sequence
// numbers.
func (s *Streamer) Write(ctx context.Context, stream uint32, channel protocol.Channel, data []byte) error {
	if s == nil {
		return errors.New("stream writer is not configured")
	}
	if len(data) == 0 {
		return s.emitFrame(ctx, stream, channel, nil, false)
	}
	for offset := 0; offset < len(data); {
		end := offset + s.maxBytes
		if end > len(data) {
			end = len(data)
		}
		if err := s.emitFrame(ctx, stream, channel, data[offset:end], false); err != nil {
			return err
		}
		offset = end
	}
	return nil
}

// Close emits the terminal EOF frame for the stream and channel.
func (s *Streamer) Close(ctx context.Context, stream uint32, channel protocol.Channel) error {
	return s.emitFrame(ctx, stream, channel, nil, true)
}

func (s *Streamer) emitFrame(
	ctx context.Context, stream uint32, channel protocol.Channel, data []byte, eof bool,
) error {
	if s == nil || s.emit == nil {
		return errors.New("stream writer is not configured")
	}
	if ctx == nil {
		return errors.New("stream context must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	key := streamKey{stream: stream, channel: channel}
	state := s.states[key]
	if state == nil {
		state = &streamState{}
		s.states[key] = state
	}
	if state.eof {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper stream is already closed"}
	}
	frame := protocol.StreamFrame{
		Kind: protocol.KindStream, Protocol: protocol.Version, ID: s.id,
		Stream: stream, Channel: channel, Seq: state.nextSeq, Data: data, EOF: eof,
	}
	if err := frame.Validate(); err != nil {
		return err
	}
	if err := s.emit(ctx, frame); err != nil {
		return fmt.Errorf("emitting helper stream frame: %w", err)
	}
	state.nextSeq++
	state.eof = eof
	return nil
}
