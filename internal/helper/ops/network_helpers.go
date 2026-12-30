package ops

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func buildNetworkRecord(
	call *Call, params helper.NetworkCreateParams,
) (vnet.NetworkRecord, helper.OwnershipRecord, error) {
	driver := params.Driver
	if driver == "" {
		driver = vnet.DriverBridge
	}
	subnet := params.Subnet
	if subnet == "" {
		subnet = "10.0.0.0/24"
	}
	gateway := params.Gateway
	if gateway == "" {
		prefix, err := netip.ParsePrefix(subnet)
		if err != nil || !prefix.Addr().Is4() {
			return vnet.NetworkRecord{}, helper.OwnershipRecord{},
				fmt.Errorf("%w: subnet %q", vnet.ErrInvalidNetwork, subnet)
		}
		gateway = prefix.Masked().Addr().Next().String()
	}
	ownership, err := call.Framework.NewOwnership(
		call.Peer, "network", "", params.Name, "", "active",
	)
	if err != nil {
		return vnet.NetworkRecord{}, helper.OwnershipRecord{}, err
	}
	bridge, _ := vnet.BridgeName(ownership.ID)
	record := vnet.NetworkRecord{
		ID: ownership.ID, Name: params.Name, Driver: driver,
		Subnet: subnet, Gateway: gateway, IPRange: params.IPRange,
		Internal: params.Internal, Labels: params.Labels,
		OwnerUID: call.Peer.UID, Bridge: bridge, CreatedAt: ownership.CreatedAt,
	}
	if err := vnet.ValidateNetwork(record); err != nil {
		return vnet.NetworkRecord{}, helper.OwnershipRecord{}, err
	}
	prefix, _ := netip.ParsePrefix(record.Subnet)
	if err := vnet.CheckManagedSubnet(prefix, call.Framework.Policy().Managed.NetworkCIDRs); err != nil {
		return vnet.NetworkRecord{}, helper.OwnershipRecord{}, err
	}
	return record, ownership, nil
}

func visibleNetworks(call *Call) ([]vnet.NetworkRecord, error) {
	networks, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return nil, err
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]vnet.NetworkRecord, len(networks.Networks))
	for _, record := range networks.Networks {
		byID[record.ID] = record
	}
	visible := make([]vnet.NetworkRecord, 0, len(networks.Networks))
	for _, record := range ownership.Records {
		if record.Kind != "network" {
			continue
		}
		if call.Peer.UID != 0 && record.OwnerUID != call.Peer.UID {
			continue
		}
		if networkRecord, ok := byID[record.ID]; ok {
			visible = append(visible, networkRecord)
		}
	}
	sort.Slice(visible, func(i, j int) bool {
		return visible[i].Name < visible[j].Name ||
			(visible[i].Name == visible[j].Name && visible[i].ID < visible[j].ID)
	})
	return visible, nil
}

func findNetworkOwnership(file *helper.OwnershipFile, ref string) int {
	for index, record := range file.Records {
		if record.Kind == "network" && (record.ID == ref || record.Name == ref) {
			return index
		}
	}
	return -1
}

func findNetworkByID(records []vnet.NetworkRecord, id string) int {
	for index, record := range records {
		if record.ID == id {
			return index
		}
	}
	return -1
}

func removeNetworkByID(records []vnet.NetworkRecord, id string) []vnet.NetworkRecord {
	filtered := make([]vnet.NetworkRecord, 0, len(records))
	for _, record := range records {
		if record.ID != id {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func networkSentinels(record vnet.NetworkRecord) helper.JournalSentinels {
	sentinels := helper.JournalSentinels{Interfaces: []string{record.Bridge}}
	if !record.Internal {
		sentinels.Anchors = []string{network.DefaultAnchor + "/net-" + record.ID}
	}
	return sentinels
}

func startNetworkJournal(
	call *Call, operation, resourceID string, sentinels helper.JournalSentinels,
) (helper.OperationJournal, error) {
	journal, err := call.Framework.NewJournal(call.Peer, operation, resourceID, sentinels)
	if err != nil {
		return helper.OperationJournal{}, err
	}
	advanced, _ := call.Framework.AdvanceJournal(journal, helper.JournalApplying)
	if err := call.Framework.State().SaveJournal(advanced); err != nil {
		return helper.OperationJournal{}, err
	}
	return advanced, nil
}

func closeNetworkJournal(call *Call, journal helper.OperationJournal, phase string) {
	advanced, _ := call.Framework.AdvanceJournal(journal, phase)
	if err := call.Framework.State().SaveJournal(advanced); err == nil {
		_ = call.Framework.State().RemoveJournal(advanced.ID)
	}
}

func withNetworkLock(
	ctx context.Context, call *Call, keys []string, run func() (any, error),
) (any, error) {
	if call == nil || call.Framework == nil {
		return nil, errors.New("operation framework is unavailable")
	}
	locked := make([]string, len(keys))
	for index, key := range keys {
		locked[index] = "network:" + key
	}
	unlock, err := call.Framework.Locks().Acquire(ctx, locked...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return run()
}
