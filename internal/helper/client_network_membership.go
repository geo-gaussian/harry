package helper

import (
	"context"

	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/vnet"
)

var _ lifecycle.NetworkMembershipManager = (*ClientNetwork)(nil)

// ConnectJail creates a membership for a helper-owned or newly claimed jail.
func (c *ClientNetwork) ConnectJail(
	ctx context.Context, request lifecycle.NetworkConnectRequest,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	return c.Connect(ctx, NetworkConnectParams{
		Network: request.Network, Jail: request.JailID,
		JailID: request.JailID, JailName: request.JailName,
		IPAddress: request.IPAddress, Aliases: request.Aliases,
	})
}

// DisconnectJail removes a jail membership from a managed network.
func (c *ClientNetwork) DisconnectJail(
	ctx context.Context, network, jail string, force bool,
) (vnet.NetworkRecord, vnet.NetworkMembership, error) {
	return c.Disconnect(ctx, NetworkDisconnectParams{
		Network: network, Jail: jail, Force: force,
	})
}
