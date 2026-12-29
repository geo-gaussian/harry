package helper

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/runner"
)

var (
	_ jail.Attacher        = (*ClientJail)(nil)
	_ jail.TopManager      = (*ClientJail)(nil)
	_ jail.PauseManager    = (*ClientJail)(nil)
	_ jail.Waiter          = (*ClientJail)(nil)
	_ lifecycle.CopyRemote = (*ClientJail)(nil)
)

// AttachShell attaches a helper-streamed shell to the client standard streams.
func (c *ClientJail) AttachShell(
	ctx context.Context, ref string, noStdin bool,
	stdin io.Reader, stdout, stderr io.Writer,
) (int, error) {
	if c == nil || c.client == nil {
		return 0, errors.New("jail client is not configured")
	}
	if !noStdin && stdin == nil {
		stdin = c.stdin
	}
	if noStdin {
		stdin = nil
	}
	if stdout == nil {
		stdout = c.stdout
	}
	if stderr == nil {
		stderr = c.stderr
	}
	code, err := callJailStream(
		ctx, c.client, "jail.attach", JailAttachParams{Ref: ref, NoStdin: noStdin},
		stdin, stdout, stderr,
	)
	if err != nil {
		return 0, mapJailClientError(err)
	}
	return code, nil
}

// Top streams a validated process listing from a running jail.
func (c *ClientJail) Top(
	ctx context.Context, ref string, args []string, stdout io.Writer,
) (runner.Result, error) {
	if c == nil || c.client == nil {
		return runner.Result{}, errors.New("jail client is not configured")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	var result JailTopResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.top", Params: JailTopParams{Ref: ref, Args: args},
		OnStream: func(frame protocol.StreamFrame) error {
			if frame.Stream != jailStream || frame.Channel != protocol.ChannelStdout {
				return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unexpected jail top stream"}
			}
			if len(frame.Data) == 0 {
				return nil
			}
			_, err := stdout.Write(frame.Data)
			return err
		},
	}, &result)
	if err != nil {
		return runner.Result{}, mapJailClientError(err)
	}
	return runner.Result{ExitCode: result.ExitCode, Stderr: []byte(result.Stderr)}, nil
}

// Pause suspends every process in a running jail.
func (c *ClientJail) Pause(ctx context.Context, ref string) error {
	return c.jailRefOperation(ctx, "jail.pause", ref)
}

// Unpause resumes every process in a paused jail.
func (c *ClientJail) Unpause(ctx context.Context, ref string) error {
	return c.jailRefOperation(ctx, "jail.unpause", ref)
}

func (c *ClientJail) jailRefOperation(ctx context.Context, operation, ref string) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	err := c.client.Call(ctx, CallOptions{Operation: operation, Params: JailRefParams{Ref: ref}}, nil)
	return mapJailClientError(err)
}

// Wait blocks until ref stops and reports its persisted exit code.
func (c *ClientJail) Wait(ctx context.Context, ref, dataset string) (int, error) {
	if c == nil || c.client == nil {
		return 0, errors.New("jail client is not configured")
	}
	var result JailWaitResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.wait", Params: JailWaitParams{Ref: ref, Dataset: dataset},
	}, &result)
	if err != nil {
		return 0, mapJailClientError(err)
	}
	return result.ExitCode, nil
}

// Prune removes the named helper-owned jail references and reports outcomes.
func (c *ClientJail) Prune(ctx context.Context, refs []string) (JailPruneResult, error) {
	if c == nil || c.client == nil {
		return JailPruneResult{}, errors.New("jail client is not configured")
	}
	var result JailPruneResult
	if err := c.client.Call(ctx, CallOptions{
		Operation: "jail.prune", Params: JailPruneParams{Refs: refs},
	}, &result); err != nil {
		return JailPruneResult{}, mapJailClientError(err)
	}
	return result, nil
}

// CopyIntoJail streams a host tree or archive into a jail through jail.copy.
func (c *ClientJail) CopyIntoJail(
	ctx context.Context, request lifecycle.CopyRemoteRequest, archive io.Reader,
) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	if archive == nil {
		return errors.New("jail copy input stream must not be nil")
	}
	params := JailCopyParams{
		ID: request.ID, Ref: request.Ref, Dataset: request.Dataset, Path: request.Path,
		Direction: "in", Stream: request.Stream, Archive: request.Archive,
		FollowLink: request.FollowLink, BaseName: request.BaseName,
	}
	if err := callWithJailInput(ctx, c.client, "jail.copy", params, archive); err != nil {
		return mapJailClientError(err)
	}
	return nil
}

// CopyOutOfJail streams a jail tree or archive from jail.copy into archive.
func (c *ClientJail) CopyOutOfJail(
	ctx context.Context, request lifecycle.CopyRemoteRequest, archive io.Writer,
) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	if archive == nil {
		return errors.New("jail copy output writer must not be nil")
	}
	params := JailCopyParams{
		ID: request.ID, Ref: request.Ref, Dataset: request.Dataset, Path: request.Path,
		Direction: "out", Stream: request.Stream, Archive: request.Archive,
		FollowLink: request.FollowLink, BaseName: request.BaseName,
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.copy", Params: params,
		OnStream: func(frame protocol.StreamFrame) error {
			if frame.Stream != jailStream || frame.Channel != protocol.ChannelData {
				return protocol.ErrorDetail{Code: protocol.CodeBadFrame, Message: "unexpected jail copy stream"}
			}
			if len(frame.Data) == 0 {
				return nil
			}
			_, err := archive.Write(frame.Data)
			return err
		},
	}, nil)
	if err != nil {
		return mapJailClientError(err)
	}
	return nil
}

func callWithJailInput(
	ctx context.Context, client *Client, operation string, params any, input io.Reader,
) error {
	session, err := client.Open(ctx, CallOptions{Operation: operation, Params: params})
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	received := make(chan error, 1)
	go func() { received <- session.Receive(ctx, nil, nil) }()
	sendErr, readErr := sendJailArchive(ctx, session, input)
	if readErr != nil {
		_ = session.Close()
		<-received
		return readErr
	}
	receiveErr := <-received
	if receiveErr != nil {
		return receiveErr
	}
	return sendErr
}

func sendJailArchive(ctx context.Context, session *Session, input io.Reader) (sendErr, readErr error) {
	buffer := make([]byte, protocol.MaxStreamBytes)
	for {
		count, err := input.Read(buffer)
		if count > 0 {
			if sendErr := session.Send(ctx, jailStream, protocol.ChannelData, buffer[:count], false); sendErr != nil {
				return sendErr, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return session.Send(ctx, jailStream, protocol.ChannelData, nil, true), nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading jail copy stream: %w", err)
		}
	}
}
