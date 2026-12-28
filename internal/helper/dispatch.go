package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// Handler processes one authenticated helper request.
type Handler interface {
	Handle(ctx context.Context, peer PeerIdentity, request protocol.Request) (any, error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(context.Context, PeerIdentity, protocol.Request) (any, error)

// Handle implements Handler.
func (f HandlerFunc) Handle(ctx context.Context, peer PeerIdentity, request protocol.Request) (any, error) {
	return f(ctx, peer, request)
}

// Dispatcher maps closed allowlisted operations to handlers.
type Dispatcher struct {
	mu       sync.RWMutex
	handlers map[string]Handler
}

// NewDispatcher creates an empty dispatcher.
func NewDispatcher() *Dispatcher { return &Dispatcher{handlers: make(map[string]Handler)} }

// Register adds one allowlisted operation handler and rejects duplicates.
func (d *Dispatcher) Register(operation string, handler Handler) error {
	if d == nil || d.handlers == nil {
		return errors.New("dispatcher is not initialised")
	}
	if !protocol.IsOperationAllowed(operation) {
		return fmt.Errorf("operation %q is not in the helper allowlist", operation)
	}
	if handler == nil {
		return fmt.Errorf("handler for %q must not be nil", operation)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.handlers[operation]; exists {
		return fmt.Errorf("operation %q is already registered", operation)
	}
	d.handlers[operation] = handler
	return nil
}

// Dispatch validates a request and invokes its registered handler.
func (d *Dispatcher) Dispatch(ctx context.Context, peer PeerIdentity, request protocol.Request) (any, error) {
	if err := request.Validate(); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeUnknownOperation, Message: "operation is not available"}
	}
	d.mu.RLock()
	handler := d.handlers[request.Operation]
	d.mu.RUnlock()
	if handler == nil {
		return nil, protocol.ErrorDetail{
			Code: protocol.CodeUnknownOperation, Message: fmt.Sprintf("operation %q is not available", request.Operation),
		}
	}
	return handler.Handle(ctx, peer, request)
}

// DecodeParams strictly decodes operation params and rejects unknown or trailing fields.
func DecodeParams(raw json.RawMessage, target any) error {
	if target == nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "params target must not be nil"}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "params must be a JSON object"}
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		code := protocol.CodeInvalidArgument
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			code = protocol.CodeUnknownField
		}
		return normalizeErrorDetail(protocol.ErrorDetail{Code: code, Message: err.Error()})
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "params contains trailing data"}
	}
	return nil
}

func normalizeErrorDetail(detail protocol.ErrorDetail) protocol.ErrorDetail {
	if !detail.Code.Valid() {
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "helper operation failed"}
	}
	message := strings.TrimSpace(strings.Map(func(char rune) rune {
		if char < 0x20 || char == 0x7f {
			return ' '
		}
		return char
	}, strings.ToValidUTF8(detail.Message, "")))
	if len(message) > protocol.MaxErrorMessageBytes {
		message = strings.ToValidUTF8(message[:protocol.MaxErrorMessageBytes], "")
	}
	if message == "" {
		message = string(detail.Code)
	}
	detail.Message = message
	return detail
}

func failureOutcome(detail protocol.ErrorDetail) string {
	if detail.Code == protocol.CodeUnauthorized || detail.Code == protocol.CodeNotOwner {
		return AuditOutcomeDenied
	}
	return AuditOutcomeFailure
}
