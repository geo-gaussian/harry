package network

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry/internal/runner"
)

// DefaultPFCTLBinary is the fixed path to pfctl(8).
const DefaultPFCTLBinary = "/sbin/pfctl"

// DefaultAnchor is the parent anchor the operator includes in /etc/pf.conf.
const DefaultAnchor = "harry"

// hostLoopbackInterface carries host-local traffic to a published port.
const hostLoopbackInterface = "lo0"

var interfacePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Error classes reported by the pf adapter.
var (
	// ErrPFDisabled reports that pf is not loaded or enabled.
	ErrPFDisabled = errors.New("pf is not enabled")
	// ErrAnchorMissing reports that the anchor is not part of the active ruleset.
	ErrAnchorMissing = errors.New("pf anchor is not included")
	// ErrPFSyntax reports that pf rejected the supplied rules.
	ErrPFSyntax = errors.New("pf rejected the rules")
)

var (
	jailIDPattern   = regexp.MustCompile(`^[0-9a-f]{10}$`)
	redirectPattern = regexp.MustCompile(
		`^rdr(?:\s+pass)?\s+on\s+(\S+)\s+inet\s+proto\s+(tcp|udp)\s+` +
			`from\s+\S+\s+to\s+(\S+)\s+port\s+=?\s*(\d+)\s+->\s+(\S+)\s+` +
			`port\s+=?\s*(\d+)(?:\s.*)?$`,
	)
)

// PFAdapter verifies the harry pf anchor and manages jail redirects.
type PFAdapter struct {
	runner            runner.CommandRunner
	binary            string
	externalInterface string
}

var _ AnchorVerifier = (*PFAdapter)(nil)

// NewPF returns an adapter that runs the fixed pfctl binary through r.
func NewPF(r runner.CommandRunner) *PFAdapter {
	return &PFAdapter{runner: r, binary: DefaultPFCTLBinary}
}

// WithExternalInterface returns the adapter configured to publish rules on
// the host's external NIC.
func (a *PFAdapter) WithExternalInterface(name string) *PFAdapter {
	a.externalInterface = strings.TrimSpace(name)
	return a
}

// VerifyAnchor checks that anchor, or one of its children, is listed by
// pfctl -sA and that both the nat-anchor and rdr-anchor are part of the
// translation ruleset. The error names the exact /etc/pf.conf lines to add.
func (a *PFAdapter) VerifyAnchor(ctx context.Context, anchor string) error {
	if err := a.verifyFilterAnchor(ctx, anchor); err != nil {
		return err
	}
	return a.verifyTranslationAnchors(ctx, anchor)
}

func (a *PFAdapter) verifyFilterAnchor(ctx context.Context, anchor string) error {
	result, err := a.runner.Run(ctx, a.binary, "-sA")
	if err != nil {
		return fmt.Errorf("running pfctl -sA: %w", err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -sA", result.Stderr)
	}

	for _, line := range strings.Split(string(result.Stdout), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if name == anchor || strings.HasPrefix(name, anchor+"/") {
			return nil
		}
	}

	return fmt.Errorf("%w: %s", ErrAnchorMissing, anchorInstructions(anchor))
}

func (a *PFAdapter) verifyTranslationAnchors(ctx context.Context, anchor string) error {
	result, err := a.runner.Run(ctx, a.binary, "-sn")
	if err != nil {
		return fmt.Errorf("running pfctl -sn: %w", err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -sn", result.Stderr)
	}

	natFound, rdrFound := false, false
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		if strings.Contains(line, `nat-anchor "`+anchor+`/*"`) {
			natFound = true
		}
		if strings.Contains(line, `rdr-anchor "`+anchor+`/*"`) {
			rdrFound = true
		}
	}
	if natFound && rdrFound {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrAnchorMissing, anchorInstructions(anchor))
}

func anchorInstructions(anchor string) string {
	return fmt.Sprintf(`add these lines to /etc/pf.conf before any filter rules, reload pf and retry:

nat-anchor %q
rdr-anchor %q
anchor %q`, anchor+"/*", anchor+"/*", anchor+"/*")
}

// ValidateConfig checks a candidate pf.conf with pfctl -nf without loading it.
// ReloadConfig loads path into the live pf ruleset with pfctl -f.
// RenderRedirects returns the pf rules for one jail. A wildcard host address
// publishes on the external interface and on the host loopback, so the service
// is reachable from the host itself and from the LAN (R-12). A loopback host
// address publishes only the host-local rule; any other address publishes only
// that address on the external interface.
// ApplyRedirects replaces the rules inside harry/<jailID>. Applying the
// same rules twice is idempotent because pfctl replaces the anchor contents.
// PruneRedirects flushes every harry/<jailID> sub-anchor whose jail is
// not in keep. A disabled pf has no rules to prune.
// RemoveRedirects flushes the per-jail filter and translation rules inside
// harry/<jailID>.
// A disabled pf means there are no rules to remove, so that is not an error.
// ListRedirects reads the translation rules inside harry/<jailID>.
// pfctl -sn lists NAT and rdr rules; the filter rules that -sr shows are not
// redirects. A missing anchor has no redirects, while a disabled pf is
// reported so the operator can restore it.
// pfFailure classifies non-zero pfctl stderr into the classes callers act on.
func pfFailure(operation string, stderr []byte) error {
	text := strings.TrimSpace(string(stderr))
	switch {
	case pfUnavailable(text):
		return fmt.Errorf("%w: %s", ErrPFDisabled, text)
	case pfSyntaxError(text):
		return fmt.Errorf("%w: %s", ErrPFSyntax, text)
	case pfAnchorMissing(text):
		return fmt.Errorf("%w: %s", ErrAnchorMissing, text)
	case text == "":
		return fmt.Errorf("%s: pfctl failed", operation)
	default:
		return fmt.Errorf("%s: %s", operation, text)
	}
}

func pfSyntaxError(stderr string) bool {
	lowered := strings.ToLower(stderr)
	return strings.Contains(lowered, "syntax error") ||
		strings.Contains(lowered, "parse error")
}

func pfAnchorMissing(stderr string) bool {
	lowered := strings.ToLower(stderr)
	if strings.Contains(lowered, "no such anchor") {
		return true
	}
	if strings.Contains(lowered, "diocgetrulesets") &&
		strings.Contains(lowered, "no such file or directory") {
		return true
	}
	return strings.Contains(lowered, "anchor") &&
		(strings.Contains(lowered, "not found") || strings.Contains(lowered, "does not exist"))
}

func pfUnavailable(stderr string) bool {
	lowered := strings.ToLower(stderr)
	return strings.Contains(lowered, "pf not enabled") ||
		strings.Contains(lowered, "/dev/pf")
}
