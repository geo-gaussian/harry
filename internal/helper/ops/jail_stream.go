package ops

import (
	"context"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const jailOperationStream uint32 = 1

type jailStreamWriter struct {
	ctx      context.Context
	streamer *Streamer
	channel  protocol.Channel
}

func (w *jailStreamWriter) Write(data []byte) (int, error) {
	if err := w.streamer.Write(w.ctx, jailOperationStream, w.channel, data); err != nil {
		return 0, err
	}
	return len(data), nil
}

func newJailStreamer(ctx context.Context, call *Call) (*Streamer, error) {
	stream := helper.RequestStreamFromContext(ctx)
	if stream == nil {
		return nil, protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "request stream is unavailable",
		}
	}
	limits := call.Framework.Policy().Limits
	return NewStreamer(call.Request.ID, limits.MaxStreamBytes,
		func(streamCtx context.Context, frame protocol.StreamFrame) error {
			return stream.SendStream(streamCtx, frame)
		})
}
