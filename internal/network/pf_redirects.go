package network

// cspell:ignore PFILCTL pfilctl

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const DefaultPFILCTLBinary = "/sbin/pfilctl"

var (
	listNetworkInterfaces = net.Interfaces
	interfaceNetworkAddrs = func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	}
)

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

func (a *PFAdapter) ensureLocalFiltering(ctx context.Context) error {
	result, err := a.runner.Run(ctx, DefaultSysctlBinary, "-w", "net.pf.filter_local=1")
	if err != nil {
		return fmt.Errorf("enabling pf local filtering: %w", err)
	}
	if result.ExitCode != 0 {
		return pfFailure("enabling pf local filtering", result.Stderr)
	}
	result, err = a.runner.Run(ctx, DefaultPFILCTLBinary, "link", "-o", "pf:default-out", "inet-local")
	if err != nil {
		return fmt.Errorf("linking pf local filtering: %w", err)
	}
	if result.ExitCode != 0 && !strings.Contains(string(result.Stderr), "File exists") {
		return pfFailure("linking pf local filtering", result.Stderr)
	}
	return nil
}

func hostBridgeInterface(jailIP string) string {
	target := net.ParseIP(jailIP)
	if target == nil || target.To4() == nil {
		return ""
	}
	interfaces, err := listNetworkInterfaces()
	if err != nil {
		return ""
	}
	for _, iface := range interfaces {
		if !strings.HasPrefix(iface.Name, "harry") || !interfacePattern.MatchString(iface.Name) {
			continue
		}
		addrs, err := interfaceNetworkAddrs(iface)
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if ok && ipnet.IP.To4() != nil && ipnet.Contains(target) {
				return iface.Name
			}
		}
	}
	return ""
}

func bridgeNATRules(redirects []Redirect, bridgeFor func(string) string) []byte {
	var rules strings.Builder
	for _, redirect := range redirects {
		bridge := bridgeFor(redirect.JailIP)
		if bridge == "" || !interfacePattern.MatchString(bridge) {
			continue
		}
		fmt.Fprintf(&rules, "nat on %s inet proto %s from (lo0) to %s port %d -> (%s)\n",
			bridge, redirect.Protocol, redirect.JailIP, redirect.JailPort, bridge)
	}
	return []byte(rules.String())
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

// ApplyRedirects replaces the rules inside harry/<jailID>. Applying the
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
	rules = append(rules, bridgeNATRules(redirects, hostBridgeInterface)...)
	if err := a.ensureLocalFiltering(ctx); err != nil {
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

// PruneRedirects flushes every harry/<jailID> sub-anchor whose jail is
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
// harry/<jailID>.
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

// ListRedirects reads the translation rules inside harry/<jailID>.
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
