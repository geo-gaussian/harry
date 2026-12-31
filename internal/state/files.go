package state

import (
	"fmt"
	"net"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

var (
	jailIDPattern   = regexp.MustCompile(`^[0-9a-f]{10}$`)
	jailNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	portProtocols   = map[string]bool{"tcp": true, "udp": true}
	jailStates      = map[jail.State]bool{
		jail.StateCreating: true,
		jail.StateRunning:  true,
		jail.StateStopped:  true,
		jail.StatePaused:   true,
		jail.StateExited:   true,
		jail.StateError:    true,
		jail.StatePartial:  true,
	}
	runtimeModes = map[jail.RuntimeMode]bool{
		jail.RuntimeEntryPoint: true,
		jail.RuntimeRunControl: true,
	}
	networkModes = map[jail.NetworkMode]bool{
		jail.NetworkModeVNET:      true,
		jail.NetworkLoopbackAlias: true,
	}
	restartPolicies = map[jail.RestartPolicy]bool{
		jail.RestartNo:            true,
		jail.RestartAlways:        true,
		jail.RestartOnFailure:     true,
		jail.RestartUnlessStopped: true,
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
	Layers        []jail.Layer `json:"layers,omitempty"`
}

// VolumesFile is volumes.json.
type VolumesFile struct {
	SchemaVersion int           `json:"schema_version"`
	Volumes       []jail.Volume `json:"volumes"`
}

// BuildsFile is builds.json.
type BuildsFile struct {
	SchemaVersion int                `json:"schema_version"`
	Builds        []jail.BuildRecord `json:"builds"`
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

func checkJailsSchema(version int, path string) error {
	switch {
	case version >= SchemaVersion && version <= JailsSchemaVersion:
		return nil
	case version > JailsSchemaVersion:
		return fmt.Errorf("%w: %s: schema version %d", ErrSchemaTooNew, path, version)
	default:
		return corrupt(path, "schema version %d is not between %d and %d",
			version, SchemaVersion, JailsSchemaVersion)
	}
}

func (f JailsFile) migrateLegacy() JailsFile {
	if f.SchemaVersion == JailsSchemaVersion {
		return f
	}
	out := f
	out.SchemaVersion = JailsSchemaVersion
	if f.SchemaVersion != SchemaVersion && f.SchemaVersion != 2 {
		return out
	}
	out.Jails = append([]jail.Jail(nil), f.Jails...)
	for index := range out.Jails {
		out.Jails[index].Capabilities = nil
	}
	if f.SchemaVersion != SchemaVersion {
		return out
	}
	for index := range out.Jails {
		record := &out.Jails[index]
		if record.RestartPolicy == "" {
			record.RestartPolicy = jail.RestartNo
		}
		if len(record.Mounts) == 0 {
			continue
		}
		mounts := append([]jail.Mount(nil), record.Mounts...)
		for mountIndex := range mounts {
			mount := &mounts[mountIndex]
			switch mount.Type {
			case "":
				if mount.VolumeName != "" {
					mount.Type = jail.MountTypeVolume
				} else {
					mount.Type = jail.MountTypeBind
				}
			case "nullfs":
				mount.Type = jail.MountTypeBind
			case "zfs":
				mount.Type = jail.MountTypeVolume
			}
			if mount.Origin == "" {
				mount.Origin = jail.MountOriginExplicit
			}
		}
		record.Mounts = mounts
	}
	return out
}

func (f JailsFile) validate(path string) error {
	if err := checkJailsSchema(f.SchemaVersion, path); err != nil {
		return err
	}
	return f.migrateLegacy().validateV3(path)
}

func (f JailsFile) validateV3(path string) error {
	ids := make(map[string]bool, len(f.Jails))
	names := make(map[string]bool, len(f.Jails))
	endpoints := newEndpointIndex()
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
		if err := validateJailNetworks(path, record, endpoints); err != nil {
			return err
		}
		if err := jail.ValidateCapabilities(record.Capabilities); err != nil {
			return corrupt(path, "jail %q capabilities are invalid: %v", record.ID, err)
		}
		if !restartPolicies[record.RestartPolicy] {
			return corrupt(path, "jail %q has an unknown restart policy %q", record.ID, record.RestartPolicy)
		}
		if record.StopTimeout < 0 {
			return corrupt(path, "jail %q has a negative stop timeout", record.ID)
		}
		if !validJailLogPath(record.ID, record.LogPath) {
			return corrupt(path, "jail %q has an invalid log path %q", record.ID, record.LogPath)
		}
		if record.StopSignal != "" {
			normalized, err := jail.NormalizeSignal(record.StopSignal)
			if err != nil || normalized != record.StopSignal {
				return corrupt(path, "jail %q has an invalid or non-canonical stop signal %q", record.ID, record.StopSignal)
			}
		}
		if err := validateJailMounts(path, record); err != nil {
			return err
		}
		if err := validateResourceConfig(path, record.ID, "resources", record.Resources); err != nil {
			return err
		}
		if err := validateResourceConfig(path, record.ID, "applied_resources", record.AppliedResources); err != nil {
			return err
		}
		ids[record.ID] = true
		names[record.Name] = true
	}
	return nil
}

func validateJailMounts(filePath string, record jail.Jail) error {
	destinations := make(map[string]bool, len(record.Mounts))
	for _, mount := range record.Mounts {
		destination := mount.Destination
		if destination == "" || destination == "/" || !path.IsAbs(destination) ||
			path.Clean(destination) != destination || hasControl(destination) {
			return corrupt(
				filePath,
				"jail %q mount destination %q must be a normalized absolute non-root path",
				record.ID,
				destination,
			)
		}
		if destinations[destination] {
			return corrupt(filePath, "jail %q mount destination %q appears more than once", record.ID, destination)
		}
		destinations[destination] = true
		switch mount.Type {
		case jail.MountTypeVolume:
			if strings.TrimSpace(mount.VolumeName) == "" || strings.TrimSpace(mount.VolumeName) != mount.VolumeName ||
				hasControl(mount.VolumeName) {
				return corrupt(filePath, "jail %q volume mount %q requires a volume name", record.ID, destination)
			}
			if mount.Origin == jail.MountOriginImageVolume && !mount.Anonymous {
				return corrupt(filePath, "jail %q image-volume mount %q must be anonymous", record.ID, destination)
			}
			if mount.Source != "" && hasControl(mount.Source) {
				return corrupt(filePath, "jail %q mount %q has an invalid source", record.ID, destination)
			}
		case jail.MountTypeBind:
			if mount.VolumeName != "" || mount.Anonymous {
				return corrupt(filePath, "jail %q bind mount %q cannot reference a volume", record.ID, destination)
			}
			if mount.Source == "" || mount.Source == "/" || !path.IsAbs(mount.Source) ||
				path.Clean(mount.Source) != mount.Source || hasControl(mount.Source) {
				return corrupt(
					filePath,
					"jail %q bind mount %q requires a normalized absolute host source",
					record.ID,
					destination,
				)
			}
			if mount.Origin == jail.MountOriginImageVolume {
				return corrupt(filePath, "jail %q bind mount %q cannot have image-volume origin", record.ID, destination)
			}
		default:
			return corrupt(filePath, "jail %q mount %q has unknown type %q", record.ID, destination, mount.Type)
		}
		switch mount.Origin {
		case jail.MountOriginExplicit, jail.MountOriginVolumesFrom, jail.MountOriginImageVolume:
		default:
			return corrupt(filePath, "jail %q mount %q has unknown origin %q", record.ID, destination, mount.Origin)
		}
	}
	return nil
}

func validateResourceConfig(filePath, jailID, field string, config jail.ResourceConfig) error {
	if config.PidsLimit < 0 {
		return corrupt(filePath, "jail %q %s pids_limit cannot be negative", jailID, field)
	}
	values := []struct {
		name  string
		value string
	}{
		{"cpus", config.CPUs},
		{"cpuset_cpus", config.CPUSetCPUs},
		{"memory", config.Memory},
		{"memory_swap", config.MemorySwap},
	}
	for _, entry := range values {
		if entry.value == "" {
			continue
		}
		if hasControl(entry.value) || strings.TrimSpace(entry.value) != entry.value {
			return corrupt(filePath, "jail %q %s %s has invalid characters", jailID, field, entry.name)
		}
		if entry.name != "cpuset_cpus" && (strings.HasPrefix(entry.value, "-") || strings.HasPrefix(entry.value, "+")) {
			return corrupt(filePath, "jail %q %s %s must be positive", jailID, field, entry.name)
		}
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
