package ops

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// Call is one authenticated helper operation invocation.
type Call struct {
	Peer      helper.PeerIdentity
	Request   protocol.Request
	Framework *Framework
}

// Decode strictly decodes request params into target.
func (c *Call) Decode(target any) error { return helper.DecodeParams(c.Request.Params, target) }

// Handler processes one typed helper operation.
type Handler interface {
	Handle(ctx context.Context, call *Call) (any, error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(context.Context, *Call) (any, error)

// Handle implements Handler.
func (f HandlerFunc) Handle(ctx context.Context, call *Call) (any, error) {
	return f(ctx, call)
}

// Registry maps closed allowlisted operations to typed handlers.
type Registry struct {
	mu        sync.RWMutex
	framework *Framework
	handlers  map[string]Handler
}

// NewRegistry creates an empty closed operation registry.
func NewRegistry(framework *Framework) (*Registry, error) {
	if framework == nil {
		return nil, errors.New("operation registry requires a framework")
	}
	return &Registry{framework: framework, handlers: make(map[string]Handler)}, nil
}

// Register adds one allowlisted operation handler and rejects duplicates.
func (r *Registry) Register(operation string, handler Handler) error {
	if r == nil {
		return errors.New("operation registry is not configured")
	}
	if !protocol.IsOperationAllowed(operation) {
		return protocol.ErrorDetail{
			Code:    protocol.CodeUnknownOperation,
			Message: fmt.Sprintf("operation %q is not in the helper allowlist", operation),
		}
	}
	if handler == nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "operation handler must not be nil"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.handlers[operation]; exists {
		return protocol.ErrorDetail{
			Code: protocol.CodeConflict, Message: fmt.Sprintf("operation %q is already registered", operation),
		}
	}
	r.handlers[operation] = handler
	return nil
}

// Dispatch validates a request and invokes its registered handler.
func (r *Registry) Dispatch(
	ctx context.Context, peer helper.PeerIdentity, request protocol.Request,
) (any, error) {
	if r == nil {
		return nil, errors.New("operation registry is not configured")
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	handler := r.handlers[request.Operation]
	framework := r.framework
	r.mu.RUnlock()
	if handler == nil {
		return nil, protocol.ErrorDetail{
			Code:    protocol.CodeUnknownOperation,
			Message: fmt.Sprintf("operation %q is not registered", request.Operation),
		}
	}
	return handler.Handle(ctx, &Call{Peer: peer, Request: request, Framework: framework})
}

// Bind registers the registry dispatcher with the helper server dispatcher for
// every registered operation.
func (r *Registry) Bind(dispatcher *helper.Dispatcher) error {
	if r == nil || dispatcher == nil {
		return errors.New("operation registry and dispatcher are required")
	}
	r.mu.RLock()
	operations := make([]string, 0, len(r.handlers))
	for operation := range r.handlers {
		operations = append(operations, operation)
	}
	r.mu.RUnlock()
	sort.Strings(operations)
	for _, operation := range operations {
		if err := dispatcher.Register(operation, helper.HandlerFunc(r.Dispatch)); err != nil {
			return err
		}
	}
	return nil
}
