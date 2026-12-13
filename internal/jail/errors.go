package jail

import (
	"errors"
	"fmt"
	"strings"
)

// Error classes reported by the jail adapter.
var (
	// ErrExists reports a jail name that is already in use.
	ErrExists = errors.New("jail already exists")
	// ErrNotFound reports a jail or JID the host does not know.
	ErrNotFound = errors.New("jail not found")
	// ErrPermission reports a jail operation without super-user privilege.
	ErrPermission = errors.New("jail permission denied")
)

// classifications maps the error text jail(8), jls(8) and jexec(8) print to the
// typed classes callers act on.
var classifications = []struct {
	fragment string
	sentinel error
}{
	{fragment: "already exists", sentinel: ErrExists},
	{fragment: "file exists", sentinel: ErrExists},
	{fragment: "not found", sentinel: ErrNotFound},
	{fragment: "permission denied", sentinel: ErrPermission},
	{fragment: "operation not permitted", sentinel: ErrPermission},
}

// classify converts non-zero jail stderr into a typed error. Text that matches
// no class is reported verbatim so the operator sees the host message.
func classify(stderr []byte) error {
	text := strings.TrimSpace(string(stderr))
	if text == "" {
		return fmt.Errorf("jail command failed")
	}
	lowered := strings.ToLower(text)
	for _, classification := range classifications {
		if strings.Contains(lowered, classification.fragment) {
			return fmt.Errorf("%w: %s", classification.sentinel, text)
		}
	}
	return fmt.Errorf("jail: %s", text)
}

// jailFailure wraps a failed jail command with the operation and reference.
func jailFailure(operation, ref string, stderr []byte) error {
	err := classify(stderr)
	if ref == "" {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return fmt.Errorf("%s %s: %w", operation, ref, err)
}
