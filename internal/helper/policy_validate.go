package helper

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

type policyFile struct {
	Version int         `yaml:"version"`
	Socket  socketFile  `yaml:"socket"`
	State   stateFile   `yaml:"state"`
	Policy  accessFile  `yaml:"policy"`
	Managed managedFile `yaml:"managed"`
	Limits  limitsFile  `yaml:"limits"`
}

type socketFile struct {
	Path  string `yaml:"path"`
	Group string `yaml:"group"`
	Mode  string `yaml:"mode"`
}

type stateFile struct {
	Dir           string `yaml:"dir"`
	AuditLog      string `yaml:"audit_log"`
	MaxAuditBytes int64  `yaml:"max_audit_bytes"`
}

type accessFile struct {
	AllowedUsers        []string `yaml:"allowed_users"`
	AllowedGroups       []string `yaml:"allowed_groups"`
	AllowedCapabilities []string `yaml:"allowed_capabilities"`
}

type managedFile struct {
	Datasets            []string `yaml:"datasets"`
	HostFiles           []string `yaml:"host_files"`
	RuntimeDirs         []string `yaml:"runtime_dirs"`
	NetworkCIDRs        []string `yaml:"network_cidrs"`
	PublishedInterfaces []string `yaml:"published_interfaces"`
}

type limitsFile struct {
	MaxConnections    int    `yaml:"max_connections"`
	MaxControlBytes   int    `yaml:"max_control_bytes"`
	MaxStreamBytes    int    `yaml:"max_stream_bytes"`
	UnaryTimeout      string `yaml:"unary_timeout"`
	StreamIdleTimeout string `yaml:"stream_idle_timeout"`
}

func defaultPolicyFile() policyFile {
	return policyFile{
		Socket: socketFile{Path: DefaultSocketPath, Group: DefaultSocketGroup, Mode: DefaultSocketMode},
		State:  stateFile{Dir: DefaultStateDir, MaxAuditBytes: DefaultMaxAuditBytes},
		Policy: accessFile{
			AllowedUsers: []string{}, AllowedGroups: []string{DefaultSocketGroup},
			AllowedCapabilities: []string{"sysvshm", "sysvsem", "sysvmsg"},
		},
		Managed: managedFile{
			Datasets:            []string{"zroot/harry"},
			HostFiles:           []string{"/etc/pf.conf", "/etc/devfs.rules", "/etc/rc.conf.d/netif"},
			RuntimeDirs:         []string{"/var/run/harry", "/var/run/harry/jails"},
			NetworkCIDRs:        []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"},
			PublishedInterfaces: []string{"em0"},
		},
		Limits: limitsFile{
			MaxConnections: DefaultMaxConnections, MaxControlBytes: DefaultMaxControlBytes,
			MaxStreamBytes: DefaultMaxStreamBytes, UnaryTimeout: DefaultUnaryTimeout,
			StreamIdleTimeout: DefaultStreamIdleTimeout,
		},
	}
}

var (
	datasetPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]*$`)
	interfacePattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	loopbackPrefix    = netip.MustParsePrefix("127.0.0.0/8")
	linkLocalPrefix   = netip.MustParsePrefix("169.254.0.0/16")
	multicastPrefix   = netip.MustParsePrefix("224.0.0.0/4")
	unspecifiedPrefix = netip.MustParsePrefix("0.0.0.0/8")
)

func parsePolicy(data []byte, lookupUser, lookupGroup func(string) (uint32, error)) (*Policy, error) {
	raw := defaultPolicyFile()
	if err := decodePolicy(data, &raw); err != nil {
		return nil, err
	}
	if raw.Version != PolicyVersion {
		return nil, fmt.Errorf("unsupported policy version %d", raw.Version)
	}
	socketPath, err := validatePath("socket.path", raw.Socket.Path)
	if err != nil {
		return nil, err
	}
	if err := validateAccountName("socket.group", raw.Socket.Group); err != nil {
		return nil, err
	}
	groupID, err := lookupGroup(raw.Socket.Group)
	if err != nil {
		return nil, err
	}
	mode, err := parseSocketMode(raw.Socket.Mode)
	if err != nil {
		return nil, err
	}
	stateDir, err := validatePath("state.dir", raw.State.Dir)
	if err != nil {
		return nil, err
	}
	auditLog := raw.State.AuditLog
	if auditLog == "" {
		auditLog = filepath.Join(stateDir, DefaultAuditLogName)
	}
	auditLog, err = validatePath("state.audit_log", auditLog)
	if err != nil {
		return nil, err
	}
	if !pathWithin(stateDir, auditLog) {
		return nil, fmt.Errorf("state.audit_log must be inside state.dir")
	}
	if raw.State.MaxAuditBytes <= 0 {
		return nil, fmt.Errorf("state.max_audit_bytes must be positive")
	}
	access, err := parseAccess(raw.Policy, lookupUser, lookupGroup)
	if err != nil {
		return nil, err
	}
	managed, err := parseManaged(raw.Managed)
	if err != nil {
		return nil, err
	}
	limits, err := parseLimits(raw.Limits)
	if err != nil {
		return nil, err
	}
	return &Policy{
		Version: raw.Version,
		Socket:  SocketPolicy{Path: socketPath, Group: raw.Socket.Group, GroupID: groupID, Mode: mode},
		State:   StatePolicy{Dir: stateDir, AuditLog: auditLog, MaxAuditBytes: raw.State.MaxAuditBytes},
		Policy:  access, Managed: managed, Limits: limits,
	}, nil
}

func parseAccess(raw accessFile, lookupUser, lookupGroup func(string) (uint32, error)) (AccessPolicy, error) {
	users, err := uniqueValues("policy.allowed_users", raw.AllowedUsers, true, func(value string) (string, error) {
		return value, validateAccountName("policy.allowed_users", value)
	})
	if err != nil {
		return AccessPolicy{}, err
	}
	groups, err := uniqueValues("policy.allowed_groups", raw.AllowedGroups, true, func(value string) (string, error) {
		return value, validateAccountName("policy.allowed_groups", value)
	})
	if err != nil {
		return AccessPolicy{}, err
	}
	capabilities, err := uniqueValues("policy.allowed_capabilities", raw.AllowedCapabilities, true,
		func(value string) (jail.Capability, error) {
			capability := jail.Capability(value)
			if err := jail.ValidateCapabilities([]jail.Capability{capability}); err != nil {
				return "", fmt.Errorf("policy.allowed_capabilities entry %q is invalid: %w", value, err)
			}
			return capability, nil
		})
	if err != nil {
		return AccessPolicy{}, err
	}
	uids := make(map[uint32]struct{}, len(users))
	for _, name := range users {
		id, err := lookupUser(name)
		if err != nil {
			return AccessPolicy{}, err
		}
		uids[id] = struct{}{}
	}
	gids := make(map[uint32]struct{}, len(groups))
	for _, name := range groups {
		id, err := lookupGroup(name)
		if err != nil {
			return AccessPolicy{}, err
		}
		gids[id] = struct{}{}
	}
	return AccessPolicy{
		AllowedUsers: users, AllowedGroups: groups, AllowedCapabilities: capabilities,
		AllowedUIDs: uids, AllowedGIDs: gids,
	}, nil
}

func parseManaged(raw managedFile) (ManagedRoots, error) {
	datasets, err := uniqueValues("managed.datasets", raw.Datasets, false, func(value string) (string, error) {
		return value, validateDataset(value)
	})
	if err != nil {
		return ManagedRoots{}, err
	}
	hostFiles, err := uniqueValues("managed.host_files", raw.HostFiles, false, func(value string) (string, error) {
		return validatePath("managed.host_files", value)
	})
	if err != nil {
		return ManagedRoots{}, err
	}
	runtimeDirs, err := uniqueValues("managed.runtime_dirs", raw.RuntimeDirs, false, func(value string) (string, error) {
		return validatePath("managed.runtime_dirs", value)
	})
	if err != nil {
		return ManagedRoots{}, err
	}
	cidrs, err := uniqueValues("managed.network_cidrs", raw.NetworkCIDRs, false, validateCIDR)
	if err != nil {
		return ManagedRoots{}, err
	}
	interfaces, err := uniqueValues(
		"managed.published_interfaces",
		raw.PublishedInterfaces,
		false,
		func(value string) (string, error) {
			return value, validateInterface(value)
		},
	)
	if err != nil {
		return ManagedRoots{}, err
	}
	return ManagedRoots{
		Datasets: datasets, HostFiles: hostFiles, RuntimeDirs: runtimeDirs,
		NetworkCIDRs: cidrs, PublishedInterfaces: interfaces,
	}, nil
}

func parseLimits(raw limitsFile) (Limits, error) {
	if raw.MaxConnections <= 0 {
		return Limits{}, fmt.Errorf("limits.max_connections must be positive")
	}
	if raw.MaxControlBytes <= 0 || raw.MaxControlBytes > protocol.MaxFrameBytes {
		return Limits{}, fmt.Errorf("limits.max_control_bytes must be between 1 and %d", protocol.MaxFrameBytes)
	}
	if raw.MaxStreamBytes <= 0 || raw.MaxStreamBytes > protocol.MaxStreamBytes {
		return Limits{}, fmt.Errorf("limits.max_stream_bytes must be between 1 and %d", protocol.MaxStreamBytes)
	}
	unary, err := parseDuration("limits.unary_timeout", raw.UnaryTimeout)
	if err != nil {
		return Limits{}, err
	}
	stream, err := parseDuration("limits.stream_idle_timeout", raw.StreamIdleTimeout)
	if err != nil {
		return Limits{}, err
	}
	return Limits{
		MaxConnections: raw.MaxConnections, MaxControlBytes: raw.MaxControlBytes,
		MaxStreamBytes: raw.MaxStreamBytes, UnaryTimeout: unary, StreamIdleTimeout: stream,
	}, nil
}

func uniqueValues[I comparable, O comparable](
	key string,
	values []I,
	allowEmpty bool,
	normalize func(I) (O, error),
) ([]O, error) {
	if len(values) == 0 && !allowEmpty {
		return nil, fmt.Errorf("%s must not be empty", key)
	}
	result := make([]O, 0, len(values))
	seen := make(map[O]struct{}, len(values))
	for _, value := range values {
		normalized, err := normalize(value)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[normalized]; exists {
			return nil, fmt.Errorf("%s contains duplicate %v", key, normalized)
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	return result, nil
}

func validatePath(key, value string) (string, error) {
	if value == "" || strings.TrimSpace(value) != value || hasControl(value) ||
		!filepath.IsAbs(value) || filepath.Clean(value) != value {
		return "", fmt.Errorf("%s must be a clean absolute path", key)
	}
	return value, nil
}

func validateDataset(value string) error {
	if value == "" || !datasetPattern.MatchString(value) {
		return fmt.Errorf("managed.datasets entry %q is not a valid dataset name", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("managed.datasets entry %q is not a valid dataset name", value)
		}
	}
	return nil
}

func validateInterface(value string) error {
	if value == "" || len(value) > 15 || !interfacePattern.MatchString(value) {
		return fmt.Errorf("managed.published_interfaces entry %q is not a valid interface name", value)
	}
	return nil
}

func validateCIDR(value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("managed.network_cidrs entry %q is not an IPv4 CIDR between /8 and /30", value)
	}
	if prefix.Overlaps(loopbackPrefix) || prefix.Overlaps(linkLocalPrefix) ||
		prefix.Overlaps(multicastPrefix) || prefix.Overlaps(unspecifiedPrefix) {
		return netip.Prefix{}, fmt.Errorf("managed.network_cidrs entry %q is a reserved address range", value)
	}
	return prefix.Masked(), nil
}

func validateAccountName(key, value string) error {
	if value == "" || strings.TrimSpace(value) != value || hasControl(value) {
		return fmt.Errorf("%s must be a non-empty account name", key)
	}
	return nil
}

func parseSocketMode(value string) (os.FileMode, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return 0, fmt.Errorf("socket.mode must be an octal file mode")
	}
	parsed, err := strconv.ParseUint(value, 8, 32)
	if err != nil || parsed > 0o777 {
		return 0, fmt.Errorf("socket.mode %q must be an octal file mode", value)
	}
	mode := os.FileMode(parsed)
	if mode&0o007 != 0 || mode&0o600 != 0o600 || mode&0o070&^0o060 != 0 {
		return 0, fmt.Errorf("socket.mode %q must grant owner read/write without unsafe bits", value)
	}
	return mode, nil
}

func parseDuration(key, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s %q must be a positive duration", key, value)
	}
	return duration, nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}
