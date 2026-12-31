package helper

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// OwnershipTransfer requests an explicit root ownership change for one resource.
type OwnershipTransfer struct {
	Kind     string
	ID       string
	OwnerUID uint32
}

// ParseOwnershipTransfer parses KIND:ID=UID, preserving colons in image IDs.
func ParseOwnershipTransfer(value string) (OwnershipTransfer, error) {
	equals := strings.LastIndexByte(value, '=')
	if equals <= 0 || equals == len(value)-1 {
		return OwnershipTransfer{}, fmt.Errorf("%w: transfer %q must be KIND:ID=UID",
			ErrRepairInvalidTransfer, value)
	}
	ref := value[:equals]
	kind, id, found := strings.Cut(ref, ":")
	if !found || !ownershipKinds[kind] || !validOwnershipID(kind, id) ||
		strings.TrimSpace(ref) != ref || strings.TrimSpace(id) != id {
		return OwnershipTransfer{}, fmt.Errorf("%w: transfer reference %q is invalid",
			ErrRepairInvalidTransfer, ref)
	}
	uidText := value[equals+1:]
	for _, char := range uidText {
		if char < '0' || char > '9' {
			return OwnershipTransfer{}, fmt.Errorf("%w: transfer owner %q is not a UID",
				ErrRepairInvalidTransfer, uidText)
		}
	}
	uid, err := strconv.ParseUint(uidText, 10, 32)
	if err != nil {
		return OwnershipTransfer{}, fmt.Errorf("%w: transfer owner %q is invalid",
			ErrRepairInvalidTransfer, uidText)
	}
	return OwnershipTransfer{Kind: kind, ID: id, OwnerUID: uint32(uid)}, nil
}

func planTransfers(plan *repairPlan, transfers []OwnershipTransfer) error {
	seen := make(map[string]bool, len(transfers))
	for _, transfer := range transfers {
		key := transfer.Kind + "\x00" + transfer.ID
		if seen[key] {
			return fmt.Errorf("%w: duplicate transfer for %s %s",
				ErrRepairInvalidTransfer, transfer.Kind, transfer.ID)
		}
		seen[key] = true
		index := -1
		for candidate := range plan.ownership.Records {
			record := &plan.ownership.Records[candidate]
			if record.Kind == transfer.Kind && record.ID == transfer.ID {
				index = candidate
				break
			}
		}
		if index < 0 {
			return fmt.Errorf("%w: %s %s is not owned",
				ErrRepairInvalidTransfer, transfer.Kind, transfer.ID)
		}
		record := &plan.ownership.Records[index]
		if record.OwnerUID == transfer.OwnerUID {
			continue
		}
		previous := record.OwnerUID
		record.OwnerUID = transfer.OwnerUID
		record.UpdatedAt = time.Now().UTC()
		plan.ownershipChanged = true
		if applyTransferToNetworks(plan, transfer) {
			plan.networksChanged = true
		}
		if applyTransferToLeases(plan, transfer) {
			plan.leasesChanged = true
		}
		plan.changes = append(plan.changes, fmt.Sprintf(
			"transfer %s ownership %s (%s) from %d to %d",
			transfer.Kind, transfer.ID, record.Name, previous, transfer.OwnerUID))
		plan.audit = append(plan.audit, AuditRecord{
			RequestID: "helper-repair", Operation: "helper.repair",
			Outcome: AuditOutcomeSuccess, ResourceID: record.ID,
			Detail: fmt.Sprintf("transfer %s ownership from %d to %d",
				transfer.Kind, previous, transfer.OwnerUID),
		})
	}
	return nil
}

func applyTransferToNetworks(plan *repairPlan, transfer OwnershipTransfer) bool {
	changed := false
	for index := range plan.networks.Networks {
		network := &plan.networks.Networks[index]
		if transfer.Kind == "network" && network.ID == transfer.ID &&
			network.OwnerUID != transfer.OwnerUID {
			network.OwnerUID = transfer.OwnerUID
			changed = true
		}
		if transfer.Kind != "membership" {
			continue
		}
		for member := range network.Memberships {
			membership := &network.Memberships[member]
			if membership.ID == transfer.ID && membership.OwnerUID != transfer.OwnerUID {
				membership.OwnerUID = transfer.OwnerUID
				changed = true
			}
		}
	}
	return changed
}

func applyTransferToLeases(plan *repairPlan, transfer OwnershipTransfer) bool {
	changed := false
	for index := range plan.leases.Addresses {
		lease := &plan.leases.Addresses[index]
		if lease.ResourceKind == transfer.Kind && lease.ResourceID == transfer.ID &&
			lease.OwnerUID != transfer.OwnerUID {
			lease.OwnerUID = transfer.OwnerUID
			changed = true
		}
	}
	return changed
}
