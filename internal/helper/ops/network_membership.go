package ops

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func (h *NetworkHandler) connect(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkConnectParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateMembershipRefs(params.Network, params.Jail); err != nil {
		return nil, networkOperationError(err)
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return h.connectLocked(ctx, call, params)
	})
}

func (h *NetworkHandler) connectLocked(
	ctx context.Context, call *Call, params helper.NetworkConnectParams,
) (any, error) {
	createdClaim := false
	completed := false
	if params.JailID != "" || params.JailName != "" {
		if !jailIDPattern.MatchString(params.JailID) || !jail.ValidName(params.JailName) {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeInvalidArgument, Message: "jail identity is invalid",
			})
		}
		var claimErr error
		createdClaim, claimErr = claimJail(ctx, call, params.JailID, params.JailName)
		if claimErr != nil {
			return nil, networkOperationError(claimErr)
		}
		defer func() {
			if createdClaim && !completed {
				cleanupCtx := context.WithoutCancel(ctx)
				_ = removeJailOwnership(cleanupCtx, call, params.JailID, params.JailName)
			}
		}()
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return nil, networkOperationError(err)
	}
	jailRecord, err := ownedJailRecord(call, &ownership, params.Jail)
	if err != nil {
		return nil, networkOperationError(err)
	}
	if params.JailID != "" &&
		(jailRecord.ID != params.JailID || jailRecord.Name != params.JailName) {
		return nil, networkOperationError(protocol.ErrorDetail{
			Code: protocol.CodeConflict, Message: "jail identity does not match ownership",
		})
	}
	network, err := ownedNetworkRecord(call, &ownership, params.Network)
	if err != nil {
		return nil, networkOperationError(err)
	}
	for _, existing := range network.Memberships {
		if existing.JailID == jailRecord.ID {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeConflict, Message: "jail is already connected to the network",
			})
		}
	}
	leases, err := call.Framework.State().LoadLeases()
	if err != nil {
		return nil, networkOperationError(err)
	}
	existingLeases := networkLeases(network.ID, leases.Addresses)
	address := params.IPAddress
	if address != "" {
		if err := vnet.ValidateStaticAddress(network, address, call.Peer.UID, existingLeases); err != nil {
			return nil, networkOperationError(err)
		}
	} else if address, err = vnet.AllocateAddress(network, existingLeases); err != nil {
		return nil, networkOperationError(err)
	}
	membershipID, err := call.Framework.NewID()
	if err != nil {
		return nil, networkOperationError(err)
	}
	membership := vnet.NetworkMembership{
		ID: membershipID, NetworkID: network.ID, JailID: jailRecord.ID,
		OwnerUID: call.Peer.UID, IPAddress: address, Aliases: params.Aliases,
		State: vnet.MembershipActive, CreatedAt: call.Framework.Now(),
	}
	membership.EpairHost, membership.EpairJail, _ = vnet.EpairNames(membership.ID)
	if err := vnet.ValidateMembership(network, membership); err != nil {
		return nil, networkOperationError(err)
	}
	updated := network
	updated.Memberships = append(append([]vnet.NetworkMembership(nil), network.Memberships...), membership)
	if err := vnet.ValidateNetwork(updated); err != nil {
		return nil, networkOperationError(err)
	}
	lease := membershipLease(network, membership)
	ownershipRecord, err := call.Framework.NewOwnership(
		call.Peer, "membership", membership.ID, membershipOwnershipName(network, jailRecord),
		network.ID, membership.State,
	)
	if err != nil {
		return nil, networkOperationError(err)
	}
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
		if err := h.memberships.ConfigureMembership(attachCtx, call, jailRecord.Name, network, membership); err != nil {
			detachErr := h.memberships.DetachMembership(context.WithoutCancel(attachCtx), network, membership)
			return errors.Join(err, detachErr)
		}
		return nil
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
		call, "network.connect", membership.ID, membershipSentinels(network, membership),
	)
	if err != nil {
		return nil, networkOperationError(err)
	}
	if err := attach(ctx); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		return nil, networkOperationError(err)
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := call.Framework.UpdateLeases(ctx, func(file *helper.LeasesFile) error {
		return AddAddressLease(file, lease)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		cleanupErr := detach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, cleanupErr))
	}
	if err := call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
		return replaceNetworkMemberships(file, updated)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		leaseErr := call.Framework.UpdateLeases(cleanupCtx, func(file *helper.LeasesFile) error {
			return ReleaseAddressLease(file, call.Peer, network.ID, membership.IPAddress,
				"membership", membership.ID)
		})
		cleanupErr := detach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, leaseErr, cleanupErr))
	}
	if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		return AddOwnership(file, ownershipRecord)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		networkErr := call.Framework.UpdateNetworks(cleanupCtx, func(file *helper.NetworksFile) error {
			return replaceNetworkMemberships(file, network)
		})
		leaseErr := call.Framework.UpdateLeases(cleanupCtx, func(file *helper.LeasesFile) error {
			return ReleaseAddressLease(file, call.Peer, network.ID, membership.IPAddress,
				"membership", membership.ID)
		})
		cleanupErr := detach(cleanupCtx)
		return nil, networkOperationError(errors.Join(err, networkErr, leaseErr, cleanupErr))
	}
	closeNetworkJournal(call, journal, helper.JournalCommitted)
	completed = true
	return helper.NetworkMembershipResult{Network: updated, Membership: membership}, nil
}

func validateMembershipRefs(networkRef, jailRef string) error {
	if networkRef == "" || strings.TrimSpace(networkRef) != networkRef ||
		jailRef == "" || strings.TrimSpace(jailRef) != jailRef {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "membership reference is invalid"}
	}
	return nil
}

func ownedJailRecord(
	call *Call, ownership *helper.OwnershipFile, ref string,
) (helper.OwnershipRecord, error) {
	index := findJailRecord(ownership, "", ref)
	if index < 0 {
		return helper.OwnershipRecord{}, protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "jail not found",
		}
	}
	record := ownership.Records[index]
	if err := authorizeOwnerUID(call.Peer, record.OwnerUID); err != nil {
		return helper.OwnershipRecord{}, err
	}
	return record, nil
}

func ownedNetworkRecord(
	call *Call, ownership *helper.OwnershipFile, ref string,
) (vnet.NetworkRecord, error) {
	index := findNetworkOwnership(ownership, ref)
	if index < 0 {
		return vnet.NetworkRecord{}, protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "network not found",
		}
	}
	record := ownership.Records[index]
	if err := authorizeOwnerUID(call.Peer, record.OwnerUID); err != nil {
		return vnet.NetworkRecord{}, err
	}
	networks, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return vnet.NetworkRecord{}, err
	}
	networkIndex := findNetworkByID(networks.Networks, record.ID)
	if networkIndex < 0 {
		return vnet.NetworkRecord{}, protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "network state is inconsistent",
		}
	}
	network := networks.Networks[networkIndex]
	if err := authorizeOwnerUID(call.Peer, network.OwnerUID); err != nil {
		return vnet.NetworkRecord{}, err
	}
	return network, nil
}

func networkLeases(networkID string, leases []helper.AddressLease) []vnet.AddressLease {
	converted := make([]vnet.AddressLease, 0, len(leases))
	for _, lease := range leases {
		if lease.NetworkID != networkID {
			continue
		}
		converted = append(converted, vnet.AddressLease{
			NetworkID: lease.NetworkID, Address: lease.Address, PrefixLen: lease.PrefixLen,
			OwnerUID: lease.OwnerUID, ResourceKind: lease.ResourceKind,
			ResourceID: lease.ResourceID, AllocatedAt: lease.AllocatedAt,
		})
	}
	return converted
}

func membershipLease(network vnet.NetworkRecord, membership vnet.NetworkMembership) helper.AddressLease {
	prefix, _ := netip.ParsePrefix(network.Subnet)
	return helper.AddressLease{
		NetworkID: network.ID, Address: membership.IPAddress, PrefixLen: prefix.Bits(),
		OwnerUID: membership.OwnerUID, ResourceKind: "membership", ResourceID: membership.ID,
		AllocatedAt: membership.CreatedAt,
	}
}

func membershipOwnershipName(network vnet.NetworkRecord, jail helper.OwnershipRecord) string {
	return network.Name + "/" + jail.Name
}

func membershipSentinels(
	network vnet.NetworkRecord, membership vnet.NetworkMembership,
) helper.JournalSentinels {
	return helper.JournalSentinels{
		Interfaces: []string{membership.EpairHost, membership.EpairJail},
		Leases:     []string{network.ID + "/" + membership.IPAddress},
	}
}

func replaceNetworkMemberships(file *helper.NetworksFile, updated vnet.NetworkRecord) error {
	for index := range file.Networks {
		if file.Networks[index].ID == updated.ID {
			file.Networks[index] = updated
			return nil
		}
	}
	return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "network not found"}
}
