package ops

import (
	"context"
	"errors"
	"sort"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
)

// Register adds jail lifecycle operations to registry.
func (h *JailHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("jail handler is not configured")
	}
	handlers := map[string]Handler{
		"jail.list":    HandlerFunc(h.list),
		"jail.start":   HandlerFunc(h.start),
		"jail.stop":    HandlerFunc(h.stop),
		"jail.remove":  HandlerFunc(h.remove),
		"jail.exec":    HandlerFunc(h.exec),
		"jail.attach":  HandlerFunc(h.attach),
		"jail.copy":    HandlerFunc(h.copy),
		"jail.top":     HandlerFunc(h.top),
		"jail.rename":  HandlerFunc(h.rename),
		"jail.pause":   HandlerFunc(h.pause),
		"jail.unpause": HandlerFunc(h.unpause),
		"jail.wait":    HandlerFunc(h.wait),
		"jail.prune":   HandlerFunc(h.prune),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *JailHandler) list(ctx context.Context, call *Call) (any, error) {
	if err := decodeCallParams(call, &struct{}{}); err != nil {
		return nil, err
	}
	runtimes, err := h.backend.List(ctx)
	if err != nil {
		return nil, jailOperationError(err)
	}
	visible, err := visibleJails(call, runtimes)
	if err != nil {
		return nil, jailOperationError(err)
	}
	return helper.JailListResult{Jails: visible}, nil
}

func (h *JailHandler) start(ctx context.Context, call *Call) (any, error) {
	var params helper.JailStartParams
	if err := decodeCallParams(call, &params); err != nil {
		helper.SetAuditDetail(ctx, "capabilities=none")
		return nil, err
	}
	recordJailCapabilityAudit(ctx, params.Capabilities)
	if err := validateJailStart(call, params); err != nil {
		return nil, err
	}
	descriptor := helper.RequestDescriptorFromContext(ctx)
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return withJailLock(ctx, call, []string{params.Name}, func() (any, error) {
			created, err := claimJail(ctx, call, params.ID, params.Name)
			if err != nil {
				return nil, jailOperationError(err)
			}
			return h.startClaimed(ctx, call, params, descriptor, created)
		})
	})
}

func (h *JailHandler) stop(ctx context.Context, call *Call) (any, error) {
	var params helper.JailStopParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
			if err := authorizeJail(call, "", params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			stopErr := h.backend.Stop(ctx, params)
			if stopErr != nil && !errors.Is(stopErr, jail.ErrNotFound) {
				return nil, jailOperationError(stopErr)
			}
			if err := h.detachStoppedJail(ctx, call, params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			if stopErr != nil && h.memberships == nil {
				return nil, jailOperationError(stopErr)
			}
			return struct{}{}, nil
		})
	})
}

func (h *JailHandler) remove(ctx context.Context, call *Call) (any, error) {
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
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return withJailLock(ctx, call, []string{params.Ref}, func() (any, error) {
			if err := authorizeJail(call, params.ID, params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			if err := h.backend.Remove(ctx, params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			if err := h.cleanupRemovedMemberships(ctx, call, params.ID, params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			if err := removeJailOwnership(ctx, call, params.ID, params.Ref); err != nil {
				return nil, jailOperationError(err)
			}
			return struct{}{}, nil
		})
	})
}

func (h *JailHandler) rename(ctx context.Context, call *Call) (any, error) {
	var params helper.JailRenameParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateJailRef(params.Ref); err != nil {
		return nil, err
	}
	if !jail.ValidName(params.NewName) {
		return nil, invalidBuildArgument("jail name is invalid")
	}
	if err := validateOptionalJailID(params.ID); err != nil {
		return nil, err
	}
	if params.Ref == params.NewName {
		return struct{}{}, nil
	}
	return withJailLock(ctx, call, []string{params.Ref, params.NewName}, func() (any, error) {
		if err := authorizeJailRename(call, params.ID, params.Ref, params.NewName); err != nil {
			return nil, jailOperationError(err)
		}
		if err := h.backend.Rename(ctx, params); err != nil {
			return nil, jailOperationError(err)
		}
		if err := renameJailOwnership(ctx, call, params.ID, params.Ref, params.NewName); err != nil {
			rollback := h.backend.Rename(ctx, helper.JailRenameParams{
				ID: params.ID, Ref: params.NewName, NewName: params.Ref,
			})
			return nil, jailOperationError(errors.Join(err, rollback))
		}
		return struct{}{}, nil
	})
}
