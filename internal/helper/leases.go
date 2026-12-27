package helper

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"strconv"
	"time"
)

type AddressLease struct {
	NetworkID    string    `json:"network_id"`
	Address      string    `json:"address"`
	PrefixLen    int       `json:"prefix_len"`
	OwnerUID     uint32    `json:"owner_uid"`
	ResourceKind string    `json:"resource_kind"`
	ResourceID   string    `json:"resource_id"`
	AllocatedAt  time.Time `json:"allocated_at"`
}
type PortLease struct {
	HostIP      string    `json:"host_ip"`
	HostPort    int       `json:"host_port"`
	Protocol    string    `json:"protocol"`
	JailIP      string    `json:"jail_ip"`
	JailPort    int       `json:"jail_port"`
	OwnerUID    uint32    `json:"owner_uid"`
	JailID      string    `json:"jail_id"`
	AllocatedAt time.Time `json:"allocated_at"`
}
type LeasesFile struct {
	SchemaVersion int            `json:"schema_version"`
	Addresses     []AddressLease `json:"addresses"`
	Ports         []PortLease    `json:"ports"`
}

func validIPv4(value string) bool {
	addr, err := netip.ParseAddr(value)
	return err == nil && addr.Is4()
}
func (lease AddressLease) Validate() error {
	if !stateIDPattern.MatchString(lease.NetworkID) || !validToken(lease.ResourceKind, 64) ||
		!validToken(lease.ResourceID, 256) || !validTimestamp(lease.AllocatedAt) ||
		lease.PrefixLen < 1 || lease.PrefixLen > 32 || !validIPv4(lease.Address) {
		return fmt.Errorf("%w: invalid address lease", ErrStateInvalid)
	}
	return nil
}
func validPort(port int) bool { return port >= 1 && port <= 65535 }
func (lease PortLease) Validate() error {
	if !validIPv4(lease.HostIP) || !validIPv4(lease.JailIP) ||
		!validPort(lease.HostPort) || !validPort(lease.JailPort) ||
		(lease.Protocol != "tcp" && lease.Protocol != "udp") {
		return fmt.Errorf("%w: invalid port lease endpoint", ErrStateInvalid)
	}
	if !stateIDPattern.MatchString(lease.JailID) || !validTimestamp(lease.AllocatedAt) {
		return fmt.Errorf("%w: invalid port lease jail or time", ErrStateInvalid)
	}
	return nil
}
func (file LeasesFile) Validate() error {
	if file.SchemaVersion != HelperStateVersion {
		return fmt.Errorf("%w: unsupported leases schema version %d", ErrStateInvalid, file.SchemaVersion)
	}
	addresses := make(map[string]bool, len(file.Addresses))
	for _, lease := range file.Addresses {
		if err := lease.Validate(); err != nil {
			return err
		}
		key := lease.NetworkID + "\x00" + lease.Address
		if addresses[key] {
			return fmt.Errorf("%w: duplicate address lease", ErrStateInvalid)
		}
		addresses[key] = true
	}
	ports := make(map[string]bool, len(file.Ports))
	for _, lease := range file.Ports {
		if err := lease.Validate(); err != nil {
			return err
		}
		key := lease.HostIP + "\x00" + strconv.Itoa(lease.HostPort) + "\x00" + lease.Protocol
		if ports[key] {
			return fmt.Errorf("%w: duplicate port lease", ErrStateInvalid)
		}
		ports[key] = true
	}
	return nil
}
func (s *HelperState) LoadLeases() (LeasesFile, error) {
	return loadStateDocument(s, LeasesFileName, LeasesFile{SchemaVersion: HelperStateVersion}, LeasesFile.Validate)
}
func (s *HelperState) SaveLeases(file LeasesFile) error {
	file.SchemaVersion = HelperStateVersion
	if err := file.Validate(); err != nil {
		return err
	}
	return writeStateJSON(filepath.Join(s.dir, LeasesFileName), file)
}
