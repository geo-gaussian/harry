package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const (
	// DefaultClientUnaryTimeout bounds unary helper requests.
	DefaultClientUnaryTimeout = 30 * time.Second
	// DefaultClientStreamIdleTimeout bounds idle stream reads.
	DefaultClientStreamIdleTimeout = 5 * time.Minute
	clientCancelTimeout            = 100 * time.Millisecond
)

var (
	// ErrHelperUnavailable reports a missing or unreachable helper service.
	ErrHelperUnavailable = errors.New("helper is unavailable")
	// ErrHelperVersion reports an incompatible helper protocol version.
	ErrHelperVersion = errors.New("helper protocol version is incompatible")
	// ErrInvalidDescriptor reports an unsafe helper file descriptor.
	ErrInvalidDescriptor = errors.New("helper descriptor must be a regular file owned by the caller")
	// ErrDescriptorUnsupported reports a platform without descriptor passing.
	ErrDescriptorUnsupported = errors.New("helper descriptor passing is not supported on this platform")

	clientGeteuid = os.Geteuid
	clientRandom  = io.Reader(rand.Reader)
)

// ClientOptions configures a local helper client.
type ClientOptions struct {
	SocketPath        string
	UnaryTimeout      time.Duration
	StreamIdleTimeout time.Duration
}

// CallOptions describes one typed helper request.
type CallOptions struct {
	Operation  string
	Params     any
	Descriptor *os.File
	OnStream   StreamHandler
}

// Client sends typed requests to the local helper over its Unix socket.
type Client struct {
	socketPath        string
	unaryTimeout      time.Duration
	streamIdleTimeout time.Duration
	dial              func(context.Context, string) (net.Conn, error)
	idSource          func() (string, error)
}

// NewClient validates options and creates a helper client with safe defaults.
func NewClient(options ClientOptions) (*Client, error) {
	path := options.SocketPath
	if path == "" {
		path = DefaultSocketPath
	}
	if _, err := validatePath("helper socket", path); err != nil {
		return nil, err
	}
	if options.UnaryTimeout < 0 || options.StreamIdleTimeout < 0 {
		return nil, errors.New("helper client timeouts must not be negative")
	}
	unary, idle := options.UnaryTimeout, options.StreamIdleTimeout
	if unary == 0 {
		unary = DefaultClientUnaryTimeout
	}
	if idle == 0 {
		idle = DefaultClientStreamIdleTimeout
	}
	dialer := &net.Dialer{Timeout: unary}
	return &Client{
		socketPath: path, unaryTimeout: unary, streamIdleTimeout: idle,
		dial: func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", address)
		},
		idSource: newRequestID,
	}, nil
}

func newRequestID() (string, error) {
	var raw [16]byte
	if _, err := io.ReadFull(clientRandom, raw[:]); err != nil {
		return "", fmt.Errorf("generating helper request id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// Call performs one helper request and decodes its response result. Unary
// calls are bounded by the unary timeout; streaming calls deliver validated
// frames to OnStream and use the stream idle timeout.
func (c *Client) Call(ctx context.Context, options CallOptions, result any) error {
	if options.OnStream == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.unaryTimeout)
		defer cancel()
	}
	session, err := c.Open(ctx, options)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Receive(ctx, options.OnStream, result)
}

// Open sends one request and returns its stream session without waiting for a
// response. Callers must close the session; Receive closes it on completion.
func (c *Client) Open(ctx context.Context, options CallOptions) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.Descriptor != nil {
		if err := validateDescriptor(options.Descriptor); err != nil {
			return nil, err
		}
	}
	id, err := c.idSource()
	if err != nil {
		return nil, err
	}
	raw, err := marshalParams(options.Params)
	if err != nil {
		return nil, err
	}
	request := protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: id,
		Operation: options.Operation, Params: raw,
	}
	body, err := protocol.EncodeMessage(request)
	if err != nil {
		return nil, mapProtocolError(err)
	}
	conn, err := c.dial(ctx, c.socketPath)
	if err != nil {
		return nil, dialError(ctx, c.socketPath, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetWriteDeadline(time.Now()) })
	err = writeRequest(conn, body, options.Descriptor)
	stop()
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, ErrDescriptorUnsupported) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: writing helper request: %v", ErrHelperUnavailable, err)
	}
	return &Session{
		conn: conn, id: id, streamIdleTimeout: c.streamIdleTimeout,
		outgoing: make(map[streamKey]*streamState),
		incoming: make(map[streamKey]*streamState),
		canceled: make(map[uint32]bool),
	}, nil
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return json.RawMessage(`{}`), nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encoding helper params: %w", err)
	}
	return raw, nil
}

func writeRequest(conn net.Conn, body []byte, descriptor *os.File) error {
	if descriptor == nil {
		return protocol.WriteFrame(conn, body)
	}
	return writeFrameWithDescriptor(conn, body, descriptor)
}

func dialError(ctx context.Context, path string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: cannot connect to %s: %v; check the potter service", ErrHelperUnavailable, path, err)
}

func clientReadError(err error) error {
	if _, ok := protocol.AsErrorDetail(err); ok {
		return mapProtocolError(err)
	}
	return fmt.Errorf("%w: reading helper response: %v", ErrHelperUnavailable, err)
}

func mapProtocolError(err error) error {
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	if detail.Code == protocol.CodeBadVersion {
		return fmt.Errorf("%w: %w", ErrHelperVersion, detail)
	}
	return detail
}
