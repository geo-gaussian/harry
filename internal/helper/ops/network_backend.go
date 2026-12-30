package ops

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type networkBackend interface {
	Create(ctx context.Context, record vnet.NetworkRecord, policy *helper.Policy) error
	Remove(ctx context.Context, record vnet.NetworkRecord, policy *helper.Policy) error
	Attach(ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership) error
	Detach(ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership) error
}

type networkOperations struct {
	vnet       network.VNetManager
	rules      network.NetworkRulesManager
	forwarding network.ForwardingManager
}

var _ networkBackend = (*networkOperations)(nil)

func newNetworkOperations(
	vnetManager network.VNetManager,
	rules network.NetworkRulesManager,
	forwarding network.ForwardingManager,
) (*networkOperations, error) {
	if vnetManager == nil || rules == nil || forwarding == nil {
		return nil, errors.New("network operations require vnet, rules and forwarding managers")
	}
	return &networkOperations{vnet: vnetManager, rules: rules, forwarding: forwarding}, nil
}

func (o *networkOperations) Create(
	ctx context.Context, record vnet.NetworkRecord, policy *helper.Policy,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gatewayCIDR, err := bridgeGatewayCIDR(record)
	if err != nil {
		return err
	}
	external := ""
	if !record.Internal {
		external, err = publishedInterface(policy)
		if err != nil {
			return err
		}
	}
	if _, err := o.vnet.EnsureBridge(ctx, record.Bridge, gatewayCIDR, false); err != nil {
		return err
	}
	if external == "" {
		return nil
	}
	if err := o.rules.ApplyNetworkRules(ctx, record.ID, external, record.Subnet); err != nil {
		return errors.Join(err,
			o.rules.RemoveNetworkRules(context.WithoutCancel(ctx), record.ID),
			o.vnet.DeleteBridge(context.WithoutCancel(ctx), record.Bridge))
	}
	if _, err := o.forwarding.EnsureForwarding(ctx); err != nil {
		return errors.Join(err,
			o.rules.RemoveNetworkRules(context.WithoutCancel(ctx), record.ID),
			o.vnet.DeleteBridge(context.WithoutCancel(ctx), record.Bridge))
	}
	return nil
}

func (o *networkOperations) Remove(
	ctx context.Context, record vnet.NetworkRecord, _ *helper.Policy,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !record.Internal {
		if err := o.rules.RemoveNetworkRules(ctx, record.ID); err != nil {
			return err
		}
	}
	return o.vnet.DeleteBridge(ctx, record.Bridge)
}

func (o *networkOperations) Attach(
	ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.vnet.AttachEpair(ctx, network.Bridge, membership.EpairHost, membership.EpairJail)
}

func (o *networkOperations) Detach(
	ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.vnet.DetachEpair(ctx, network.Bridge, membership.EpairHost)
}

func bridgeGatewayCIDR(record vnet.NetworkRecord) (string, error) {
	prefix, err := netip.ParsePrefix(record.Subnet)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() {
		return "", fmt.Errorf("%w: %q", network.ErrInvalidBlock, record.Subnet)
	}
	gateway, err := netip.ParseAddr(record.Gateway)
	if err != nil || !gateway.Is4() || !prefix.Contains(gateway) {
		return "", fmt.Errorf("%w: %q", network.ErrInvalidGateway, record.Gateway)
	}
	return gateway.String() + "/" + strconv.Itoa(prefix.Bits()), nil
}

func publishedInterface(policy *helper.Policy) (string, error) {
	if policy == nil || len(policy.Managed.PublishedInterfaces) == 0 {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "no published interface is managed",
		}
	}
	return policy.Managed.PublishedInterfaces[0], nil
}
