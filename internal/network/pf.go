package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// DefaultPFCTLBinary is the fixed path to pfctl(8).
const DefaultPFCTLBinary = "/sbin/pfctl"

// DefaultAnchor is the parent anchor the operator includes in /etc/pf.conf.
const DefaultAnchor = "harry-potter"

// hostLoopbackInterface carries host-local traffic to a published port.
const hostLoopbackInterface = "lo0"

var interfacePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Error classes reported by the pf adapter.
var (
	// ErrPFDisabled reports that pf is not loaded or enabled.
	ErrPFDisabled = errors.New("pf is not enabled")
	// ErrAnchorMissing reports that the anchor is not part of the active ruleset.
	ErrAnchorMissing = errors.New("pf anchor is not included")
)

var jailIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)

// PFAdapter verifies the harry-potter pf anchor and manages jail redirects.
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
// pfctl -sA and that the rdr-anchor is part of the translation ruleset. The
// error names the exact /etc/pf.conf lines to add.
func (a *PFAdapter) VerifyAnchor(ctx context.Context, anchor string) error {
	if err := a.verifyFilterAnchor(ctx, anchor); err != nil {
		return err
	}
	return a.verifyRedirectAnchor(ctx, anchor)
}

func (a *PFAdapter) verifyFilterAnchor(ctx context.Context, anchor string) error {
	result, err := a.runner.Run(ctx, a.binary, "-sA")
	if err != nil {
		return fmt.Errorf("running pfctl -sA: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) {
			return fmt.Errorf("%w: %s", ErrPFDisabled, stderr)
		}
		return fmt.Errorf("pfctl -sA: %s", stderr)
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

func (a *PFAdapter) verifyRedirectAnchor(ctx context.Context, anchor string) error {
	result, err := a.runner.Run(ctx, a.binary, "-sn")
	if err != nil {
		return fmt.Errorf("running pfctl -sn: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) {
			return fmt.Errorf("%w: %s", ErrPFDisabled, stderr)
		}
		return fmt.Errorf("pfctl -sn: %s", stderr)
	}

	for _, line := range strings.Split(string(result.Stdout), "\n") {
		if strings.Contains(line, `rdr-anchor "`+anchor+`/*"`) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrAnchorMissing, anchorInstructions(anchor))
}

func anchorInstructions(anchor string) string {
	return fmt.Sprintf(`add these lines to /etc/pf.conf before any filter rules, reload pf and retry:

rdr-anchor %q
anchor %q`, anchor+"/*", anchor+"/*")
}

// RenderRedirects returns the pf rules for one jail. A wildcard host address
// publishes on the external interface and on the host loopback, so the service
// is reachable from the host itself and from the LAN (R-12). A loopback host
// address publishes only the host-local rule; any other address publishes only
// that address on the external interface.
func RenderRedirects(externalInterface string, redirects []Redirect) ([]byte, error) {
	externalInterface = strings.TrimSpace(externalInterface)
	if !interfacePattern.MatchString(externalInterface) {
		return nil, fmt.Errorf("pf: external interface %q is not valid", externalInterface)
	}

	var rules strings.Builder
	for _, redirect := range redirects {
		if err := validateRedirect(redirect); err != nil {
			return nil, err
		}
		hostIP := redirect.HostIP
		if hostIP == "" {
			hostIP = "0.0.0.0"
		}
		switch hostIP {
		case "0.0.0.0":
			fmt.Fprintf(&rules, "rdr pass on %s inet proto %s from any to any port %d -> %s port %d\n",
				externalInterface, redirect.Protocol, redirect.HostPort, redirect.JailIP, redirect.JailPort)
			fmt.Fprintf(&rules, "rdr pass on %s inet proto %s from any to 127.0.0.1 port %d -> %s port %d\n",
				hostLoopbackInterface, redirect.Protocol, redirect.HostPort, redirect.JailIP, redirect.JailPort)
		case "127.0.0.1":
			fmt.Fprintf(&rules, "rdr pass on %s inet proto %s from any to 127.0.0.1 port %d -> %s port %d\n",
				hostLoopbackInterface, redirect.Protocol, redirect.HostPort, redirect.JailIP, redirect.JailPort)
		default:
			fmt.Fprintf(&rules, "rdr pass on %s inet proto %s from any to %s port %d -> %s port %d\n",
				externalInterface, redirect.Protocol, hostIP, redirect.HostPort, redirect.JailIP, redirect.JailPort)
		}
	}
	return []byte(rules.String()), nil
}

func validateRedirect(redirect Redirect) error {
	if redirect.HostIP != "" {
		address, err := netip.ParseAddr(redirect.HostIP)
		if err != nil || !address.Is4() {
			return fmt.Errorf("pf: host address %q is not IPv4", redirect.HostIP)
		}
	}
	address, err := netip.ParseAddr(redirect.JailIP)
	if err != nil || !address.Is4() {
		return fmt.Errorf("pf: jail address %q is not IPv4", redirect.JailIP)
	}
	if redirect.HostPort < 1 || redirect.HostPort > 65535 {
		return fmt.Errorf("pf: host port %d is outside 1..65535", redirect.HostPort)
	}
	if redirect.JailPort < 1 || redirect.JailPort > 65535 {
		return fmt.Errorf("pf: jail port %d is outside 1..65535", redirect.JailPort)
	}
	if redirect.Protocol != "tcp" && redirect.Protocol != "udp" {
		return fmt.Errorf("pf: protocol %q is not tcp or udp", redirect.Protocol)
	}
	return nil
}

// ApplyRedirects replaces the rules inside harry-potter/<jailID>. Applying the
// same rules twice is idempotent because pfctl replaces the anchor contents.
func (a *PFAdapter) ApplyRedirects(ctx context.Context, jailID string, redirects []Redirect) (Report, error) {
	if !jailIDPattern.MatchString(jailID) {
		return Report{}, fmt.Errorf("pfctl: invalid jail id %q", jailID)
	}
	if len(redirects) == 0 {
		return Report{}, a.RemoveRedirects(ctx, jailID)
	}
	rules, err := RenderRedirects(a.externalInterface, redirects)
	if err != nil {
		return Report{}, err
	}
	result, err := a.runner.RunInput(ctx, bytes.NewReader(rules),
		a.binary, "-a", DefaultAnchor+"/"+jailID, "-f", "-")
	if err != nil {
		return Report{}, fmt.Errorf("applying pf rules for %s: %w", jailID, err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) {
			return Report{}, fmt.Errorf("%w: %s", ErrPFDisabled, stderr)
		}
		return Report{}, fmt.Errorf("applying pf rules for %s: %s", jailID, stderr)
	}
	return Report{Interface: a.externalInterface}, nil
}

// PruneRedirects flushes every harry-potter/<jailID> sub-anchor whose jail is
// not in keep. A disabled pf has no rules to prune.
func (a *PFAdapter) PruneRedirects(ctx context.Context, keep map[string]bool) error {
	result, err := a.runner.Run(ctx, a.binary, "-a", DefaultAnchor, "-sA")
	if err != nil {
		return fmt.Errorf("listing pf anchors: %w", err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) || strings.Contains(strings.ToLower(stderr), "not found") {
			return nil
		}
		return fmt.Errorf("listing pf anchors: %s", stderr)
	}

	for _, line := range strings.Split(string(result.Stdout), "\n") {
		id := strings.TrimPrefix(strings.TrimSpace(line), DefaultAnchor+"/")
		if !jailIDPattern.MatchString(id) || keep[id] {
			continue
		}
		if err := a.RemoveRedirects(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// RemoveRedirects flushes the per-jail filter and translation rules inside
// harry-potter/<jailID>.
// A disabled pf means there are no rules to remove, so that is not an error.
func (a *PFAdapter) RemoveRedirects(ctx context.Context, jailID string) error {
	if !jailIDPattern.MatchString(jailID) {
		return fmt.Errorf("pfctl: invalid jail id %q", jailID)
	}
	result, err := a.runner.Run(ctx, a.binary, "-a", DefaultAnchor+"/"+jailID, "-F", "all")
	if err != nil {
		return fmt.Errorf("removing pf rules for %s: %w", jailID, err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfUnavailable(stderr) {
			return nil
		}
		return fmt.Errorf("removing pf rules for %s: %s", jailID, stderr)
	}
	return nil
}

func pfUnavailable(stderr string) bool {
	lowered := strings.ToLower(stderr)
	return strings.Contains(lowered, "pf not enabled") ||
		strings.Contains(lowered, "/dev/pf") ||
		strings.Contains(lowered, "no such file or directory")
}
