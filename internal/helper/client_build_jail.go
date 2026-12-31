package helper

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

// BuildRunParams is the closed helper build-jail command request.
type BuildRunParams struct {
	WorkingDataset   string                 `json:"working_dataset"`
	BuildID          string                 `json:"build_id"`
	DevfsRuleset     string                 `json:"devfs_ruleset"`
	Address          string                 `json:"address,omitempty"`
	NetworkCIDR      string                 `json:"network_cidr,omitempty"`
	Command          []string               `json:"command"`
	Env              map[string]string      `json:"env,omitempty"`
	WorkDir          string                 `json:"work_dir,omitempty"`
	UserID           *int                   `json:"user_id,omitempty"`
	GroupID          *int                   `json:"group_id,omitempty"`
	ResolverConfig   []byte                 `json:"resolver_config,omitempty"`
	NetworkMode      jail.NetworkMode       `json:"-"`
	NetworkEndpoints []jail.NetworkEndpoint `json:"-"`
}

// BuildRunResult reports the bounded build-jail command outcome.
type BuildRunResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   []byte `json:"stdout,omitempty"`
	Stderr   []byte `json:"stderr,omitempty"`
}

// BuildPublishParams is the closed helper layer publication request.
type BuildPublishParams struct {
	DatasetRoot    string `json:"dataset_root"`
	WorkingDataset string `json:"working_dataset"`
	LayerIdentity  string `json:"layer_identity"`
	Parent         string `json:"parent"`
	Mode           string `json:"mode"`
}

// BuildPublishResult reports the published layer dataset and rename state.
type BuildPublishResult struct {
	LayerDataset string `json:"layer_dataset"`
	Published    bool   `json:"published"`
}

// BuildCleanupParams is the closed helper build session cleanup request.
type BuildCleanupParams struct {
	BuildID        string `json:"build_id"`
	WorkingDataset string `json:"working_dataset,omitempty"`
	LayerDataset   string `json:"layer_dataset,omitempty"`
}

// ClientBuildJail implements helper-backed build jail, publish and cleanup
// seams.
type ClientBuildJail struct {
	client *Client
}

var (
	_ build.BuildJail           = (*ClientBuildJail)(nil)
	_ build.BuildSessionService = (*ClientBuildJail)(nil)
)

// NewBuildJailClient validates the helper client and returns build session
// operations.
func NewBuildJailClient(client *Client) (*ClientBuildJail, error) {
	if client == nil {
		return nil, errors.New("build jail client requires a helper client")
	}
	return &ClientBuildJail{client: client}, nil
}

// Run executes one build-jail command through the helper.
func (c *ClientBuildJail) Run(
	ctx context.Context, spec build.BuildJailSpec,
) (build.BuildJailResult, error) {
	if spec.WorkingDataset == "" {
		return build.BuildJailResult{}, errors.New("build run requires a working dataset")
	}
	if spec.ID == "" {
		return build.BuildJailResult{}, errors.New("build run requires a build id")
	}
	var result BuildRunResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.run", Params: BuildRunParams{
			WorkingDataset: spec.WorkingDataset, BuildID: spec.ID,
			DevfsRuleset: spec.DevfsRuleset, Address: spec.Address,
			NetworkCIDR: spec.NetworkCIDR,
			Command:     spec.Command, Env: spec.Env, WorkDir: spec.WorkDir,
			UserID: spec.UserID, GroupID: spec.GroupID, ResolverConfig: spec.ResolverConfig,
		},
	}, &result)
	if err != nil {
		return build.BuildJailResult{}, mapBuildJailClientError(err)
	}
	return build.BuildJailResult{
		ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr,
	}, nil
}

// Remove cleans an ephemeral build jail by its helper build name.
func (c *ClientBuildJail) Remove(ctx context.Context, name string) error {
	buildID, found := strings.CutPrefix(name, "hp-build-")
	if !found || buildID == "" {
		return fmt.Errorf("%w: unexpected build jail name %q", jail.ErrInvalidParams, name)
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.cleanup", Params: BuildCleanupParams{BuildID: buildID},
	}, nil)
	return mapBuildJailClientError(err)
}

// Unmount is a no-op because helper build runs always unmount and remove their
// temporary devfs and jail after the command completes.
func (c *ClientBuildJail) Unmount(context.Context, string) error {
	return nil
}

// Publish snapshots and publishes a working build dataset as an immutable
// layer through the helper.
func (c *ClientBuildJail) Publish(
	ctx context.Context, request build.PublishRequest,
) (build.PublishResult, error) {
	var result BuildPublishResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.publish", Params: BuildPublishParams{
			DatasetRoot: request.DatasetRoot, WorkingDataset: request.WorkingDataset,
			LayerIdentity: request.LayerIdentity, Parent: request.Parent, Mode: request.Mode,
		},
	}, &result)
	if err != nil {
		return build.PublishResult{}, mapBuildClientError(err)
	}
	return build.PublishResult{
		LayerDataset: result.LayerDataset, Published: result.Published,
	}, nil
}

// Cleanup removes helper-owned build session resources.
func (c *ClientBuildJail) Cleanup(ctx context.Context, request build.CleanupRequest) error {
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.cleanup", Params: BuildCleanupParams{
			BuildID: request.BuildID, WorkingDataset: request.WorkingDataset,
			LayerDataset: request.LayerDataset,
		},
	}, nil)
	return mapBuildJailClientError(err)
}

func mapBuildJailClientError(err error) error {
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
	case protocol.CodeUnauthorized:
		return fmt.Errorf("%w: %w", jail.ErrPermission, detail)
	default:
		return err
	}
}
