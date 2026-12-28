package ops

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestStreamerConstructionValidation(t *testing.T) {
	sink := func(context.Context, protocol.StreamFrame) error { return nil }
	if _, err := NewStreamer("req-1", 4, nil); err == nil {
		t.Fatal("nil sink accepted")
	}
	for _, limit := range []int{0, -1, protocol.MaxStreamBytes + 1} {
		if _, err := NewStreamer("req-1", limit, sink); errorDetailCode(t, err) != protocol.CodeInvalidArgument {
			t.Fatalf("invalid chunk limit %d accepted: %v", limit, err)
		}
	}
	if _, err := NewStreamer("", 4, sink); err == nil {
		t.Fatal("invalid request id accepted")
	}
	streamer, err := NewStreamer("req-1", 4, sink)
	if err != nil || streamer == nil {
		t.Fatalf("NewStreamer(valid) = %v, %v", streamer, err)
	}
}

func TestStreamerFramesChunksChannelsAndEOF(t *testing.T) {
	var frames []protocol.StreamFrame
	streamer, err := NewStreamer("req-1", 4, func(_ context.Context, frame protocol.StreamFrame) error {
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := streamer.Write(ctx, 2, protocol.ChannelStdout, []byte("12345678")); err != nil {
		t.Fatalf("Write(chunks) = %v", err)
	}
	if err := streamer.Write(ctx, 2, protocol.ChannelStdout, nil); err != nil {
		t.Fatalf("Write(empty) = %v", err)
	}
	if err := streamer.Close(ctx, 2, protocol.ChannelStdout); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := streamer.Write(ctx, 2, protocol.ChannelStdout, []byte("late")); errorDetailCode(
		t, err,
	) != protocol.CodeBadFrame {
		t.Fatalf("Write(after EOF) = %v", err)
	}
	if err := streamer.Close(ctx, 2, protocol.ChannelStdout); errorDetailCode(t, err) != protocol.CodeBadFrame {
		t.Fatalf("Close(after EOF) = %v", err)
	}
	if err := streamer.Write(ctx, 2, protocol.ChannelStderr, []byte("ok")); err != nil {
		t.Fatalf("Write(other channel) = %v", err)
	}
	if len(frames) != 5 {
		t.Fatalf("frame count = %d frames=%+v", len(frames), frames)
	}
	wantData := []string{"1234", "5678", "", "", "ok"}
	for index, want := range wantData {
		if frames[index].ID != "req-1" || string(frames[index].Data) != want {
			t.Fatalf("frame %d = %+v, want data %q", index, frames[index], want)
		}
	}
	if frames[0].Seq != 0 || frames[1].Seq != 1 || frames[2].Seq != 2 || frames[3].Seq != 3 ||
		!frames[3].EOF || frames[4].Seq != 0 || frames[4].Channel != protocol.ChannelStderr {
		t.Fatalf("frame ordering or channel metadata is wrong: %+v", frames)
	}
}

func TestStreamerFailures(t *testing.T) {
	if err := (*Streamer)(nil).Write(context.Background(), 1, protocol.ChannelStdout, nil); err == nil {
		t.Fatal("nil streamer wrote")
	}
	if err := (*Streamer)(nil).Close(context.Background(), 1, protocol.ChannelStdout); err == nil {
		t.Fatal("nil streamer closed")
	}
	var zero Streamer
	if err := zero.Close(context.Background(), 1, protocol.ChannelStdout); err == nil {
		t.Fatal("empty streamer closed")
	}
	fail := errors.New("sink failed")
	shouldFail := true
	var frames []protocol.StreamFrame
	streamer, err := NewStreamer("req-1", 4, func(_ context.Context, frame protocol.StreamFrame) error {
		if shouldFail {
			return fail
		}
		frames = append(frames, frame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := streamer.Write(nil, 1, protocol.ChannelStdout, []byte("x")); err == nil {
		t.Fatal("nil context write accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := streamer.Write(canceled, 1, protocol.ChannelStdout, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write = %v", err)
	}
	if err := streamer.Write(context.Background(), 1, protocol.Channel("bad"), []byte("x")); errorDetailCode(
		t, err,
	) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid channel write = %v", err)
	}
	if err := streamer.Write(context.Background(), 1, protocol.ChannelStdout, []byte("x")); !errors.Is(err, fail) {
		t.Fatalf("sink failure = %v", err)
	}
	shouldFail = false
	if err := streamer.Write(
		context.Background(), 1, protocol.ChannelStdout, []byte(strings.Repeat("x", 8)),
	); err != nil {
		t.Fatalf("retry write = %v", err)
	}
	if len(frames) != 2 || frames[0].Seq != 0 || frames[1].Seq != 1 {
		t.Fatalf("retried frames = %+v", frames)
	}
}
