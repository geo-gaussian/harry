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
	SocketPath   string
	UnaryTimeout time.Duration
}

// CallOptions describes one typed helper request.
type CallOptions struct {
	Operation  string
	Params     any
	Descriptor *os.File
}

// Client sends typed requests to the local helper over its Unix socket.
type Client struct {
	socketPath   string
	unaryTimeout time.Duration
	dial         func(context.Context, string) (net.Conn, error)
	idSource     func() (string, error)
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
	if options.UnaryTimeout < 0 {
		return nil, errors.New("helper client unary timeout must not be negative")
	}
	unary := options.UnaryTimeout
	if unary == 0 {
		unary = DefaultClientUnaryTimeout
	}
	dialer := &net.Dialer{Timeout: unary}
	return &Client{
		socketPath: path, unaryTimeout: unary,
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

// Call performs one bounded unary helper request and decodes its result.
func (c *Client) Call(ctx context.Context, options CallOptions, result any) error {
	ctx, cancel := context.WithTimeout(ctx, c.unaryTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.Descriptor != nil {
		if err := validateDescriptor(options.Descriptor); err != nil {
			return err
		}
	}
	id, err := c.idSource()
	if err != nil {
		return err
	}
	raw, err := marshalParams(options.Params)
	if err != nil {
		return err
	}
	request := protocol.Request{
		Kind: protocol.KindRequest, Protocol: protocol.Version, ID: id,
		Operation: options.Operation, Params: raw,
	}
	body, err := protocol.EncodeMessage(request)
	if err != nil {
		return mapProtocolError(err)
	}
	conn, err := c.dial(ctx, c.socketPath)
	if err != nil {
		return dialError(ctx, c.socketPath, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetWriteDeadline(time.Now())
		_ = conn.SetReadDeadline(time.Now())
	})
	defer stop()
	if err := writeRequest(conn, body, options.Descriptor); err != nil {
		if errors.Is(err, ErrDescriptorUnsupported) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: writing helper request: %v", ErrHelperUnavailable, err)
	}
	responseBody, err := protocol.ReadFrame(conn)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return clientReadError(err)
	}
	message, err := protocol.DecodeMessage(responseBody)
	if err != nil {
		return mapProtocolError(err)
	}
	response, ok := message.(protocol.Response)
	if !ok {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "expected a helper response frame"}
	}
	if response.ID != id {
		return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "helper response id mismatch"}
	}
	if response.Error != nil {
		return mapProtocolError(*response.Error)
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		return fmt.Errorf("decoding helper result: %w", err)
	}
	return nil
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
