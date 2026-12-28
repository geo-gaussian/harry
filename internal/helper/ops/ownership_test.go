package ops

import (
	"errors"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func validPortLease() helper.PortLease {
	return helper.PortLease{
		HostIP: "192.0.2.10", HostPort: 8080, Protocol: "tcp",
		JailIP: "10.0.0.2", JailPort: 80, OwnerUID: 1000, JailID: "abcdef0123",
		AllocatedAt: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
	}
}

func errorDetailCode(t *testing.T, err error) protocol.ErrorCode {
	t.Helper()
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		t.Fatalf("error = %v, want protocol ErrorDetail", err)
	}
	return detail.Code
}

func TestOwnershipHelpers(t *testing.T) {
	framework, _, _ := testFramework(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	framework.now = func() time.Time { return now }
	if err := AuthorizeOwner(helper.PeerIdentity{UID: 1000}, validRecord()); err != nil {
		t.Fatalf("AuthorizeOwner(owner) = %v", err)
	}
	if err := AuthorizeOwner(helper.PeerIdentity{UID: 1001}, validRecord()); errorDetailCode(
		t, err,
	) != protocol.CodeNotOwner {
		t.Fatalf("AuthorizeOwner(foreign) = %v", err)
	}
	record, err := framework.NewOwnership(helper.PeerIdentity{UID: 1000}, "jail", "", "demo", "", "active")
	if err != nil || len(record.ID) != 10 || record.OwnerUID != 1000 || record.CreatedAt != now {
		t.Fatalf("NewOwnership(generated) = %+v, %v", record, err)
	}
	record, err = framework.NewOwnership(helper.PeerIdentity{UID: 1000}, "jail", "abcdef0123", "demo", "", "active")
	if err != nil || record.ID != "abcdef0123" {
		t.Fatalf("NewOwnership(explicit) = %+v, %v", record, err)
	}
	framework.newID = func() (string, error) { return "", errors.New("id") }
	if _, err := framework.NewOwnership(helper.PeerIdentity{}, "jail", "", "demo", "", "active"); err == nil {
		t.Fatal("NewOwnership ignored ID failure")
	}
	framework.newID = generateID
	if _, err := framework.NewOwnership(
		helper.PeerIdentity{}, "bad", "abcdef0123", "demo", "", "active",
	); errorDetailCode(t, err) != protocol.CodeInvalidArgument {
		t.Fatalf("NewOwnership(invalid) = %v", err)
	}

	file := helper.OwnershipFile{SchemaVersion: helper.HelperStateVersion}
	if _, found := FindOwnership(file, "jail", "abcdef0123"); found {
		t.Fatal("FindOwnership found missing record")
	}
	if err := AddOwnership(nil, record); err == nil {
		t.Fatal("AddOwnership accepted nil file")
	}
	invalidFile := helper.OwnershipFile{}
	if err := AddOwnership(&invalidFile, record); err == nil {
		t.Fatal("AddOwnership accepted invalid schema")
	}
	if err := AddOwnership(&file, helper.OwnershipRecord{}); errorDetailCode(t, err) != protocol.CodeInvalidArgument {
		t.Fatalf("AddOwnership(invalid) = %v", err)
	}
	if err := AddOwnership(&file, record); err != nil {
		t.Fatalf("AddOwnership(valid) = %v", err)
	}
	if found, ok := FindOwnership(file, "jail", "abcdef0123"); !ok || found.Name != "demo" {
		t.Fatalf("FindOwnership() = %+v, %v", found, ok)
	}
	if err := AddOwnership(&file, record); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("AddOwnership(duplicate id) = %v", err)
	}
	sameName := record
	sameName.ID = "0123456789"
	if err := AddOwnership(&file, sameName); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("AddOwnership(duplicate name) = %v", err)
	}
	otherKind := record
	otherKind.Kind, otherKind.Name, otherKind.ID = "volume", "vol", "0123456789"
	if err := AddOwnership(&file, otherKind); err != nil {
		t.Fatalf("AddOwnership(other kind) = %v", err)
	}
	if err := RemoveOwnership(nil, helper.PeerIdentity{UID: 1000}, "jail", "abcdef0123"); err == nil {
		t.Fatal("RemoveOwnership accepted nil file")
	}
	if err := RemoveOwnership(&invalidFile, helper.PeerIdentity{UID: 1000}, "jail", "abcdef0123"); err == nil {
		t.Fatal("RemoveOwnership accepted invalid file")
	}
	if err := RemoveOwnership(&file, helper.PeerIdentity{UID: 1000}, "jail", "ffffffffff"); errorDetailCode(
		t, err,
	) != protocol.CodeNotFound {
		t.Fatalf("RemoveOwnership(missing) = %v", err)
	}
	if err := RemoveOwnership(&file, helper.PeerIdentity{UID: 1001}, "jail", "abcdef0123"); errorDetailCode(
		t, err,
	) != protocol.CodeNotOwner {
		t.Fatalf("RemoveOwnership(foreign) = %v", err)
	}
	if err := RemoveOwnership(
		&file, helper.PeerIdentity{UID: 1000}, "jail", "abcdef0123",
	); err != nil || len(file.Records) != 1 {
		t.Fatalf("RemoveOwnership(success) = %v records=%d", err, len(file.Records))
	}
}

func TestAddressLeaseHelpers(t *testing.T) {
	lease := validAddressLease()
	file := helper.LeasesFile{SchemaVersion: helper.HelperStateVersion}
	invalidFile := helper.LeasesFile{}
	if err := AddAddressLease(nil, lease); err == nil {
		t.Fatal("AddAddressLease accepted nil file")
	}
	if err := AddAddressLease(&invalidFile, lease); err == nil {
		t.Fatal("AddAddressLease accepted invalid file")
	}
	if err := AddAddressLease(&file, helper.AddressLease{}); errorDetailCode(t, err) != protocol.CodeInvalidArgument {
		t.Fatalf("AddAddressLease(invalid) = %v", err)
	}
	if err := AddAddressLease(&file, lease); err != nil {
		t.Fatalf("AddAddressLease(valid) = %v", err)
	}
	if err := AddAddressLease(&file, lease); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("AddAddressLease(duplicate) = %v", err)
	}
	second := lease
	second.Address = "10.0.0.3"
	if err := AddAddressLease(&file, second); err != nil {
		t.Fatalf("AddAddressLease(second) = %v", err)
	}
	if err := ReleaseAddressLease(
		nil, helper.PeerIdentity{UID: 1000}, lease.NetworkID, lease.Address, "jail", "jail-1",
	); err == nil {
		t.Fatal("ReleaseAddressLease accepted nil file")
	}
	if err := ReleaseAddressLease(
		&invalidFile, helper.PeerIdentity{UID: 1000}, lease.NetworkID, lease.Address, "jail", "jail-1",
	); err == nil {
		t.Fatal("ReleaseAddressLease accepted invalid file")
	}
	if err := ReleaseAddressLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.NetworkID, "10.0.0.9", "jail", "jail-1",
	); errorDetailCode(t, err) != protocol.CodeNotFound {
		t.Fatalf("ReleaseAddressLease(missing) = %v", err)
	}
	if err := ReleaseAddressLease(
		&file, helper.PeerIdentity{UID: 1001}, lease.NetworkID, lease.Address, "jail", "jail-1",
	); errorDetailCode(t, err) != protocol.CodeNotOwner {
		t.Fatalf("ReleaseAddressLease(foreign) = %v", err)
	}
	if err := ReleaseAddressLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.NetworkID, lease.Address, "jail", "wrong",
	); errorDetailCode(t, err) != protocol.CodeNotFound {
		t.Fatalf("ReleaseAddressLease(wrong resource) = %v", err)
	}
	if err := ReleaseAddressLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.NetworkID, lease.Address, "jail", "jail-1",
	); err != nil || len(file.Addresses) != 1 {
		t.Fatalf("ReleaseAddressLease(success) = %v addresses=%d", err, len(file.Addresses))
	}
}

func TestPortLeaseHelpers(t *testing.T) {
	lease := validPortLease()
	file := helper.LeasesFile{SchemaVersion: helper.HelperStateVersion}
	invalidFile := helper.LeasesFile{}
	if err := AddPortLease(nil, lease); err == nil {
		t.Fatal("AddPortLease accepted nil file")
	}
	if err := AddPortLease(&invalidFile, lease); err == nil {
		t.Fatal("AddPortLease accepted invalid file")
	}
	if err := AddPortLease(&file, helper.PortLease{}); errorDetailCode(t, err) != protocol.CodeInvalidArgument {
		t.Fatalf("AddPortLease(invalid) = %v", err)
	}
	if err := AddPortLease(&file, lease); err != nil {
		t.Fatalf("AddPortLease(valid) = %v", err)
	}
	if err := AddPortLease(&file, lease); errorDetailCode(t, err) != protocol.CodeConflict {
		t.Fatalf("AddPortLease(duplicate) = %v", err)
	}
	second := lease
	second.HostPort = 8081
	if err := AddPortLease(&file, second); err != nil {
		t.Fatalf("AddPortLease(second) = %v", err)
	}
	if err := ReleasePortLease(
		nil, helper.PeerIdentity{UID: 1000}, lease.HostIP, lease.HostPort, lease.Protocol, lease.JailID,
	); err == nil {
		t.Fatal("ReleasePortLease accepted nil file")
	}
	if err := ReleasePortLease(
		&invalidFile, helper.PeerIdentity{UID: 1000}, lease.HostIP, lease.HostPort, lease.Protocol, lease.JailID,
	); err == nil {
		t.Fatal("ReleasePortLease accepted invalid file")
	}
	if err := ReleasePortLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.HostIP, 9999, lease.Protocol, lease.JailID,
	); errorDetailCode(t, err) != protocol.CodeNotFound {
		t.Fatalf("ReleasePortLease(missing) = %v", err)
	}
	if err := ReleasePortLease(
		&file, helper.PeerIdentity{UID: 1001}, lease.HostIP, lease.HostPort, lease.Protocol, lease.JailID,
	); errorDetailCode(t, err) != protocol.CodeNotOwner {
		t.Fatalf("ReleasePortLease(foreign) = %v", err)
	}
	if err := ReleasePortLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.HostIP, lease.HostPort, lease.Protocol, "0123456789",
	); errorDetailCode(t, err) != protocol.CodeNotFound {
		t.Fatalf("ReleasePortLease(wrong jail) = %v", err)
	}
	if err := ReleasePortLease(
		&file, helper.PeerIdentity{UID: 1000}, lease.HostIP, lease.HostPort, lease.Protocol, lease.JailID,
	); err != nil || len(file.Ports) != 1 {
		t.Fatalf("ReleasePortLease(success) = %v ports=%d", err, len(file.Ports))
	}
}
