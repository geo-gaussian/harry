package ops

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func (h *NetworkHandler) prune(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkPruneParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateNetworkLabelFilters(params.Labels); err != nil {
		return nil, networkOperationError(err)
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		return h.pruneLocked(ctx, call, params)
	})
}

func (h *NetworkHandler) pruneLocked(
	ctx context.Context, call *Call, params helper.NetworkPruneParams,
) (any, error) {
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return nil, networkOperationError(err)
	}
	networks, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return nil, networkOperationError(err)
	}
	candidates := eligiblePruneNetworks(call.Peer, ownership, networks.Networks, params.Labels)
	result := helper.NetworkPruneResult{
		Removed: make([]vnet.NetworkRecord, 0, len(candidates)),
		Failed:  make([]string, 0),
	}
	for _, target := range candidates {
		if err := h.pruneOne(ctx, call, target); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			result.Failed = append(result.Failed, target.Name)
			continue
		}
		result.Removed = append(result.Removed, target)
	}
	return result, nil
}

func (h *NetworkHandler) pruneOne(
	ctx context.Context, call *Call, target vnet.NetworkRecord,
) error {
	journal, err := startNetworkJournal(
		call, "network.prune", target.ID, networkSentinels(target),
	)
	if err != nil {
		return err
	}
	if err := h.backend.Remove(ctx, target, call.Framework.Policy()); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		return err
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if err := call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
		file.Networks = removeNetworkByID(file.Networks, target.ID)
		return nil
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		restoreErr := h.backend.Create(cleanupCtx, target, call.Framework.Policy())
		return errors.Join(err, restoreErr)
	}
	var released []helper.AddressLease
	if err := call.Framework.UpdateLeases(ctx, func(file *helper.LeasesFile) error {
		removed, err := releaseNetworkLeases(file, call.Peer, target.ID)
		if err != nil {
			return err
		}
		released = removed
		return nil
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		networkErr := call.Framework.UpdateNetworks(cleanupCtx, func(file *helper.NetworksFile) error {
			file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), target)
			return nil
		})
		restoreErr := h.backend.Create(cleanupCtx, target, call.Framework.Policy())
		return errors.Join(err, networkErr, restoreErr)
	}
	if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		return RemoveOwnership(file, call.Peer, "network", target.ID)
	}); err != nil {
		closeNetworkJournal(call, journal, helper.JournalRolledBack)
		networkErr := call.Framework.UpdateNetworks(cleanupCtx, func(file *helper.NetworksFile) error {
			file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), target)
			return nil
		})
		leaseErr := restoreNetworkLeases(cleanupCtx, call, released)
		restoreErr := h.backend.Create(cleanupCtx, target, call.Framework.Policy())
		return errors.Join(err, networkErr, leaseErr, restoreErr)
	}
	closeNetworkJournal(call, journal, helper.JournalCommitted)
	return nil
}

func restoreNetworkLeases(ctx context.Context, call *Call, leases []helper.AddressLease) error {
	if len(leases) == 0 {
		return nil
	}
	return call.Framework.UpdateLeases(ctx, func(file *helper.LeasesFile) error {
		for _, lease := range leases {
			if err := AddAddressLease(file, lease); err != nil {
				return err
			}
		}
		return nil
	})
}

func releaseNetworkLeases(
	file *helper.LeasesFile, peer helper.PeerIdentity, networkID string,
) ([]helper.AddressLease, error) {
	if err := file.Validate(); err != nil {
		return nil, err
	}
	kept := make([]helper.AddressLease, 0, len(file.Addresses))
	released := make([]helper.AddressLease, 0)
	for _, lease := range file.Addresses {
		if lease.NetworkID != networkID {
			kept = append(kept, lease)
			continue
		}
		if err := authorizeOwnerUID(peer, lease.OwnerUID); err != nil {
			return nil, err
		}
		released = append(released, lease)
	}
	file.Addresses = kept
	return released, nil
}

func eligiblePruneNetworks(
	peer helper.PeerIdentity, ownership helper.OwnershipFile,
	networks []vnet.NetworkRecord, filters []helper.NetworkLabelFilter,
) []vnet.NetworkRecord {
	byID := make(map[string]vnet.NetworkRecord, len(networks))
	for _, record := range networks {
		byID[record.ID] = record
	}
	selected := make([]vnet.NetworkRecord, 0)
	for _, owned := range ownership.Records {
		if owned.Kind != "network" || owned.OwnerUID != peer.UID {
			continue
		}
		record, ok := byID[owned.ID]
		if !ok || record.OwnerUID != peer.UID {
			continue
		}
		if record.Name == "harry" || len(record.Memberships) > 0 {
			continue
		}
		if !matchesNetworkLabels(record.Labels, filters) {
			continue
		}
		selected = append(selected, record)
	}
	sort.Slice(selected, func(i, j int) bool {
		return selected[i].Name < selected[j].Name ||
			(selected[i].Name == selected[j].Name && selected[i].ID < selected[j].ID)
	})
	return selected
}

func matchesNetworkLabels(labels map[string]string, filters []helper.NetworkLabelFilter) bool {
	for _, filter := range filters {
		value, ok := labels[filter.Key]
		if !ok || (filter.HasValue && value != filter.Value) {
			return false
		}
	}
	return true
}

func validateNetworkLabelFilters(filters []helper.NetworkLabelFilter) error {
	for _, filter := range filters {
		if filter.Key == "" || len(filter.Key) > 64 ||
			strings.TrimSpace(filter.Key) != filter.Key ||
			strings.IndexFunc(filter.Key, unicode.IsControl) >= 0 ||
			len(filter.Value) > 256 ||
			strings.IndexFunc(filter.Value, unicode.IsControl) >= 0 {
			return protocol.ErrorDetail{
				Code: protocol.CodeInvalidArgument, Message: "network label filter is invalid",
			}
		}
	}
	return nil
}
