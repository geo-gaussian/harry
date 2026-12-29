package ops

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func (h *JailHandler) copy(ctx context.Context, call *Call) (any, error) {
	var params helper.JailCopyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	if err := validateOptionalJailID(params.ID); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	if err := validateJailCopyPath(params.Path); err != nil {
		return nil, err
	}
	if params.Direction != "in" && params.Direction != "out" {
		return nil, invalidBuildArgument("jail copy direction is invalid")
	}
	if params.BaseName != "" && !validCopyBaseName(params.BaseName) {
		return nil, invalidBuildArgument("jail copy base name is invalid")
	}
	if params.Direction == "in" && !params.Stream && params.BaseName == "" {
		return nil, invalidBuildArgument("jail copy base name is required")
	}
	return withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
		if err := authorizeJail(call, params.ID, params.Ref); err != nil {
			return nil, jailOperationError(err)
		}
		if params.Direction == "in" {
			stream := helper.RequestStreamFromContext(ctx)
			if stream == nil {
				return nil, protocol.ErrorDetail{
					Code: protocol.CodeInternal, Message: "request stream is unavailable",
				}
			}
			archive := stream.Reader(jailOperationStream, protocol.ChannelData)
			if err := h.backend.CopyIn(
				ctx, params, archive, int(call.Peer.UID), int(call.Peer.GID),
			); err != nil {
				return nil, jailOperationError(err)
			}
			return struct{}{}, nil
		}
		streamer, err := newJailStreamer(ctx, call)
		if err != nil {
			return nil, jailOperationError(err)
		}
		writer := &jailStreamWriter{
			ctx: ctx, streamer: streamer, channel: protocol.ChannelData,
		}
		if err := h.backend.CopyOut(ctx, params, writer); err != nil {
			return nil, jailOperationError(err)
		}
		if err := streamer.Close(ctx, jailOperationStream, protocol.ChannelData); err != nil {
			return nil, jailOperationError(err)
		}
		return struct{}{}, nil
	})
}

func (h *JailHandler) pause(ctx context.Context, call *Call) (any, error) {
	return h.setPaused(ctx, call, true)
}

func (h *JailHandler) unpause(ctx context.Context, call *Call) (any, error) {
	return h.setPaused(ctx, call, false)
}

func (h *JailHandler) setPaused(ctx context.Context, call *Call, pause bool) (any, error) {
	var params helper.JailRefParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	if err := validateOptionalJailID(params.ID); err != nil {
		return nil, err
	}
	return withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
		if err := authorizeJail(call, params.ID, params.Ref); err != nil {
			return nil, jailOperationError(err)
		}
		var err error
		if pause {
			err = h.backend.Pause(ctx, params.Ref)
		} else {
			err = h.backend.Unpause(ctx, params.Ref)
		}
		if err != nil {
			return nil, jailOperationError(err)
		}
		return struct{}{}, nil
	})
}

func (h *JailHandler) wait(ctx context.Context, call *Call) (any, error) {
	var params helper.JailWaitParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	return withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
		if err := authorizeJail(call, "", params.Ref); err != nil {
			return nil, jailOperationError(err)
		}
		result, err := h.backend.Wait(ctx, params)
		if err != nil {
			return nil, jailOperationError(err)
		}
		return result, nil
	})
}

func (h *JailHandler) prune(ctx context.Context, call *Call) (any, error) {
	var params helper.JailPruneParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if len(params.Refs) == 0 {
		return nil, invalidBuildArgument("jail prune requires references")
	}
	for _, ref := range params.Refs {
		if err := validateJailRef(ref); err != nil {
			return nil, err
		}
	}
	result := helper.JailPruneResult{
		Removed: make([]string, 0, len(params.Refs)),
		Failed:  make([]string, 0),
	}
	for _, ref := range params.Refs {
		_, err := withJailLock(ctx, call, []string{ref}, func() (any, error) {
			if err := authorizeJail(call, "", ref); err != nil {
				return nil, jailOperationError(err)
			}
			if err := h.backend.Remove(ctx, ref); err != nil {
				return nil, jailOperationError(err)
			}
			if err := removeJailOwnership(ctx, call, "", ref); err != nil {
				return nil, jailOperationError(err)
			}
			return struct{}{}, nil
		})
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			result.Failed = append(result.Failed, ref)
			continue
		}
		result.Removed = append(result.Removed, ref)
	}
	return result, nil
}

func validateJailCopyPath(value string) error {
	if value == "" || !strings.HasPrefix(value, "/") || path.Clean(value) != value ||
		strings.IndexFunc(value, func(char rune) bool {
			return char < 0x20 || char == 0x7f
		}) >= 0 {
		return invalidBuildArgument("jail copy path is invalid")
	}
	return nil
}

func validCopyBaseName(value string) bool {
	return value != "." && value != ".." && path.Base(value) == value &&
		strings.IndexFunc(value, func(char rune) bool {
			return char < 0x20 || char == 0x7f
		}) < 0
}
