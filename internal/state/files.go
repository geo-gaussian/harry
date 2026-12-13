package state

import (
	"fmt"
	"net"
	"regexp"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

var (
	jailIDPattern   = regexp.MustCompile(`^[0-9a-f]{10}$`)
	jailNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	portProtocols   = map[string]bool{"tcp": true, "udp": true}
	jailStates      = map[jail.State]bool{
		jail.StateCreating: true,
		jail.StateRunning:  true,
		jail.StateStopped:  true,
		jail.StateExited:   true,
		jail.StateError:    true,
		jail.StatePartial:  true,
	}
	runtimeModes = map[jail.RuntimeMode]bool{
		jail.RuntimeEntryPoint: true,
		jail.RuntimeRunControl: true,
	}
	networkModes = map[jail.NetworkMode]bool{
		jail.NetworkLoopbackAlias: true,
	}
)

// JailsFile is jails.json.
type JailsFile struct {
	SchemaVersion int         `json:"schema_version"`
	Jails         []jail.Jail `json:"jails"`
}

// ImagesFile is images.json.
type ImagesFile struct {
	SchemaVersion int          `json:"schema_version"`
	Images        []jail.Image `json:"images"`
}

// AddressAllocation records which jail owns a host address.
type AddressAllocation struct {
	Address     string    `json:"address"`
	JailID      string    `json:"jail_id"`
	AllocatedAt time.Time `json:"allocated_at"`
}

// PortAllocation records a host port mapping reserved for a jail.
type PortAllocation struct {
	HostIP      string    `json:"host_ip"`
	HostPort    int       `json:"host_port"`
	JailPort    int       `json:"jail_port"`
	Protocol    string    `json:"protocol"`
	JailID      string    `json:"jail_id"`
	AllocatedAt time.Time `json:"allocated_at"`
}

// PortsFile is ports.json, the single index of address and port allocations.
type PortsFile struct {
	SchemaVersion int                 `json:"schema_version"`
	Addresses     []AddressAllocation `json:"addresses"`
	Ports         []PortAllocation    `json:"ports"`
}

func checkSchema(version int, path string) error {
	switch {
	case version == SchemaVersion:
		return nil
	case version > SchemaVersion:
		return fmt.Errorf("%w: %s: schema version %d", ErrSchemaTooNew, path, version)
	default:
		return fmt.Errorf("%w: %s: schema version %d is not %d", ErrStateCorrupt, path, version, SchemaVersion)
	}
}

func corrupt(path string, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrStateCorrupt, path, fmt.Sprintf(format, args...))
}

// validate checks the schema version and the record invariants that must hold
// before a document is trusted.
func (f JailsFile) validate(path string) error {
	if err := checkSchema(f.SchemaVersion, path); err != nil {
		return err
	}

	ids := make(map[string]bool, len(f.Jails))
	names := make(map[string]bool, len(f.Jails))
	for _, record := range f.Jails {
		if !jailIDPattern.MatchString(record.ID) {
			return corrupt(path, "jail id %q is not ten lowercase hexadecimal characters", record.ID)
		}
		if !jailNamePattern.MatchString(record.Name) {
			return corrupt(path, "jail %q has an invalid name %q", record.ID, record.Name)
		}
		if ids[record.ID] {
			return corrupt(path, "jail id %q appears more than once", record.ID)
		}
		if names[record.Name] {
			return corrupt(path, "jail name %q appears more than once", record.Name)
		}
		if !jailStates[record.State] {
			return corrupt(path, "jail %q has an unknown state %q", record.ID, record.State)
		}
		if !runtimeModes[record.RuntimeMode] {
			return corrupt(path, "jail %q has an unknown runtime mode %q", record.ID, record.RuntimeMode)
		}
		if !networkModes[record.NetworkMode] {
			return corrupt(path, "jail %q has an unknown network mode %q", record.ID, record.NetworkMode)
		}
		ids[record.ID] = true
		names[record.Name] = true
	}
	return nil
}

// validate checks the schema version and image identity uniqueness.
func (f ImagesFile) validate(path string) error {
	if err := checkSchema(f.SchemaVersion, path); err != nil {
		return err
	}

	identities := make(map[string]bool, len(f.Images))
	for _, record := range f.Images {
		if record.Identity == "" {
			return corrupt(path, "image %q has no identity", record.Dataset)
		}
		if identities[record.Identity] {
			return corrupt(path, "image identity %q appears more than once", record.Identity)
		}
		identities[record.Identity] = true
	}
	return nil
}

// validate checks the schema version and the address and port allocation
// invariants that prevent reuse.
func (f PortsFile) validate(path string) error {
	if err := checkSchema(f.SchemaVersion, path); err != nil {
		return err
	}

	addresses := make(map[string]bool, len(f.Addresses))
	for _, allocation := range f.Addresses {
		if net.ParseIP(allocation.Address) == nil {
			return corrupt(path, "address %q is not a valid IP address", allocation.Address)
		}
		if allocation.JailID == "" {
			return corrupt(path, "address %q has no owning jail", allocation.Address)
		}
		if addresses[allocation.Address] {
			return corrupt(path, "address %q appears more than once", allocation.Address)
		}
		addresses[allocation.Address] = true
	}

	ports := make(map[string]bool, len(f.Ports))
	for _, allocation := range f.Ports {
		if ip := net.ParseIP(allocation.HostIP); ip == nil || ip.To4() == nil {
			return corrupt(path, "host address %q is not IPv4", allocation.HostIP)
		}
		if !portProtocols[allocation.Protocol] {
			return corrupt(path, "port allocation has an unknown protocol %q", allocation.Protocol)
		}
		if allocation.HostPort < 1 || allocation.HostPort > 65535 {
			return corrupt(path, "host port %d is outside 1..65535", allocation.HostPort)
		}
		if allocation.JailPort < 1 || allocation.JailPort > 65535 {
			return corrupt(path, "jail port %d is outside 1..65535", allocation.JailPort)
		}
		if allocation.JailID == "" {
			return corrupt(path, "port %d has no owning jail", allocation.HostPort)
		}
		key := fmt.Sprintf("%s/%d/%s", allocation.HostIP, allocation.HostPort, allocation.Protocol)
		if ports[key] {
			return corrupt(path, "host port %s appears more than once", key)
		}
		ports[key] = true
	}
	return nil
}
