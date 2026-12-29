package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

var _ jail.Manager = (*ClientJail)(nil)

// Exec runs command in ref through helper jail.exec streams.
func (c *ClientJail) Exec(
	ctx context.Context, ref string, command []string, attached bool,
) (runner.Result, error) {
	if c == nil || c.client == nil {
		return runner.Result{}, errors.New("jail client is not configured")
	}
	var stdout, stderr bytes.Buffer
	var input io.Reader
	if attached {
		stdout.Reset()
		stderr.Reset()
		input = c.stdin
	}
	writerOut, writerErr := io.Writer(&stdout), io.Writer(&stderr)
	if attached {
		writerOut, writerErr = c.stdout, c.stderr
	}
	code, err := callJailStream(
		ctx, c.client, "jail.exec",
		JailExecParams{Ref: ref, Command: command, Attached: attached},
		input, writerOut, writerErr,
	)
	if err != nil {
		return runner.Result{}, mapJailClientError(err)
	}
	result := runner.Result{ExitCode: code}
	if !attached {
		result.Stdout, result.Stderr = stdout.Bytes(), stderr.Bytes()
	}
	return result, nil
}

func callJailStream(
	ctx context.Context, client *Client, operation string, params any,
	input io.Reader, stdout, stderr io.Writer,
) (int, error) {
	var result JailExitResult
	handler := func(frame protocol.StreamFrame) error {
		if frame.Stream != jailStream {
			return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unexpected jail stream"}
		}
		var writer io.Writer
		switch frame.Channel {
		case protocol.ChannelStdout:
			writer = stdout
		case protocol.ChannelStderr:
			writer = stderr
		default:
			return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unexpected jail stream channel"}
		}
		if len(frame.Data) == 0 || writer == nil {
			return nil
		}
		_, err := writer.Write(frame.Data)
		return err
	}
	if input == nil {
		err := client.Call(ctx, CallOptions{Operation: operation, Params: params, OnStream: handler}, &result)
		return result.ExitCode, err
	}
	session, err := client.Open(ctx, CallOptions{Operation: operation, Params: params})
	if err != nil {
		return 0, err
	}
	received := make(chan error, 1)
	go func() { received <- session.Receive(ctx, handler, &result) }()
	sent := make(chan error, 1)
	go func() { sent <- sendJailInput(ctx, session, input) }()
	for {
		select {
		case sendErr := <-sent:
			if sendErr != nil && ctx.Err() == nil {
				var inputErr *jailInputError
				if errors.As(sendErr, &inputErr) {
					_ = session.Close()
					return 0, inputErr
				}
				receiveErr := <-received
				_ = session.Close()
				if receiveErr != nil {
					return 0, receiveErr
				}
				return 0, fmt.Errorf("sending jail input: %w", sendErr)
			}
			sent = nil
		case receiveErr := <-received:
			_ = session.Close()
			if receiveErr != nil {
				return 0, receiveErr
			}
			return result.ExitCode, nil
		}
	}
}

func sendJailInput(ctx context.Context, session *Session, input io.Reader) error {
	buffer := make([]byte, protocol.MaxStreamBytes)
	for {
		count, err := input.Read(buffer)
		if count > 0 {
			if sendErr := session.Send(ctx, jailStream, protocol.ChannelStdin, buffer[:count], false); sendErr != nil {
				return sendErr
			}
		}
		if errors.Is(err, io.EOF) {
			return session.Send(ctx, jailStream, protocol.ChannelStdin, nil, true)
		}
		if err != nil {
			return &jailInputError{err: fmt.Errorf("reading jail input: %w", err)}
		}
	}
}

type jailInputError struct{ err error }

func (e *jailInputError) Error() string { return e.err.Error() }
func (e *jailInputError) Unwrap() error { return e.err }
