package helper

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const activeProbeTimeout = 200 * time.Millisecond

var (
	// ErrAlreadyRunning reports an active helper on the socket.
	ErrAlreadyRunning = errors.New("helper is already listening on the socket")
	// ErrUnsafeSocketPath reports an unsafe existing socket path.
	ErrUnsafeSocketPath = errors.New("helper socket path is unsafe")

	serverGeteuid = os.Geteuid
	serverListen  = listenUnixSocket
	serverOwner   = fileOwnerUID
	serverRemove  = os.Remove
	serverChown   = os.Chown
	serverChmod   = os.Chmod
	serverDial    = dialUnixSocket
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
