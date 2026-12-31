// Package helper implements the root-owned potter helper service policy,
// authentication, confinement, state and protocol handlers.
package helper

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/user"
	"strconv"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"go.yaml.in/yaml/v3"
)

const (
	PolicyVersion            = 1
	DefaultPolicyPath        = "/usr/local/etc/harry/potter.yaml"
	DefaultSocketPath        = "/var/run/harry/potter.sock"
	DefaultSocketGroup       = "harry"
	DefaultSocketMode        = "0660"
	DefaultStateDir          = "/var/db/potter"
	DefaultAuditLogName      = "audit.jsonl"
	DefaultMaxAuditBytes     = 4 << 20
	DefaultMaxConnections    = 32
	DefaultMaxControlBytes   = protocol.MaxFrameBytes
	DefaultMaxStreamBytes    = protocol.MaxStreamBytes
	DefaultUnaryTimeout      = "30s"
	DefaultStreamIdleTimeout = "5m"
	MaxPolicyBytes           = 64 * 1024
)

//go:embed templates/potter.yaml.in
var policyTemplate []byte

// DefaultPolicyTemplate returns a copy of the embedded root policy template.
func DefaultPolicyTemplate() []byte {
	return append([]byte(nil), policyTemplate...)
}

type Policy struct {
	Version int
	Socket  SocketPolicy
	State   StatePolicy
	Policy  AccessPolicy
	Managed ManagedRoots
	Limits  Limits
}

type SocketPolicy struct {
	Path    string
	Group   string
	GroupID uint32
	Mode    os.FileMode
}

type StatePolicy struct {
	Dir           string
	AuditLog      string
	MaxAuditBytes int64
}

type AccessPolicy struct {
	AllowedUsers        []string
	AllowedGroups       []string
	AllowedCapabilities []jail.Capability
	AllowedUIDs         map[uint32]struct{}
	AllowedGIDs         map[uint32]struct{}
}

type ManagedRoots struct {
	Datasets            []string
	HostFiles           []string
	RuntimeDirs         []string
	NetworkCIDRs        []netip.Prefix
	PublishedInterfaces []string
}

type Limits struct {
	MaxConnections    int
	MaxControlBytes   int
	MaxStreamBytes    int
	UnaryTimeout      time.Duration
	StreamIdleTimeout time.Duration
}

type policyDeps struct {
	lstat       func(string) (os.FileInfo, error)
	readFile    func(string) ([]byte, error)
	ownerUID    func(os.FileInfo) (uint32, bool)
	lookupUser  func(string) (uint32, error)
	lookupGroup func(string) (uint32, error)
}

func osPolicyDeps() policyDeps {
	return policyDeps{
		lstat:       os.Lstat,
		readFile:    os.ReadFile,
		ownerUID:    fileOwnerUID,
		lookupUser:  lookupUserID,
		lookupGroup: lookupGroupID,
	}
}

// LoadPolicy reads and strictly validates a root-owned policy file.
func LoadPolicy(path string) (*Policy, error) {
	return loadPolicy(path, osPolicyDeps())
}

func loadPolicy(path string, deps policyDeps) (*Policy, error) {
	if _, err := validatePath("policy path", path); err != nil {
		return nil, err
	}
	info, err := deps.lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspecting policy %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("policy %s must not be a symbolic link", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("policy %s must be a regular file", path)
	}
	if info.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("policy %s must have mode 0600, found %04o", path, info.Mode().Perm())
	}
	uid, ok := deps.ownerUID(info)
	if !ok || uid != 0 {
		return nil, fmt.Errorf("policy %s must be owned by root", path)
	}
	data, err := deps.readFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading policy %s: %w", path, err)
	}
	if len(data) > MaxPolicyBytes {
		return nil, fmt.Errorf("policy %s exceeds %d bytes", path, MaxPolicyBytes)
	}
	return parsePolicy(data, deps.lookupUser, deps.lookupGroup)
}

func decodePolicy(data []byte, raw *policyFile) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(raw); err != nil {
		return fmt.Errorf("decoding policy: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("decoding policy: only one YAML document is allowed")
	}
	return nil
}

func lookupUserID(name string) (uint32, error) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, fmt.Errorf("unknown user %q: %w", name, err)
	}
	return parseAccountID(account.Uid)
}

func lookupGroupID(name string) (uint32, error) {
	group, err := user.LookupGroup(name)
	if err != nil {
		return 0, fmt.Errorf("unknown group %q: %w", name, err)
	}
	return parseAccountID(group.Gid)
}

func parseAccountID(value string) (uint32, error) {
	id, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid numeric id %q: %w", value, err)
	}
	return uint32(id), nil
}
