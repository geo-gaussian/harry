package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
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
	// ErrPFSyntax reports that pf rejected the supplied rules.
	ErrPFSyntax = errors.New("pf rejected the rules")
)

var (
	jailIDPattern   = regexp.MustCompile(`^[0-9a-f]{10}$`)
	redirectPattern = regexp.MustCompile(`^rdr(?:\s+pass)?\s+on\s+(\S+)\s+inet\s+proto\s+(tcp|udp)\s+from\s+\S+\s+to\s+(\S+)\s+port\s+=?\s*(\d+)\s+->\s+(\S+)\s+port\s+=?\s*(\d+)(?:\s.*)?$`)
)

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

func (a *PFAdapter) verifyRedirectAnchor(ctx context.Context, anchor string) error {
	result, err := a.runner.Run(ctx, a.binary, "-sn")
	if err != nil {
		return fmt.Errorf("running pfctl -sn: %w", err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -sn", result.Stderr)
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

// ValidateConfig checks a candidate pf.conf with pfctl -nf without loading it.
func (a *PFAdapter) ValidateConfig(ctx context.Context, path string) error {
	result, err := a.runner.Run(ctx, a.binary, "-nf", path)
	if err != nil {
		return fmt.Errorf("validating %s: %w", path, err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -nf "+path, result.Stderr)
	}
	return nil
}

// ReloadConfig loads path into the live pf ruleset with pfctl -f.
func (a *PFAdapter) ReloadConfig(ctx context.Context, path string) error {
	result, err := a.runner.Run(ctx, a.binary, "-f", path)
	if err != nil {
		return fmt.Errorf("reloading %s: %w", path, err)
	}
	if result.ExitCode != 0 {
		return pfFailure("pfctl -f "+path, result.Stderr)
	}
	return nil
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
		return Report{}, pfFailure("applying pf rules for "+jailID, result.Stderr)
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
		if pfUnavailable(stderr) || pfAnchorMissing(stderr) {
			return nil
		}
		return pfFailure("listing pf anchors", result.Stderr)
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
		if pfUnavailable(stderr) || pfAnchorMissing(stderr) {
			return nil
		}
		return pfFailure("removing pf rules for "+jailID, result.Stderr)
	}
	return nil
}

// ListRedirects reads the translation rules inside harry-potter/<jailID>.
// pfctl -sn lists NAT and rdr rules; the filter rules that -sr shows are not
// redirects. A missing anchor has no redirects, while a disabled pf is
// reported so the operator can restore it.
func (a *PFAdapter) ListRedirects(ctx context.Context, jailID string) ([]Redirect, error) {
	if !jailIDPattern.MatchString(jailID) {
		return nil, fmt.Errorf("pfctl: invalid jail id %q", jailID)
	}
	result, err := a.runner.Run(ctx, a.binary, "-P", "-a", DefaultAnchor+"/"+jailID, "-sn")
	if err != nil {
		return nil, fmt.Errorf("listing pf rules for %s: %w", jailID, err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if pfAnchorMissing(stderr) {
			return nil, nil
		}
		return nil, pfFailure("listing pf rules for "+jailID, result.Stderr)
	}

	redirects := make([]Redirect, 0)
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "rdr") {
			continue
		}
		redirect, err := parseRedirect(line)
		if err != nil {
			return nil, fmt.Errorf("listing pf rules for %s: %w", jailID, err)
		}
		redirects = append(redirects, redirect)
	}
	return redirects, nil
}

func parseRedirect(line string) (Redirect, error) {
	match := redirectPattern.FindStringSubmatch(line)
	if match == nil {
		return Redirect{}, fmt.Errorf("unrecognised redirect rule %q", line)
	}
	hostIP := match[3]
	if hostIP == "any" {
		hostIP = "0.0.0.0"
	}
	hostPort, err := strconv.Atoi(match[4])
	if err != nil {
		return Redirect{}, fmt.Errorf("parsing host port in %q: %w", line, err)
	}
	jailPort, err := strconv.Atoi(match[6])
	if err != nil {
		return Redirect{}, fmt.Errorf("parsing jail port in %q: %w", line, err)
	}
	redirect := Redirect{
		HostIP:   hostIP,
		HostPort: hostPort,
		JailIP:   match[5],
		JailPort: jailPort,
		Protocol: match[2],
	}
	if err := validateRedirect(redirect); err != nil {
		return Redirect{}, fmt.Errorf("invalid redirect rule %q: %w", line, err)
	}
	return redirect, nil
}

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
