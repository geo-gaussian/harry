package ops

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
	"github.com/geo-gaussian/harry/internal/runner"
)

// LimitsHandler exposes closed typed resource limit operations.
type LimitsHandler struct {
	controller limits.Controller
}

// NewLimitsHandler returns production limits operations rooted in the helper.
func NewLimitsHandler(commandRunner runner.CommandRunner) (*LimitsHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("limits handler requires a command runner")
	}
	return &LimitsHandler{controller: limits.New(commandRunner)}, nil
}

// Register adds limits.apply and limits.clear to registry.
func (h *LimitsHandler) Register(registry *Registry) error {
	if h == nil || h.controller == nil {
		return errors.New("limits handler is not configured")
	}
	handlers := map[string]Handler{
		"limits.apply": HandlerFunc(h.apply),
		"limits.clear": HandlerFunc(h.clear),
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

func (h *LimitsHandler) apply(ctx context.Context, call *Call) (any, error) {
	var params helper.LimitsApplyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if !jail.ValidName(params.Jail.Name) {
		return nil, limitsOperationError(fmt.Errorf("%w: %q", limits.ErrInvalidJail, params.Jail.Name))
	}
	return withJailLock(ctx, call, []string{params.Jail.Name}, func() (any, error) {
		if err := authorizeJail(call, params.Jail.ID, params.Jail.Name); err != nil {
			return nil, limitsOperationError(err)
		}
		applied, err := h.controller.Apply(
			ctx, params.Jail, limits.CanonicalLimits(params.Spec),
		)
		if err != nil {
			return nil, limitsOperationError(err)
		}
		return helper.LimitsApplyResult{Applied: applied.ResourceConfig()}, nil
	})
}

func (h *LimitsHandler) clear(ctx context.Context, call *Call) (any, error) {
	var params helper.LimitsClearParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if !jail.ValidName(params.Jail.Name) {
		return nil, limitsOperationError(fmt.Errorf("%w: %q", limits.ErrInvalidJail, params.Jail.Name))
	}
	return withJailLock(ctx, call, []string{params.Jail.Name}, func() (any, error) {
		if err := authorizeJail(call, params.Jail.ID, params.Jail.Name); err != nil {
			return nil, limitsOperationError(err)
		}
		if err := h.controller.Clear(ctx, params.Jail); err != nil {
			return nil, limitsOperationError(err)
		}
		return struct{}{}, nil
	})
}

func limitsOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, limits.ErrInvalidLimit), errors.Is(err, limits.ErrInvalidJail):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, limits.ErrUnsupportedControl):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	case errors.Is(err, limits.ErrControlFailed):
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: err.Error()}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "limits operation failed"}
	}
}
