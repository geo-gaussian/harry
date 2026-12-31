package jail

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Capability is a canonical granular FreeBSD jail capability that enables one
// private System V IPC namespace.
type Capability string

const (
	// CapabilitySysVMsg enables a private System V message queue namespace.
	CapabilitySysVMsg Capability = "sysvmsg"
	// CapabilitySysVSem enables a private System V semaphore namespace.
	CapabilitySysVSem Capability = "sysvsem"
	// CapabilitySysVShm enables a private System V shared memory namespace.
	CapabilitySysVShm Capability = "sysvshm"
	// capabilityAliasSysVIPC is the CLI aggregate alias. It is never persisted.
	capabilityAliasSysVIPC = "sysvipc"
)

// ErrInvalidCapability reports a capability token or set outside the closed
// canonical vocabulary.
var ErrInvalidCapability = errors.New("invalid jail capability")

var canonicalCapabilities = []Capability{
	CapabilitySysVMsg, CapabilitySysVSem, CapabilitySysVShm,
}

// CanonicalCapabilities returns the closed canonical vocabulary in sorted order.
func CanonicalCapabilities() []Capability {
	return append([]Capability(nil), canonicalCapabilities...)
}

func canonicalCapability(value string) (Capability, bool) {
	switch Capability(value) {
	case CapabilitySysVMsg:
		return CapabilitySysVMsg, true
	case CapabilitySysVSem:
		return CapabilitySysVSem, true
	case CapabilitySysVShm:
		return CapabilitySysVShm, true
	default:
		return "", false
	}
}

// ParseCapabilities validates user-supplied capability tokens, trims ASCII
// whitespace, expands the sysvipc alias, removes duplicates and returns the
// canonical sorted set.
func ParseCapabilities(tokens []string) ([]Capability, error) {
	seen := make(map[Capability]bool, len(canonicalCapabilities))
	for _, raw := range tokens {
		token := strings.Trim(raw, " \t\r\n\v\f")
		if token == "" {
			return nil, fmt.Errorf("%w: capability token is empty", ErrInvalidCapability)
		}
		if token == capabilityAliasSysVIPC {
			for _, capability := range canonicalCapabilities {
				seen[capability] = true
			}
			continue
		}
		capability, ok := canonicalCapability(token)
		if !ok {
			return nil, fmt.Errorf("%w: unsupported capability %q", ErrInvalidCapability, raw)
		}
		seen[capability] = true
	}
	result := make([]Capability, 0, len(seen))
	for capability := range seen {
		result = append(result, capability)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

// ValidateCapabilities checks that persistence-ready capabilities are
// canonical, sorted and unique. Aggregate aliases and raw parameters fail.
func ValidateCapabilities(capabilities []Capability) error {
	for index, capability := range capabilities {
		if capability == capabilityAliasSysVIPC {
			return fmt.Errorf("%w: aggregate alias %q must be expanded", ErrInvalidCapability, capability)
		}
		if _, ok := canonicalCapability(string(capability)); !ok {
			return fmt.Errorf("%w: unsupported capability %q", ErrInvalidCapability, capability)
		}
		if index > 0 {
			switch {
			case capability == capabilities[index-1]:
				return fmt.Errorf("%w: duplicate capability %q", ErrInvalidCapability, capability)
			case capability < capabilities[index-1]:
				return fmt.Errorf("%w: capabilities must be sorted", ErrInvalidCapability)
			}
		}
	}
	return nil
}

// ResolveCapabilities resolves --cap-add and --cap-drop token sets. The
// sysvipc alias expands in both inputs, duplicates are idempotent and drops
// win over adds regardless of order.
func ResolveCapabilities(add, drop []string) ([]Capability, error) {
	added, err := ParseCapabilities(add)
	if err != nil {
		return nil, err
	}
	dropped, err := ParseCapabilities(drop)
	if err != nil {
		return nil, err
	}
	removed := make(map[Capability]bool, len(dropped))
	for _, capability := range dropped {
		removed[capability] = true
	}
	result := make([]Capability, 0, len(added))
	for _, capability := range added {
		if !removed[capability] {
			result = append(result, capability)
		}
	}
	return result, nil
}
