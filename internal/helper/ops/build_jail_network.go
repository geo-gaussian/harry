package ops

import (
	"context"
	"errors"
	"net/netip"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

const buildDefaultNetworkName = "harry"

var (
	updateBuildLeases = func(
		ctx context.Context, call *Call, mutate func(*helper.LeasesFile) error,
	) error {
		return call.Framework.UpdateLeases(ctx, mutate)
	}
	updateBuildNetworks = func(
		ctx context.Context, call *Call, mutate func(*helper.NetworksFile) error,
	) error {
		return call.Framework.UpdateNetworks(ctx, mutate)
	}
	updateBuildOwnership = func(
		ctx context.Context, call *Call, mutate func(*helper.OwnershipFile) error,
	) error {
		return call.Framework.UpdateOwnership(ctx, mutate)
	}
)

type preparedBuildNetwork struct {
	network    vnet.NetworkRecord
	membership vnet.NetworkMembership
}

func validateBuildNetworkCIDR(call *Call, value string) error {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() ||
		prefix.String() != value || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return invalidBuildArgument("build network CIDR must be a canonical IPv4 prefix between /8 and /30")
	}
	if err := vnet.CheckManagedSubnet(prefix, call.Framework.Policy().Managed.NetworkCIDRs); err != nil {
		return networkOperationError(err)
	}
	return nil
}

func (h *BuildJailHandler) ensureDefaultNetwork(
	ctx context.Context, call *Call, cidr string,
) (vnet.NetworkRecord, error) {
	file, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return vnet.NetworkRecord{}, networkOperationError(err)
	}
	for index := range file.Networks {
		record := file.Networks[index]
		if record.Name != buildDefaultNetworkName {
			continue
		}
		if record.Internal && record.Subnet == cidr {
			return vnet.NetworkRecord{}, invalidBuildArgument(
				"build jail requires an external default network")
		}
		if record.Subnet != cidr {
			if len(record.Memberships) > 0 {
				return vnet.NetworkRecord{}, invalidBuildArgument(
					"default network subnet " + record.Subnet + " does not match configured CIDR " + cidr)
			}
			if err := h.removeUnusedDefaultNetwork(ctx, call, record); err != nil {
				return vnet.NetworkRecord{}, err
			}
			file.Networks = removeNetworkByID(file.Networks, record.ID)
			break
		}
		return record, nil
	}
	record, ownership, err := buildNetworkRecord(call, helper.NetworkCreateParams{
		Name: buildDefaultNetworkName, Subnet: cidr,
	})
	if err != nil {
		return vnet.NetworkRecord{}, networkOperationError(err)
	}
	if err := vnet.ValidateNetworkOverlaps(record, file.Networks, nil); err != nil {
		return vnet.NetworkRecord{}, networkOperationError(err)
	}
	if h.networks == nil {
		return vnet.NetworkRecord{}, protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "build network backend is unavailable",
		}
	}
	journal, err := startNetworkJournal(call, "network.create", record.ID, networkSentinels(record))
	if err != nil {
		return vnet.NetworkRecord{}, networkOperationError(err)
	}
	if err := h.networks.Create(ctx, record, call.Framework.Policy()); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		return vnet.NetworkRecord{}, networkOperationError(err)
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := updateBuildNetworks(ctx, call, func(file *helper.NetworksFile) error {
		file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), record)
		return nil
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		cleanupErr := h.networks.Remove(cleanupCtx, record, call.Framework.Policy())
		return vnet.NetworkRecord{}, networkOperationError(errors.Join(err, cleanupErr))
	}
	if err := updateBuildOwnership(ctx, call, func(file *helper.OwnershipFile) error {
		return AddOwnership(file, ownership)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		revertErr := updateBuildNetworks(cleanupCtx, call, func(file *helper.NetworksFile) error {
			file.Networks = removeNetworkByID(file.Networks, record.ID)
			return nil
		})
		cleanupErr := h.networks.Remove(cleanupCtx, record, call.Framework.Policy())
		return vnet.NetworkRecord{}, networkOperationError(errors.Join(err, revertErr, cleanupErr))
	}
	closeNetworkJournal(call, journal, helper.JournalCommitted)
	return record, nil
}

func (h *BuildJailHandler) removeUnusedDefaultNetwork(
	ctx context.Context, call *Call, record vnet.NetworkRecord,
) error {
	return removeUnusedDefaultNetwork(ctx, call, h.networks, record)
}

func removeUnusedDefaultNetwork(
	ctx context.Context, call *Call, backend networkBackend, record vnet.NetworkRecord,
) error {
	if backend == nil {
		return protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "build network backend is unavailable",
		}
	}
	if err := backend.Remove(ctx, record, call.Framework.Policy()); err != nil {
		return networkOperationError(err)
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := updateBuildNetworks(ctx, call, func(file *helper.NetworksFile) error {
		file.Networks = removeNetworkByID(file.Networks, record.ID)
		return nil
	}); err != nil {
		restoreErr := backend.Create(cleanupCtx, record, call.Framework.Policy())
		return networkOperationError(errors.Join(err, restoreErr))
	}
	if err := updateBuildOwnership(ctx, call, func(file *helper.OwnershipFile) error {
		return removeNetworkOwnership(file, record.ID)
	}); err != nil {
		restoreNetworks := updateBuildNetworks(cleanupCtx, call, func(file *helper.NetworksFile) error {
			file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), record)
			return nil
		})
		restoreBackend := backend.Create(cleanupCtx, record, call.Framework.Policy())
		return networkOperationError(errors.Join(err, restoreNetworks, restoreBackend))
	}
	return nil
}

func removeNetworkOwnership(file *helper.OwnershipFile, id string) error {
	kept := file.Records[:0]
	for _, record := range file.Records {
		if record.Kind == "network" && record.ID == id {
			continue
		}
		kept = append(kept, record)
	}
	file.Records = kept
	return file.Validate()
}

func (h *BuildJailHandler) prepareBuildNetwork(
	ctx context.Context, call *Call, params helper.BuildRunParams,
) (preparedBuildNetwork, error) {
	var prepared preparedBuildNetwork
	_, err := withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		network, err := h.ensureDefaultNetwork(ctx, call, params.NetworkCIDR)
		if err != nil {
			return nil, err
		}
		leases, err := call.Framework.State().LoadLeases()
		if err != nil {
			return nil, networkOperationError(err)
		}
		address, err := vnet.AllocateAddress(network, networkLeases(network.ID, leases.Addresses))
		if err != nil {
			return nil, networkOperationError(err)
		}
		membershipID, err := call.Framework.NewID()
		if err != nil {
			return nil, networkOperationError(err)
		}
		membership := vnet.NetworkMembership{
			ID: membershipID, NetworkID: network.ID, JailID: params.BuildID,
			OwnerUID: call.Peer.UID, IPAddress: address,
			State: vnet.MembershipActive, CreatedAt: call.Framework.Now(),
		}
		membership.EpairHost, membership.EpairJail, _ = vnet.EpairNames(membership.ID)
		if err := vnet.ValidateMembership(network, membership); err != nil {
			return nil, networkOperationError(err)
		}
		updated := network
		updated.Memberships = append(
			append([]vnet.NetworkMembership(nil), network.Memberships...), membership)
		if err := vnet.ValidateNetwork(updated); err != nil {
			return nil, networkOperationError(err)
		}
		lease := membershipLease(network, membership)
		jailName := helper.OwnershipRecord{Name: "hp-build-" + params.BuildID}
		ownership, err := call.Framework.NewOwnership(
			call.Peer, "membership", membership.ID,
			membershipOwnershipName(network, jailName), network.ID, membership.State,
		)
		if err != nil {
			return nil, networkOperationError(err)
		}
		journal, err := startNetworkJournal(
			call, "build.run", membership.ID, membershipSentinels(network, membership),
		)
		if err != nil {
			return nil, networkOperationError(err)
		}
		if err := h.memberships.AttachMembership(ctx, network, membership); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			return nil, networkOperationError(err)
		}
		cleanupCtx := context.WithoutCancel(ctx)
		release := func() error {
			return updateBuildLeases(cleanupCtx, call, func(file *helper.LeasesFile) error {
				return ReleaseAddressLease(file, call.Peer, network.ID, membership.IPAddress,
					"membership", membership.ID)
			})
		}
		if err := updateBuildLeases(ctx, call, func(file *helper.LeasesFile) error {
			return AddAddressLease(file, lease)
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			detachErr := h.memberships.DetachMembership(cleanupCtx, network, membership)
			return nil, networkOperationError(errors.Join(err, detachErr))
		}
		if err := updateBuildNetworks(ctx, call, func(file *helper.NetworksFile) error {
			return replaceNetworkMemberships(file, updated)
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			leaseErr := release()
			detachErr := h.memberships.DetachMembership(cleanupCtx, network, membership)
			return nil, networkOperationError(errors.Join(err, leaseErr, detachErr))
		}
		if err := updateBuildOwnership(ctx, call, func(file *helper.OwnershipFile) error {
			return AddOwnership(file, ownership)
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			networkErr := updateBuildNetworks(cleanupCtx, call, func(file *helper.NetworksFile) error {
				return replaceNetworkMemberships(file, network)
			})
			leaseErr := release()
			detachErr := h.memberships.DetachMembership(cleanupCtx, network, membership)
			return nil, networkOperationError(errors.Join(err, networkErr, leaseErr, detachErr))
		}
		closeNetworkJournal(call, journal, helper.JournalCommitted)
		prepared = preparedBuildNetwork{network: network, membership: membership}
		return struct{}{}, nil
	})
	return prepared, err
}

func (h *BuildJailHandler) cleanupBuildNetwork(
	ctx context.Context, call *Call, prepared preparedBuildNetwork,
) error {
	cleanupCtx := context.WithoutCancel(ctx)
	_, err := withNetworkLock(cleanupCtx, call, []string{"all"}, func() (any, error) {
		failures := make([]error, 0)
		if err := h.memberships.DetachMembership(
			cleanupCtx, prepared.network, prepared.membership,
		); err != nil {
			failures = append(failures, err)
		}
		if err := updateBuildLeases(cleanupCtx, call, func(file *helper.LeasesFile) error {
			err := ReleaseAddressLease(file, call.Peer, prepared.network.ID,
				prepared.membership.IPAddress, "membership", prepared.membership.ID)
			if detail, ok := protocol.AsErrorDetail(err); ok && detail.Code == protocol.CodeNotFound {
				return nil
			}
			return err
		}); err != nil {
			failures = append(failures, err)
		}
		if err := updateBuildNetworks(cleanupCtx, call, func(file *helper.NetworksFile) error {
			for index := range file.Networks {
				if file.Networks[index].ID != prepared.network.ID {
					continue
				}
				file.Networks[index] = removeNetworkMembershipByID(
					file.Networks[index], prepared.membership.ID)
				break
			}
			return nil
		}); err != nil {
			failures = append(failures, err)
		}
		if err := updateBuildOwnership(cleanupCtx, call, func(file *helper.OwnershipFile) error {
			kept := make([]helper.OwnershipRecord, 0, len(file.Records))
			for _, record := range file.Records {
				if record.Kind == "membership" && record.ID == prepared.membership.ID {
					continue
				}
				kept = append(kept, record)
			}
			file.Records = kept
			return nil
		}); err != nil {
			failures = append(failures, err)
		}
		return nil, errors.Join(failures...)
	})
	return err
}

func removeNetworkMembershipByID(network vnet.NetworkRecord, membershipID string) vnet.NetworkRecord {
	memberships := make([]vnet.NetworkMembership, 0, len(network.Memberships))
	for _, membership := range network.Memberships {
		if membership.ID != membershipID {
			memberships = append(memberships, membership)
		}
	}
	network.Memberships = memberships
	return network
}
