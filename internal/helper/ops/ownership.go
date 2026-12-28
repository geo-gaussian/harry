package ops

import (
	"errors"
	"strconv"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func authorizeOwnerUID(peer helper.PeerIdentity, ownerUID uint32) error {
	if peer.UID != ownerUID {
		return protocol.ErrorDetail{Code: protocol.CodeNotOwner, Message: "resource is owned by another operator"}
	}
	return nil
}

// AuthorizeOwner permits access only by the recorded owner UID.
func AuthorizeOwner(peer helper.PeerIdentity, record helper.OwnershipRecord) error {
	return authorizeOwnerUID(peer, record.OwnerUID)
}

// NewOwnership creates a validated ownership record for peer.
func (f *Framework) NewOwnership(
	peer helper.PeerIdentity, kind, id, name, parentID, state string,
) (helper.OwnershipRecord, error) {
	if id == "" {
		generated, err := f.newID()
		if err != nil {
			return helper.OwnershipRecord{}, err
		}
		id = generated
	}
	now := f.now()
	record := helper.OwnershipRecord{
		ID: id, Kind: kind, Name: name, OwnerUID: peer.UID, ParentID: parentID,
		State: state, CreatedAt: now, UpdatedAt: now,
	}
	if err := record.Validate(); err != nil {
		return helper.OwnershipRecord{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "ownership record is invalid",
		}
	}
	return record, nil
}

// FindOwnership returns the record matching kind and id.
func FindOwnership(file helper.OwnershipFile, kind, id string) (helper.OwnershipRecord, bool) {
	for _, record := range file.Records {
		if record.Kind == kind && record.ID == id {
			return record, true
		}
	}
	return helper.OwnershipRecord{}, false
}

// AddOwnership validates and appends a unique ownership record.
func AddOwnership(file *helper.OwnershipFile, record helper.OwnershipRecord) error {
	if file == nil {
		return errors.New("ownership file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	if err := record.Validate(); err != nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "ownership record is invalid"}
	}
	for _, existing := range file.Records {
		if existing.Kind == record.Kind && (existing.ID == record.ID || existing.Name == record.Name) {
			return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "ownership record already exists"}
		}
	}
	file.Records = append(file.Records, record)
	return file.Validate()
}

// RemoveOwnership deletes a record after owner authorisation.
func RemoveOwnership(file *helper.OwnershipFile, peer helper.PeerIdentity, kind, id string) error {
	if file == nil {
		return errors.New("ownership file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	for index, record := range file.Records {
		if record.Kind != kind || record.ID != id {
			continue
		}
		if err := authorizeOwnerUID(peer, record.OwnerUID); err != nil {
			return err
		}
		file.Records = append(file.Records[:index], file.Records[index+1:]...)
		return file.Validate()
	}
	return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "ownership record not found"}
}

func addressLeaseKey(networkID, address string) string {
	return networkID + "\x00" + address
}

func portLeaseKey(hostIP string, hostPort int, protocolName string) string {
	return hostIP + "\x00" + strconv.Itoa(hostPort) + "\x00" + protocolName
}

// AddAddressLease validates and adds a unique address lease.
func AddAddressLease(file *helper.LeasesFile, lease helper.AddressLease) error {
	if file == nil {
		return errors.New("lease file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	if err := lease.Validate(); err != nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "address lease is invalid"}
	}
	key := addressLeaseKey(lease.NetworkID, lease.Address)
	for _, existing := range file.Addresses {
		if addressLeaseKey(existing.NetworkID, existing.Address) == key {
			return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "address lease already exists"}
		}
	}
	file.Addresses = append(file.Addresses, lease)
	return file.Validate()
}

// ReleaseAddressLease removes an address lease after owner and resource checks.
func ReleaseAddressLease(
	file *helper.LeasesFile, peer helper.PeerIdentity, networkID, address, resourceKind, resourceID string,
) error {
	if file == nil {
		return errors.New("lease file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	key := addressLeaseKey(networkID, address)
	for index, lease := range file.Addresses {
		if addressLeaseKey(lease.NetworkID, lease.Address) != key {
			continue
		}
		if err := authorizeOwnerUID(peer, lease.OwnerUID); err != nil {
			return err
		}
		if lease.ResourceKind != resourceKind || lease.ResourceID != resourceID {
			return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "address lease does not match resource"}
		}
		file.Addresses = append(file.Addresses[:index], file.Addresses[index+1:]...)
		return file.Validate()
	}
	return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "address lease not found"}
}

// AddPortLease validates and adds a unique port lease.
func AddPortLease(file *helper.LeasesFile, lease helper.PortLease) error {
	if file == nil {
		return errors.New("lease file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	if err := lease.Validate(); err != nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "port lease is invalid"}
	}
	key := portLeaseKey(lease.HostIP, lease.HostPort, lease.Protocol)
	for _, existing := range file.Ports {
		if portLeaseKey(existing.HostIP, existing.HostPort, existing.Protocol) == key {
			return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "port lease already exists"}
		}
	}
	file.Ports = append(file.Ports, lease)
	return file.Validate()
}

// ReleasePortLease removes a port lease after owner and jail checks.
func ReleasePortLease(
	file *helper.LeasesFile, peer helper.PeerIdentity, hostIP string, hostPort int, protocolName, jailID string,
) error {
	if file == nil {
		return errors.New("lease file is not configured")
	}
	if err := file.Validate(); err != nil {
		return err
	}
	key := portLeaseKey(hostIP, hostPort, protocolName)
	for index, lease := range file.Ports {
		if portLeaseKey(lease.HostIP, lease.HostPort, lease.Protocol) != key {
			continue
		}
		if err := authorizeOwnerUID(peer, lease.OwnerUID); err != nil {
			return err
		}
		if lease.JailID != jailID {
			return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "port lease does not match jail"}
		}
		file.Ports = append(file.Ports[:index], file.Ports[index+1:]...)
		return file.Validate()
	}
	return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "port lease not found"}
}
