package ops

import (
	"context"
	"errors"
	"os"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
)

func (h *JailHandler) dropCreatedOwnership(
	ctx context.Context, call *Call, params helper.JailStartParams, created bool,
) {
	if created {
		_ = removeJailOwnership(ctx, call, params.ID, params.Name)
	}
}

func (h *JailHandler) startClaimed(
	ctx context.Context, call *Call, params helper.JailStartParams,
	log *os.File, created bool,
) (any, error) {
	var endpoints []jail.NetworkEndpoint
	if params.NetworkMode == jail.NetworkModeVNET {
		if h.memberships == nil {
			h.dropCreatedOwnership(ctx, call, params, created)
			return nil, invalidBuildArgument("VNET jail requires membership support")
		}
		prepared, err := h.memberships.PrepareStart(ctx, call, params.ID)
		if err != nil {
			h.dropCreatedOwnership(context.WithoutCancel(ctx), call, params, created)
			return nil, jailOperationError(err)
		}
		if len(prepared) == 0 {
			h.dropCreatedOwnership(ctx, call, params, created)
			return nil, invalidBuildArgument("VNET jail requires at least one network membership")
		}
		endpoints = prepared
		params.NetworkEndpoints = endpoints
	}
	result, startErr := h.backend.Start(ctx, params, log)
	if startErr != nil {
		cleanupCtx := context.WithoutCancel(ctx)
		var cleanup error
		if params.NetworkMode == jail.NetworkModeVNET {
			cleanup = h.memberships.DetachJail(cleanupCtx, call, params.ID)
		}
		h.dropCreatedOwnership(cleanupCtx, call, params, created)
		return nil, jailOperationError(errors.Join(startErr, cleanup))
	}
	if params.NetworkMode == jail.NetworkModeVNET {
		if err := h.memberships.Configure(ctx, call, params.Name, endpoints); err != nil {
			cleanupCtx := context.WithoutCancel(ctx)
			removeErr := h.backend.Remove(cleanupCtx, params.Name)
			detachErr := h.memberships.DetachJail(cleanupCtx, call, params.ID)
			h.dropCreatedOwnership(cleanupCtx, call, params, created)
			return nil, jailOperationError(errors.Join(err, removeErr, detachErr))
		}
	}
	return result, nil
}

func (h *JailHandler) detachStoppedJail(ctx context.Context, call *Call, ref string) error {
	if h.memberships == nil {
		return nil
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return err
	}
	index := findJailRecord(&ownership, "", ref)
	if index < 0 {
		return nil
	}
	return h.memberships.DetachJail(ctx, call, ownership.Records[index].ID)
}
