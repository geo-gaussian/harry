package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const (
	// DefaultDrainTimeout is the graceful shutdown drain limit.
	DefaultDrainTimeout = 30 * time.Second
	activeProbeTimeout  = 200 * time.Millisecond
)

var (
	// ErrAlreadyRunning reports an active helper on the socket.
	ErrAlreadyRunning = errors.New("helper is already listening on the socket")
	// ErrUnsafeSocketPath reports an unsafe existing socket path.
	ErrUnsafeSocketPath   = errors.New("helper socket path is unsafe")
	errRequestTimeout     = errors.New("helper request timed out")
	errRequestCancelled   = errors.New("helper request was cancelled")
	errClientDisconnected = errors.New("helper client disconnected")
	errServerShutdown     = errors.New("helper is shutting down")

	serverGeteuid      = os.Geteuid
	serverListen       = listenUnixSocket
	serverOwner        = fileOwnerUID
	serverRemove       = os.Remove
	serverChown        = os.Chown
	serverChmod        = os.Chmod
	serverDial         = dialUnixSocket
	serverAuthenticate = Authenticate
	serverDrainTimeout = DefaultDrainTimeout
)

func listenUnixSocket(path string) (net.Listener, error) {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	return listener, nil
}

func dialUnixSocket(path string) (net.Conn, error) {
	return net.DialTimeout("unix", path, activeProbeTimeout)
}

// Server accepts authenticated local helper connections and dispatches one
// typed operation per connection.
type Server struct {
	policy     *Policy
	state      *HelperState
	dispatcher *Dispatcher
	activeMu   sync.Mutex
	active     map[net.Conn]struct{}
}

// NewServer validates policy, state and dispatcher before serving.
func NewServer(policy *Policy, state *HelperState, dispatcher *Dispatcher) (*Server, error) {
	if policy == nil || policy.Version != PolicyVersion {
		return nil, errors.New("helper policy is unavailable")
	}
	if _, err := validatePath("socket.path", policy.Socket.Path); err != nil {
		return nil, err
	}
	if err := validateServerLimits(policy.Limits); err != nil {
		return nil, err
	}
	mode := policy.Socket.Mode
	if mode&0o007 != 0 || mode&0o600 != 0o600 || mode&0o070&^0o060 != 0 {
		return nil, errors.New("helper socket mode is unsafe")
	}
	if state == nil || dispatcher == nil {
		return nil, errors.New("helper server requires state and dispatcher")
	}
	if state.dir != policy.State.Dir || state.auditLog != policy.State.AuditLog ||
		state.maxAuditBytes != policy.State.MaxAuditBytes {
		return nil, errors.New("helper state does not match policy")
	}
	return &Server{
		policy: policy, state: state, dispatcher: dispatcher, active: make(map[net.Conn]struct{}),
	}, nil
}

func validateServerLimits(limits Limits) error {
	switch {
	case limits.MaxConnections <= 0:
		return errors.New("helper policy max_connections must be positive")
	case limits.MaxControlBytes <= 0 || limits.MaxControlBytes > protocol.MaxFrameBytes:
		return fmt.Errorf("helper policy max_control_bytes must be between 1 and %d", protocol.MaxFrameBytes)
	case limits.MaxStreamBytes <= 0 || limits.MaxStreamBytes > protocol.MaxStreamBytes:
		return fmt.Errorf("helper policy max_stream_bytes must be between 1 and %d", protocol.MaxStreamBytes)
	case limits.UnaryTimeout <= 0 || limits.StreamIdleTimeout <= 0:
		return errors.New("helper policy timeouts must be positive")
	default:
		return nil
	}
}

// Serve binds the socket, serves until ctx cancellation, drains active work
// and removes only its own socket.
func (s *Server) Serve(ctx context.Context) error {
	listener, err := s.prepareSocket()
	if err != nil {
		return err
	}
	serveErr := s.serveListener(ctx, listener)
	_ = listener.Close()
	return errors.Join(serveErr, s.cleanupSocket())
}

func (s *Server) serveListener(ctx context.Context, listener net.Listener) error {
	runCtx, cancelAll := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancelAll(errServerShutdown)
	defer context.AfterFunc(ctx, func() { _ = listener.Close() })()
	slots := make(chan struct{}, s.policy.Limits.MaxConnections)
	var wait sync.WaitGroup
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				s.drain(cancelAll, &wait)
				return nil
			}
			cancelAll(errServerShutdown)
			s.closeActive()
			wait.Wait()
			return fmt.Errorf("accepting helper connection: %w", err)
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		s.track(conn)
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer func() { <-slots; s.untrack(conn) }()
			s.handleConn(runCtx, conn)
		}()
	}
}

func (s *Server) drain(cancelAll context.CancelCauseFunc, wait *sync.WaitGroup) {
	done := make(chan struct{})
	go func() { wait.Wait(); close(done) }()
	timer := time.NewTimer(serverDrainTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		cancelAll(errServerShutdown)
		s.closeActive()
		<-done
	}
}

func (s *Server) track(conn net.Conn) {
	s.activeMu.Lock()
	s.active[conn] = struct{}{}
	s.activeMu.Unlock()
}

func (s *Server) untrack(conn net.Conn) {
	s.activeMu.Lock()
	delete(s.active, conn)
	s.activeMu.Unlock()
}

func (s *Server) closeActive() {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	for conn := range s.active {
		_ = conn.Close()
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	peer, err := serverAuthenticate(conn, s.policy)
	if err != nil {
		_ = s.state.AppendAudit(AuditRecord{
			RequestID: "connect", PeerUID: peer.UID, PeerGID: peer.GID, Operation: "connect",
			Outcome: AuditOutcomeDenied, ErrorCode: string(protocol.CodeUnauthorized),
		})
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(s.policy.Limits.UnaryTimeout))
	body, descriptor, err := readInitialFrame(conn)
	if err != nil {
		return
	}
	if descriptor != nil {
		defer func() { _ = descriptor.Close() }()
	}
	_ = conn.SetReadDeadline(time.Time{})
	deadline := time.Now().Add(s.policy.Limits.UnaryTimeout)
	if len(body) > s.policy.Limits.MaxControlBytes {
		_ = writeMessage(conn, deadline, errorResponse(requestID(body), protocol.ErrorDetail{
			Code:    protocol.CodeTooLarge,
			Message: fmt.Sprintf("control frame exceeds %d bytes", s.policy.Limits.MaxControlBytes),
		}))
		return
	}
	message, err := protocol.DecodeMessage(body)
	if err != nil {
		detail := protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "invalid request frame"}
		if value, ok := protocol.AsErrorDetail(err); ok {
			detail = value
		}
		_ = writeMessage(conn, deadline, errorResponse(requestID(body), detail))
		return
	}
	request, ok := message.(protocol.Request)
	if !ok {
		_ = writeMessage(conn, deadline, errorResponse(frameID(message), protocol.ErrorDetail{
			Code: protocol.CodeBadFrame, Message: "expected a request frame",
		}))
		return
	}
	if descriptor != nil {
		if !allowsRequestDescriptor(request.Operation) {
			_ = writeMessage(conn, deadline, errorResponse(request.ID, protocol.ErrorDetail{
				Code:    protocol.CodeInvalidArgument,
				Message: "operation does not accept a descriptor",
			}))
			return
		}
		if err := validateServerDescriptor(peer, descriptor); err != nil {
			detail, _ := protocol.AsErrorDetail(err)
			_ = writeMessage(conn, deadline, errorResponse(request.ID, detail))
			return
		}
		ctx = WithRequestDescriptor(ctx, descriptor)
	}
	s.dispatchRequest(ctx, conn, peer, request)
}

func (s *Server) dispatchRequest(ctx context.Context, conn net.Conn, peer PeerIdentity, request protocol.Request) {
	requestCtx, cancel := context.WithCancelCause(ctx)
	deadline := newRequestDeadline(s.policy.Limits.UnaryTimeout, cancel)
	defer deadline.stop()
	transport := newServerRequestStream(
		requestCtx, conn, request.ID, s.policy.Limits.UnaryTimeout,
		s.policy.Limits.StreamIdleTimeout,
		func() { deadline.extend(s.policy.Limits.StreamIdleTimeout) },
	)
	requestCtx = WithRequestStream(requestCtx, transport)
	requestCtx = WithAuditDetail(requestCtx)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		watchRequest(requestCtx, conn, request.ID, cancel, transport)
	}()
	result, handlerErr := s.dispatcher.Dispatch(requestCtx, peer, request)
	response := protocol.Response{Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID}
	outcome, errorCode := AuditOutcomeSuccess, ""
	var detail protocol.ErrorDetail
	switch {
	case requestCtx.Err() != nil:
		detail = requestFailureDetail(requestCtx)
	case handlerErr != nil:
		detail = operationErrorDetail(handlerErr)
	default:
		encoded, err := json.Marshal(result)
		if err != nil {
			detail = protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "encoding helper response failed"}
		} else {
			response.OK, response.Result = true, encoded
		}
	}
	if detail.Code != "" {
		normalized := normalizeErrorDetail(detail)
		response.OK, response.Result, response.Error = false, nil, &normalized
		outcome, errorCode = failureOutcome(normalized), string(normalized.Code)
	}
	detailText := ReadAuditDetail(requestCtx)
	if detailText != "" {
		detailText += "; outcome=" + outcome
	}
	record := AuditRecord{
		RequestID: request.ID, PeerUID: peer.UID, PeerGID: peer.GID,
		Operation: request.Operation, Outcome: outcome, ErrorCode: errorCode,
		Detail: detailText,
	}
	if err := s.state.AppendAudit(record); err != nil {
		auditDetail := normalizeErrorDetail(protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "recording helper audit failed",
		})
		response.OK, response.Result, response.Error = false, nil, &auditDetail
	}
	_ = transport.writeResponse(response)
	cancel(nil)
	_ = conn.Close()
	<-watcherDone
}

func readFailureCause(err error) error {
	if detail, ok := protocol.AsErrorDetail(err); ok {
		return detail
	}
	return errors.Join(errClientDisconnected, err)
}

func requestFailureDetail(ctx context.Context) protocol.ErrorDetail {
	cause := context.Cause(ctx)
	var detail protocol.ErrorDetail
	if errors.As(cause, &detail) {
		return normalizeErrorDetail(detail)
	}
	switch {
	case errors.Is(cause, errRequestTimeout) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return protocol.ErrorDetail{Code: protocol.CodeTimeout, Message: "helper request timed out", Retryable: true}
	case errors.Is(cause, errRequestCancelled):
		return protocol.ErrorDetail{Code: protocol.CodeCancelled, Message: "helper request was cancelled"}
	case errors.Is(cause, errClientDisconnected):
		return protocol.ErrorDetail{Code: protocol.CodeCancelled, Message: "helper client disconnected"}
	case errors.Is(cause, errServerShutdown):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: "helper is shutting down", Retryable: true}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "helper operation failed"}
	}
}

func operationErrorDetail(err error) protocol.ErrorDetail {
	var detail protocol.ErrorDetail
	if errors.As(err, &detail) {
		return normalizeErrorDetail(detail)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return protocol.ErrorDetail{Code: protocol.CodeTimeout, Message: "helper operation timed out", Retryable: true}
	case errors.Is(err, context.Canceled):
		return protocol.ErrorDetail{Code: protocol.CodeCancelled, Message: "helper operation was cancelled"}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "helper operation failed"}
	}
}

func errorResponse(id string, detail protocol.ErrorDetail) protocol.Response {
	normalized := normalizeErrorDetail(detail)
	return protocol.Response{
		Kind: protocol.KindResponse, Protocol: protocol.Version, ID: id, OK: false, Error: &normalized,
	}
}

func writeMessage(conn net.Conn, deadline time.Time, message any) error {
	body, err := protocol.EncodeMessage(message)
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(deadline)
	return protocol.WriteFrame(conn, body)
}

func requestID(body []byte) string {
	var probe struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	return probe.ID
}

func frameID(message any) string {
	switch value := message.(type) {
	case protocol.Request:
		return value.ID
	case protocol.Response:
		return value.ID
	case protocol.StreamFrame:
		return value.ID
	case protocol.CancelFrame:
		return value.ID
	default:
		return ""
	}
}
