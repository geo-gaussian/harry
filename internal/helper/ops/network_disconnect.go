package ops

import (
	"context"
	"errors"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func (h *NetworkHandler) disconnect(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkDisconnectParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateMembershipRefs(params.Network, params.Jail); err != nil {
		return nil, networkOperationError(err)
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return h.disconnectLocked(ctx, call, params)
	})
}

func (h *NetworkHandler) disconnectLocked(
	ctx context.Context, call *Call, params helper.NetworkDisconnectParams,
) (any, error) {
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return nil, networkOperationError(err)
	}
	jailRecord, err := ownedJailRecord(call, &ownership, params.Jail)
	if err != nil {
		return nil, networkOperationError(err)
	}
	network, err := ownedNetworkRecord(call, &ownership, params.Network)
	if err != nil {
		return nil, networkOperationError(err)
	}
	index := findMembershipIndex(network, jailRecord.ID)
	if index < 0 {
		if !params.Force {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeNotFound, Message: "network membership not found",
			})
		}
		return helper.NetworkMembershipResult{Network: network}, nil
	}
	membership := network.Memberships[index]
	if err := authorizeOwnerUID(call.Peer, membership.OwnerUID); err != nil {
		return nil, networkOperationError(err)
	}
	if _, found := FindOwnership(ownership, "membership", membership.ID); !found {
		return nil, networkOperationError(protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "membership ownership is inconsistent",
		})
	}
	updated := network
	updated.Memberships = append(append([]vnet.NetworkMembership(nil), network.Memberships[:index]...),
		network.Memberships[index+1:]...)
	lease := membershipLease(network, membership)
	running := false
	if h.memberships != nil {
		running, err = h.memberships.IsRunning(ctx, jailRecord.Name)
		if err != nil {
			return nil, networkOperationError(err)
		}
	}
	attach := func(attachCtx context.Context) error {
		if h.memberships == nil {
			return h.backend.Attach(attachCtx, network, membership)
		}
		if !running {
			return nil
		}
		if err := h.memberships.AttachMembershipToJail(
			attachCtx, network, membership, jailRecord.Name,
		); err != nil {
			return err
		}
		return h.memberships.ConfigureMembership(attachCtx, call, jailRecord.Name, network, membership)
	}
	detach := func(detachCtx context.Context) error {
		if h.memberships == nil {
			return h.backend.Detach(detachCtx, network, membership)
		}
		if !running {
			return nil
		}
		return h.memberships.DetachMembership(detachCtx, network, membership)
	}
	journal, err := startNetworkJournal(
		call, "network.disconnect", membership.ID, membershipSentinels(network, membership),
	)
	if err != nil {
		return nil, networkOperationError(err)
	}
	if err := detach(ctx); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		return nil, networkOperationError(err)
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := call.Framework.UpdateLeases(ctx, func(file *helper.LeasesFile) error {
		return ReleaseAddressLease(file, call.Peer, network.ID, membership.IPAddress,
			"membership", membership.ID)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		cleanupErr := attach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, cleanupErr))
	}
	if err := call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
		return replaceNetworkMemberships(file, updated)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		leaseErr := call.Framework.UpdateLeases(cleanupCtx, func(file *helper.LeasesFile) error {
			return AddAddressLease(file, lease)
		})
		cleanupErr := attach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, leaseErr, cleanupErr))
	}
	if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		return RemoveOwnership(file, call.Peer, "membership", membership.ID)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		networkErr := call.Framework.UpdateNetworks(cleanupCtx, func(file *helper.NetworksFile) error {
			return replaceNetworkMemberships(file, network)
		})
		leaseErr := call.Framework.UpdateLeases(cleanupCtx, func(file *helper.LeasesFile) error {
			return AddAddressLease(file, lease)
		})
		cleanupErr := attach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, networkErr, leaseErr, cleanupErr))
	}
	closeNetworkJournal(call, journal, helper.JournalCommitted)
	return helper.NetworkMembershipResult{Network: updated, Membership: membership}, nil
}

func findMembershipIndex(network vnet.NetworkRecord, jailID string) int {
	for index, membership := range network.Memberships {
		if membership.JailID == jailID {
			return index
		}
	}
	return -1
}
