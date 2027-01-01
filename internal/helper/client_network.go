package helper

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

// Client network error classes.
var (
	ErrNetworkNotFound    = errors.New("network not found")
	ErrNetworkConflict    = errors.New("network conflict")
	ErrNetworkPermission  = errors.New("network permission denied")
	ErrNetworkUnavailable = errors.New("network unavailable")
)

// ClientNetwork exposes typed managed network operations.
type ClientNetwork struct {
	client *Client
}

// NewNetworkClient validates the helper client and returns network operations.
func NewNetworkClient(client *Client) (*ClientNetwork, error) {
	if client == nil {
		return nil, errors.New("network client requires a helper client")
	}
	return &ClientNetwork{client: client}, nil
}

func (c *ClientNetwork) configured() error {
	if c == nil || c.client == nil {
		return errors.New("network client is not configured")
	}
	return nil
}

func (c *ClientNetwork) call(
	ctx context.Context, operation string, params any, result any,
) error {
	return mapNetworkClientError(
		c.client.Call(ctx, CallOptions{Operation: operation, Params: params}, result),
	)
}

// Create creates a helper-owned managed network.
func (c *ClientNetwork) Create(
	ctx context.Context, params NetworkCreateParams,
) (vnet.NetworkRecord, error) {
	if err := c.configured(); err != nil {
		return vnet.NetworkRecord{}, err
	}
	var result NetworkResult
	if err := c.call(ctx, "network.create", params, &result); err != nil {
		return vnet.NetworkRecord{}, err
	}
	return result.Network, nil
}

// Inspect returns helper-owned networks matching refs in request order.
func (c *ClientNetwork) Inspect(ctx context.Context, refs []string) ([]vnet.NetworkRecord, error) {
	if err := c.configured(); err != nil {
		return nil, err
	}
	var result NetworkInspectResult
	if err := c.call(ctx, "network.inspect", NetworkInspectParams{Refs: refs}, &result); err != nil {
		return nil, err
	}
	return append([]vnet.NetworkRecord(nil), result.Networks...), nil
}

// EnsureDefaultNetwork returns the named default network, creating it with
// subnet when absent.
func (c *ClientNetwork) EnsureDefaultNetwork(
	ctx context.Context, name, subnet string,
) (vnet.NetworkRecord, error) {
	networks, err := c.List(ctx)
	if err != nil {
		return vnet.NetworkRecord{}, err
	}
	for _, record := range networks {
		if record.Name != name {
			continue
		}
		if record.Subnet == subnet {
			return record, nil
		}
		return c.Create(ctx, NetworkCreateParams{
			Name: name, Subnet: subnet, ReplaceDefault: true,
		})
	}
	return c.Create(ctx, NetworkCreateParams{Name: name, Subnet: subnet})
}

// List returns all networks owned by the caller.
func (c *ClientNetwork) List(ctx context.Context) ([]vnet.NetworkRecord, error) {
	if err := c.configured(); err != nil {
		return nil, err
	}
	var result NetworkListResult
	if err := c.call(ctx, "network.list", NetworkListParams{}, &result); err != nil {
		return nil, err
	}
	return append([]vnet.NetworkRecord(nil), result.Networks...), nil
}

// Remove removes one helper-owned network by ID or name.
func (c *ClientNetwork) Remove(ctx context.Context, ref string) (vnet.NetworkRecord, error) {
	if err := c.configured(); err != nil {
		return vnet.NetworkRecord{}, err
	}
	var result NetworkResult
	if err := c.call(ctx, "network.remove", NetworkRemoveParams{Ref: ref}, &result); err != nil {
		return vnet.NetworkRecord{}, err
	}
	return result.Network, nil
}

// Connect adds one jail membership to a helper-owned network.
func (c *ClientNetwork) Connect(
	ctx context.Context, params NetworkConnectParams,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	if err := c.configured(); err != nil {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, err
	}
	var result NetworkMembershipResult
	if err := c.call(ctx, "network.connect", params, &result); err != nil {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, err
	}
	return result.Network, result.Membership, nil
}

// Disconnect removes one jail membership from a helper-owned network.
func (c *ClientNetwork) Disconnect(
	ctx context.Context, params NetworkDisconnectParams,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	if err := c.configured(); err != nil {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, err
	}
	var result NetworkMembershipResult
	if err := c.call(ctx, "network.disconnect", params, &result); err != nil {
		return vnet.NetworkRecord{}, vnet.NetworkMembership{}, err
	}
	return result.Network, result.Membership, nil
}

// Prune removes eligible unused helper-owned networks and releases their leases.
func (c *ClientNetwork) Prune(
	ctx context.Context, params NetworkPruneParams,
) (NetworkPruneResult, error) {
	if err := c.configured(); err != nil {
		return NetworkPruneResult{}, err
	}
	var result NetworkPruneResult
	if err := c.call(ctx, "network.prune", params, &result); err != nil {
		return NetworkPruneResult{}, err
	}
	return NetworkPruneResult{
		Removed: append([]vnet.NetworkRecord(nil), result.Removed...),
		Failed:  append([]string(nil), result.Failed...),
	}, nil
}

func mapNetworkClientError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument, protocol.CodeInvalidPath, protocol.CodePathEscape:
		return fmt.Errorf("%w: %w", vnet.ErrInvalidNetwork, detail)
	case protocol.CodeNotFound:
		return fmt.Errorf("%w: %w", ErrNetworkNotFound, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", ErrNetworkConflict, detail)
	case protocol.CodeUnauthorized, protocol.CodeNotOwner:
		return fmt.Errorf("%w: %w", ErrNetworkPermission, detail)
	case protocol.CodeUnavailable, protocol.CodeBusy, protocol.CodeInternal:
		return fmt.Errorf("%w: %w", ErrNetworkUnavailable, detail)
	default:
		return err
	}
}
