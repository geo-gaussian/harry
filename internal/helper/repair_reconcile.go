package helper

import (
	"net/netip"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/encode"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func reconcileNetworkOwnership(networks []vnet.NetworkRecord, plan *repairPlan) {
	networkByID := make(map[string]vnet.NetworkRecord, len(networks))
	membershipByID := make(map[string]vnet.NetworkMembership)
	for _, network := range networks {
		networkByID[network.ID] = network
		for _, membership := range network.Memberships {
			membershipByID[membership.ID] = membership
		}
	}
	presentNetworks := make(map[string]bool, len(networks))
	presentMemberships := make(map[string]bool)
	kept := make([]OwnershipRecord, 0, len(plan.ownership.Records))
	for _, record := range plan.ownership.Records {
		switch record.Kind {
		case "network":
			network, ok := networkByID[record.ID]
			if !ok {
				plan.changes = append(plan.changes,
					"remove orphan network ownership "+record.ID+" ("+record.Name+")")
				plan.ownershipChanged = true
				continue
			}
			presentNetworks[record.ID] = true
			if record.OwnerUID != network.OwnerUID || record.Name != network.Name {
				plan.warnings = append(plan.warnings,
					"network ownership "+record.ID+" does not match network state")
			}
		case "membership":
			membership, ok := membershipByID[record.ID]
			if !ok {
				plan.changes = append(plan.changes,
					"remove orphan membership ownership "+record.ID+" ("+record.Name+")")
				plan.ownershipChanged = true
				continue
			}
			presentMemberships[record.ID] = true
			if record.OwnerUID != membership.OwnerUID {
				plan.warnings = append(plan.warnings,
					"membership ownership "+record.ID+" does not match membership state")
			}
		}
		kept = append(kept, record)
	}
	plan.ownership.Records = kept
	sorted := append([]vnet.NetworkRecord(nil), networks...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name ||
			(sorted[i].Name == sorted[j].Name && sorted[i].ID < sorted[j].ID)
	})
	for _, network := range sorted {
		if !presentNetworks[network.ID] {
			plan.ownership.Records = append(plan.ownership.Records, OwnershipRecord{
				ID: network.ID, Kind: "network", Name: network.Name, OwnerUID: network.OwnerUID,
				State: "active", CreatedAt: network.CreatedAt.UTC(), UpdatedAt: network.CreatedAt.UTC(),
			})
			plan.ownershipChanged = true
			plan.changes = append(plan.changes,
				"add missing network ownership "+network.ID+" ("+network.Name+")")
		}
	}
	jailNames := map[string]string{}
	for _, record := range plan.ownership.Records {
		if record.Kind == "jail" {
			jailNames[record.ID] = record.Name
		}
	}
	for _, network := range sorted {
		memberships := append([]vnet.NetworkMembership(nil), network.Memberships...)
		sort.Slice(memberships, func(i, j int) bool { return memberships[i].ID < memberships[j].ID })
		for _, membership := range memberships {
			if presentMemberships[membership.ID] {
				continue
			}
			jailName := jailNames[membership.JailID]
			if jailName == "" {
				jailName = membership.JailID
			}
			name := network.Name + "/" + jailName
			plan.ownership.Records = append(plan.ownership.Records, OwnershipRecord{
				ID: membership.ID, Kind: "membership", Name: name, OwnerUID: membership.OwnerUID,
				ParentID: network.ID, State: membership.State, CreatedAt: membership.CreatedAt.UTC(),
				UpdatedAt: membership.CreatedAt.UTC(),
			})
			plan.ownershipChanged = true
			plan.changes = append(plan.changes,
				"add missing membership ownership "+membership.ID+" ("+name+")")
		}
	}
}

func planVolumeDatasets(policy *Policy, hosts []string, plan *repairPlan) {
	volumeNames := map[string]bool{}
	for _, record := range plan.ownership.Records {
		if record.Kind == "volume" {
			volumeNames[record.Name] = true
		}
	}
	present := map[string]bool{}
	for _, root := range managedRoots(policy) {
		prefix := strings.TrimRight(root, "/") + "/volumes/"
		for _, dataset := range hosts {
			if !strings.HasPrefix(dataset, prefix) {
				continue
			}
			component, _, _ := strings.Cut(strings.TrimPrefix(dataset, prefix), "/")
			if component == "" {
				continue
			}
			top := prefix + component
			if plan.ownedDatasets[top] {
				continue
			}
			name, err := encode.Decode(component)
			if err != nil || !volumeNames[name] {
				if plan.scheduleDataset(top) {
					plan.changes = append(plan.changes, "remove orphan volume dataset "+top)
				}
				continue
			}
			plan.ownedDatasets[top] = true
			present[name] = true
		}
	}
	kept := make([]OwnershipRecord, 0, len(plan.ownership.Records))
	for _, record := range plan.ownership.Records {
		if record.Kind == "volume" && !present[record.Name] {
			plan.changes = append(plan.changes,
				"remove orphan volume ownership "+record.ID+" ("+record.Name+")")
			plan.ownershipChanged = true
			continue
		}
		kept = append(kept, record)
	}
	plan.ownership.Records = kept
}

type expectedLease struct {
	key   string
	lease AddressLease
}

func reconcileLeases(networks []vnet.NetworkRecord, plan *repairPlan) {
	networkByID := make(map[string]vnet.NetworkRecord, len(networks))
	expected := make([]expectedLease, 0)
	expectedByKey := map[string]AddressLease{}
	sorted := append([]vnet.NetworkRecord(nil), networks...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name ||
			(sorted[i].Name == sorted[j].Name && sorted[i].ID < sorted[j].ID)
	})
	for _, network := range sorted {
		networkByID[network.ID] = network
		prefix, _ := netip.ParsePrefix(network.Subnet)
		memberships := append([]vnet.NetworkMembership(nil), network.Memberships...)
		sort.Slice(memberships, func(i, j int) bool { return memberships[i].ID < memberships[j].ID })
		for _, membership := range memberships {
			lease := AddressLease{
				NetworkID: network.ID, Address: membership.IPAddress, PrefixLen: prefix.Bits(),
				OwnerUID: membership.OwnerUID, ResourceKind: "membership",
				ResourceID: membership.ID, AllocatedAt: membership.CreatedAt.UTC(),
			}
			key := lease.NetworkID + "\x00" + lease.ResourceID
			expected = append(expected, expectedLease{key: key, lease: lease})
			expectedByKey[key] = lease
		}
	}
	ownershipByKey := map[string]OwnershipRecord{}
	for _, record := range plan.ownership.Records {
		ownershipByKey[record.Kind+"\x00"+record.ID] = record
	}
	kept := make([]AddressLease, 0, len(plan.leases.Addresses))
	usedAddresses := map[string]bool{}
	keptExpected := map[string]bool{}
	for _, lease := range plan.leases.Addresses {
		if lease.ResourceKind == "membership" {
			key := lease.NetworkID + "\x00" + lease.ResourceID
			want, ok := expectedByKey[key]
			if !ok {
				plan.changes = append(plan.changes,
					"remove orphan address lease "+lease.NetworkID+"/"+lease.Address)
				plan.leasesChanged = true
				continue
			}
			if lease.Address != want.Address || lease.PrefixLen != want.PrefixLen ||
				lease.OwnerUID != want.OwnerUID {
				plan.changes = append(plan.changes,
					"remove mismatched address lease "+lease.NetworkID+"/"+lease.Address)
				plan.leasesChanged = true
				continue
			}
			kept = append(kept, lease)
			usedAddresses[lease.NetworkID+"\x00"+lease.Address] = true
			keptExpected[key] = true
			continue
		}
		if _, ok := networkByID[lease.NetworkID]; !ok {
			plan.changes = append(plan.changes,
				"remove orphan address lease "+lease.NetworkID+"/"+lease.Address)
			plan.leasesChanged = true
			continue
		}
		record, ok := ownershipByKey[lease.ResourceKind+"\x00"+lease.ResourceID]
		if !ok {
			plan.changes = append(plan.changes,
				"remove orphan address lease "+lease.NetworkID+"/"+lease.Address)
			plan.leasesChanged = true
			continue
		}
		if record.OwnerUID != lease.OwnerUID {
			lease.OwnerUID = record.OwnerUID
			plan.changes = append(plan.changes,
				"update address lease owner "+lease.NetworkID+"/"+lease.Address)
			plan.leasesChanged = true
		}
		kept = append(kept, lease)
		usedAddresses[lease.NetworkID+"\x00"+lease.Address] = true
	}
	plan.leases.Addresses = kept
	for _, item := range expected {
		if keptExpected[item.key] {
			continue
		}
		addressKey := item.lease.NetworkID + "\x00" + item.lease.Address
		if usedAddresses[addressKey] {
			plan.warnings = append(plan.warnings,
				"address lease "+item.lease.NetworkID+"/"+item.lease.Address+" conflicts with an existing lease")
			continue
		}
		plan.leases.Addresses = append(plan.leases.Addresses, item.lease)
		usedAddresses[addressKey] = true
		plan.leasesChanged = true
		plan.changes = append(plan.changes,
			"add missing address lease "+item.lease.NetworkID+"/"+item.lease.Address)
	}
}
