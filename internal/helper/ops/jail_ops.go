package ops

import (
	"context"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func (h *JailHandler) exec(ctx context.Context, call *Call) (any, error) {
	var params helper.JailExecParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	if err := validateJailExecCommand(params.Command); err != nil {
		return nil, invalidBuildArgument(err.Error())
	}
	code, err := h.serveJailStream(ctx, call, params)
	if err != nil {
		return nil, err
	}
	return helper.JailExitResult{ExitCode: code}, nil
}

func (h *JailHandler) attach(ctx context.Context, call *Call) (any, error) {
	var params helper.JailAttachParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	command := []string{"/bin/sh"}
	attached := true
	if params.NoStdin {
		command = []string{"/bin/sh", "-c", "exec /bin/sh </dev/null"}
		attached = false
	}
	code, err := h.serveJailStream(ctx, call, helper.JailExecParams{
		Ref: params.Ref, Command: command, Attached: attached,
	})
	if err != nil {
		return nil, err
	}
	return helper.JailExitResult{ExitCode: code}, nil
}

func (h *JailHandler) serveJailStream(
	ctx context.Context, call *Call, params helper.JailExecParams,
) (int, error) {
	streamer, err := newJailStreamer(ctx, call)
	if err != nil {
		return 0, jailOperationError(err)
	}
	var input io.Reader
	if params.Attached {
		input = helper.RequestStreamFromContext(ctx).Reader(
			jailOperationStream, protocol.ChannelStdin,
		)
	}
	stdout := &jailStreamWriter{
		ctx: ctx, streamer: streamer, channel: protocol.ChannelStdout,
	}
	stderr := &jailStreamWriter{
		ctx: ctx, streamer: streamer, channel: protocol.ChannelStderr,
	}
	code := 0
	_, err = withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
		if err := authorizeJail(call, "", params.Ref); err != nil {
			return nil, jailOperationError(err)
		}
		value, err := h.backend.Exec(ctx, params, input, stdout, stderr)
		if err != nil {
			return nil, jailOperationError(err)
		}
		code = value
		return struct{}{}, nil
	})
	if err != nil {
		return 0, err
	}
	if err := streamer.Close(ctx, jailOperationStream, protocol.ChannelStdout); err != nil {
		return 0, jailOperationError(err)
	}
	if err := streamer.Close(ctx, jailOperationStream, protocol.ChannelStderr); err != nil {
		return 0, jailOperationError(err)
	}
	return code, nil
}

func (h *JailHandler) top(ctx context.Context, call *Call) (any, error) {
	var params helper.JailTopParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	args, err := jail.ValidateTopArgs(params.Args)
	if err != nil {
		return nil, invalidBuildArgument(err.Error())
	}
	streamer, err := newJailStreamer(ctx, call)
	if err != nil {
		return nil, jailOperationError(err)
	}
	writer := &jailStreamWriter{ctx: ctx, streamer: streamer, channel: protocol.ChannelStdout}
	var result helper.JailTopResult
	_, err = withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
		if err := authorizeJail(call, "", params.Ref); err != nil {
			return nil, jailOperationError(err)
		}
		value, err := h.backend.Top(ctx, params.Ref, args, writer)
		if err != nil {
			return nil, jailOperationError(err)
		}
		result = value
		return struct{}{}, nil
	})
	if err != nil {
		return nil, err
	}
	if err := streamer.Close(ctx, jailOperationStream, protocol.ChannelStdout); err != nil {
		return nil, jailOperationError(err)
	}
	return result, nil
}

func validateJailExecCommand(command []string) error {
	if len(command) == 0 {
		return fmt.Errorf("%w: command is empty", jail.ErrInvalidParams)
	}
	for _, argument := range command {
		for _, char := range argument {
			if char == '\n' || char == '\r' || char == '\t' {
				continue
			}
			if char < 0x20 || char == 0x7f {
				return fmt.Errorf("%w: command arguments cannot contain control characters", jail.ErrInvalidParams)
			}
		}
	}
	return nil
}
