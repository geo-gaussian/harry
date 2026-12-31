package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

const jailStream uint32 = 1

// JailStartParams is the closed helper jail start request.
type JailStartParams struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Dataset          string            `json:"dataset"`
	Hostname         string            `json:"hostname,omitempty"`
	Address          string            `json:"address"`
	NetworkMode      jail.NetworkMode  `json:"network_mode,omitempty"`
	DevfsRuleset     string            `json:"devfs_ruleset"`
	RuntimeMode      jail.RuntimeMode  `json:"runtime_mode,omitempty"`
	Command          []string          `json:"command,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	WorkDir          string            `json:"work_dir,omitempty"`
	UserID           *int              `json:"user_id,omitempty"`
	GroupID          *int              `json:"group_id,omitempty"`
	Allow            []string          `json:"allow,omitempty"`
	Capabilities     []jail.Capability `json:"capabilities,omitempty"`
	Attach           bool              `json:"attach,omitempty"`
	PublishedPorts   bool              `json:"published_ports,omitempty"`
	PrimaryNetworkID string            `json:"primary_network_id,omitempty"`
	// NetworkEndpoints are resolved inside the helper from authoritative
	// membership state and are never accepted from a client.
	NetworkEndpoints []jail.NetworkEndpoint `json:"-"`
}

// JailStartResult reports the started host JID.
type JailStartResult struct {
	JID int `json:"jid"`
}

// JailListResult reports the visible running jails.
type JailListResult struct {
	Jails []jail.Runtime `json:"jails"`
}

// JailRefParams identifies one owned jail by optional ID and reference.
type JailRefParams struct {
	ID  string `json:"id,omitempty"`
	Ref string `json:"ref"`
}

// JailStopParams is the closed helper jail stop request.
type JailStopParams struct {
	Ref       string `json:"ref"`
	Signal    string `json:"signal,omitempty"`
	TimeoutMS int64  `json:"timeout_ms,omitempty"`
}

// JailExecParams is the closed helper jail exec request.
type JailExecParams struct {
	Ref      string   `json:"ref"`
	Command  []string `json:"command"`
	Attached bool     `json:"attached,omitempty"`
}

// JailExitResult reports a command or shell exit status.
type JailExitResult struct {
	ExitCode int `json:"exit_code"`
}

// JailAttachParams is the closed helper jail attach request.
type JailAttachParams struct {
	Ref     string `json:"ref"`
	NoStdin bool   `json:"no_stdin,omitempty"`
}

// JailTopParams is the closed helper jail top request.
type JailTopParams struct {
	Ref  string   `json:"ref"`
	Args []string `json:"args,omitempty"`
}

// JailTopResult reports the process listing exit status and stderr.
type JailTopResult struct {
	ExitCode int    `json:"exit_code"`
	Stderr   string `json:"stderr,omitempty"`
}

// JailCopyParams is the closed helper jail archive transfer request.
type JailCopyParams struct {
	ID         string `json:"id,omitempty"`
	Ref        string `json:"ref"`
	Dataset    string `json:"dataset"`
	Path       string `json:"path"`
	Direction  string `json:"direction"`
	Stream     bool   `json:"stream,omitempty"`
	Archive    bool   `json:"archive,omitempty"`
	FollowLink bool   `json:"follow_link,omitempty"`
	BaseName   string `json:"base_name,omitempty"`
}

// JailRenameParams is the closed helper jail rename request.
type JailRenameParams struct {
	ID      string `json:"id,omitempty"`
	Ref     string `json:"ref"`
	NewName string `json:"new_name"`
}

// JailWaitParams is the closed helper jail wait request.
type JailWaitParams struct {
	Ref     string `json:"ref"`
	Dataset string `json:"dataset"`
}

// JailWaitResult reports the waited jail exit status.
type JailWaitResult struct {
	ExitCode int `json:"exit_code"`
}

// JailPruneParams is the closed helper jail prune request.
type JailPruneParams struct {
	Refs []string `json:"refs"`
}

// JailPruneResult reports removed and failed jail references.
type JailPruneResult struct {
	Removed []string `json:"removed"`
	Failed  []string `json:"failed,omitempty"`
}

// ClientJail implements helper-backed jail and lifecycle seams.
type ClientJail struct {
	client *Client
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

var _ jail.ConfigOwner = (*ClientJail)(nil)

// NewJailClient validates the helper client and returns jail operations.
func NewJailClient(client *Client) (*ClientJail, error) {
	if client == nil {
		return nil, errors.New("jail client requires a helper client")
	}
	return &ClientJail{
		client: client, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
	}, nil
}

// OwnsJailConfig reports that helper-owned runtime config backs the client.
func (c *ClientJail) OwnsJailConfig() bool { return true }

// Start starts a helper-configured jail and streams output to the peer log file.
func (c *ClientJail) Start(ctx context.Context, params jail.Params) (int, error) {
	if c == nil || c.client == nil {
		return 0, errors.New("jail client is not configured")
	}
	var descriptor *os.File
	if params.LogPath != "" {
		if err := os.MkdirAll(filepath.Dir(params.LogPath), 0o700); err != nil {
			return 0, fmt.Errorf("creating jail log directory: %w", err)
		}
		file, err := os.OpenFile(params.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return 0, fmt.Errorf("opening jail log %s: %w", params.LogPath, err)
		}
		descriptor = file
		defer func() { _ = descriptor.Close() }()
	}
	var result JailStartResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.start", Params: JailStartParams{
			ID: params.ID, Name: params.Name, Dataset: params.Dataset,
			Hostname: params.Hostname, Address: params.IP4Addr,
			NetworkMode:  params.NetworkMode,
			DevfsRuleset: params.DevfsRuleset, RuntimeMode: params.RuntimeMode,
			Command: params.Command, Env: params.Env, WorkDir: params.WorkDir,
			UserID: params.UserID, GroupID: params.GroupID, Allow: params.Allow,
			Capabilities: params.Capabilities,
			Attach:       params.Attach, PublishedPorts: params.PublishedPorts,
			PrimaryNetworkID: params.PrimaryNetworkID,
		}, Descriptor: descriptor,
	}, &result)
	if err != nil {
		return 0, mapJailClientError(err)
	}
	return result.JID, nil
}

// List returns the helper-visible running jails.
func (c *ClientJail) List(ctx context.Context) ([]jail.Runtime, error) {
	if c == nil || c.client == nil {
		return nil, errors.New("jail client is not configured")
	}
	var result JailListResult
	if err := c.client.Call(ctx, CallOptions{Operation: "jail.list"}, &result); err != nil {
		return nil, mapJailClientError(err)
	}
	return result.Jails, nil
}

// Stop asks the helper to stop ref with the bounded timeout.
func (c *ClientJail) Stop(ctx context.Context, ref, signal string, timeout time.Duration) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	var timeoutMS int64
	if timeout > 0 {
		timeoutMS = timeout.Milliseconds()
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.stop", Params: JailStopParams{
			Ref: ref, Signal: signal, TimeoutMS: timeoutMS,
		},
	}, nil)
	return mapJailClientError(err)
}

// Rename renames a helper-owned jail and its configuration.
func (c *ClientJail) Rename(ctx context.Context, ref, newName string) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.rename", Params: JailRenameParams{Ref: ref, NewName: newName},
	}, nil)
	return mapJailClientError(err)
}

// Remove removes a helper-owned jail and its configuration.
func (c *ClientJail) Remove(ctx context.Context, ref string) error {
	if c == nil || c.client == nil {
		return errors.New("jail client is not configured")
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "jail.remove", Params: JailRefParams{Ref: ref},
	}, nil)
	return mapJailClientError(err)
}

// Unmount is a no-op because helper jail operations clean up devfs mounts.
func (c *ClientJail) Unmount(context.Context, string) error { return nil }

func mapJailClientError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument, protocol.CodeInvalidPath, protocol.CodePathEscape:
		return fmt.Errorf("%w: %w", jail.ErrInvalidParams, detail)
	case protocol.CodeNotFound:
		return fmt.Errorf("%w: %w", jail.ErrNotFound, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", jail.ErrExists, detail)
	case protocol.CodeUnauthorized, protocol.CodeNotOwner:
		return fmt.Errorf("%w: %w", jail.ErrPermission, detail)
	default:
		return err
	}
}
