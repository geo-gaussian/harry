// cspell:ignore addm deletem

package network

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry/internal/runner"
)

// ErrInvalidGateway reports a malformed bridge gateway address.
var ErrInvalidGateway = errors.New("invalid bridge gateway")

var jailReferencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// VNetAdapter manages bridge and epair interfaces through ifconfig.
type VNetAdapter struct {
	runner         runner.CommandRunner
	ifconfigBinary string
}

var _ VNetManager = (*VNetAdapter)(nil)

// NewVNet returns an adapter that runs the fixed host tools through r.
func NewVNet(r runner.CommandRunner) *VNetAdapter {
	return &VNetAdapter{runner: r, ifconfigBinary: DefaultIfconfigBinary}
}

// EnsureBridge creates or verifies a managed bridge and its gateway address.
func (a *VNetAdapter) EnsureBridge(
	ctx context.Context, ifName, gatewayCIDR string, dryRun bool,
) (Report, error) {
	report := Report{Interface: ifName}
	if err := validateVNetInterface(ifName); err != nil {
		return report, err
	}
	gateway, cidr, err := parseGatewayCIDR(gatewayCIDR)
	if err != nil {
		return report, err
	}
	result, err := a.ifconfig(ctx, ifName)
	if err != nil {
		return report, err
	}
	needCreate, needAddress, needUp := false, false, false
	if result.ExitCode != 0 {
		if !interfaceAbsent(result.Stderr) {
			return report, ifconfigError(ifName, result)
		}
		needCreate, needAddress, needUp = true, true, true
	} else {
		output := string(result.Stdout)
		needAddress = !hasAddress(output, gateway)
		needUp = !interfaceIsUp(output)
	}
	if needCreate {
		report.Changes = append(report.Changes, "create bridge "+ifName)
	}
	if needAddress {
		report.Changes = append(report.Changes, "add "+cidr+" to "+ifName)
	}
	if needUp {
		report.Changes = append(report.Changes, "bring up "+ifName)
	}
	if dryRun || len(report.Changes) == 0 {
		return report, nil
	}
	created := false
	rollback := func(cause error) error {
		if !created {
			return cause
		}
		return errors.Join(cause, a.DeleteBridge(ctx, ifName))
	}
	if needCreate {
		cloned, err := a.ifconfigOutput(ctx, "bridge", "create")
		if err != nil {
			return report, err
		}
		if cloned.ExitCode != 0 {
			return report, ifconfigError("bridge create", cloned)
		}
		cloneName := strings.TrimSpace(string(cloned.Stdout))
		if err := validateVNetInterface(cloneName); err != nil {
			return report, err
		}
		if cloneName != ifName {
			if err := a.runIfconfig(ctx, cloneName, "name", ifName); err != nil {
				return report, errors.Join(err, a.destroyInterface(ctx, cloneName))
			}
		}
		created = true
	}
	if needAddress {
		args := []string{"inet", cidr}
		if !needCreate {
			args = append(args, "alias")
		}
		if err := a.runIfconfig(ctx, ifName, args...); err != nil {
			return report, rollback(err)
		}
	}
	if needUp {
		if err := a.runIfconfig(ctx, ifName, "up"); err != nil {
			return report, rollback(err)
		}
	}
	return report, nil
}

// DeleteBridge destroys a managed bridge interface, tolerating an absent one.
func (a *VNetAdapter) DeleteBridge(ctx context.Context, ifName string) error {
	if err := validateVNetInterface(ifName); err != nil {
		return err
	}
	return a.destroyInterface(ctx, ifName)
}

// AttachEpair creates a deterministic epair, brings up the host side and adds
// it to the bridge, rolling back partial creation on failure.
func (a *VNetAdapter) AttachEpair(ctx context.Context, bridge, hostName, jailName string) error {
	for _, name := range []string{bridge, hostName, jailName} {
		if err := validateVNetInterface(name); err != nil {
			return err
		}
	}
	if hostName == jailName || hostName == bridge || jailName == bridge {
		return fmt.Errorf("%w: bridge and epair names must be distinct", ErrInvalidInterface)
	}
	cloned, err := a.ifconfigOutput(ctx, "epair", "create")
	if err != nil {
		return err
	}
	if cloned.ExitCode != 0 {
		return ifconfigError("epair create", cloned)
	}
	oldHost, oldJail, err := epairCloneNames(string(cloned.Stdout))
	if err != nil {
		return err
	}
	currentHost := oldHost
	if oldHost != hostName {
		if err := a.runIfconfig(ctx, oldHost, "name", hostName); err != nil {
			return errors.Join(err, a.destroyInterface(ctx, oldHost))
		}
		currentHost = hostName
	}
	if oldJail != jailName {
		if err := a.runIfconfig(ctx, oldJail, "name", jailName); err != nil {
			return errors.Join(err, a.destroyInterface(ctx, currentHost))
		}
	}
	rollback := func(cause error) error {
		return errors.Join(cause, a.destroyInterface(ctx, currentHost))
	}
	if err := a.runIfconfig(ctx, currentHost, "up"); err != nil {
		return rollback(err)
	}
	if err := a.runIfconfig(ctx, bridge, "addm", currentHost); err != nil {
		return rollback(err)
	}
	return nil
}

// MoveEpairToJail moves an epair peer into a running VNET jail so it can be
// configured inside the jail's network stack.
func (a *VNetAdapter) MoveEpairToJail(ctx context.Context, ifName, jailName string) error {
	if err := validateVNetInterface(ifName); err != nil {
		return err
	}
	if len(jailName) == 0 || len(jailName) > 128 || !jailReferencePattern.MatchString(jailName) {
		return fmt.Errorf("ifconfig vnet: invalid jail reference %q", jailName)
	}
	result, err := a.ifconfig(ctx, ifName, "vnet", jailName)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return ifconfigError(ifName+" vnet", result)
	}
	return nil
}

// DetachEpair removes the host-side bridge member and destroys the epair pair,
// tolerating resources that are already absent.
func (a *VNetAdapter) DetachEpair(ctx context.Context, bridge, hostName string) error {
	for _, name := range []string{bridge, hostName} {
		if err := validateVNetInterface(name); err != nil {
			return err
		}
	}
	result, err := a.ifconfig(ctx, bridge, "deletem", hostName)
	var memberErr error
	if err != nil {
		memberErr = err
	} else if result.ExitCode != 0 && !bridgeMemberAbsent(result.Stderr) {
		memberErr = ifconfigError(bridge, result)
	}
	return errors.Join(memberErr, a.destroyInterface(ctx, hostName))
}

func (a *VNetAdapter) destroyInterface(ctx context.Context, ifName string) error {
	result, err := a.ifconfig(ctx, ifName, "destroy")
	if err != nil {
		return err
	}
	if result.ExitCode != 0 && !interfaceAbsent(result.Stderr) {
		return ifconfigError(ifName, result)
	}
	return nil
}

func (a *VNetAdapter) ifconfig(ctx context.Context, args ...string) (runner.Result, error) {
	return a.ifconfigOutput(ctx, args...)
}

func (a *VNetAdapter) ifconfigOutput(ctx context.Context, args ...string) (runner.Result, error) {
	result, err := a.runner.Run(ctx, a.ifconfigBinary, args...)
	if err != nil {
		return result, fmt.Errorf("running ifconfig %s: %w", strings.Join(args, " "), err)
	}
	return result, nil
}

func (a *VNetAdapter) runIfconfig(ctx context.Context, ifName string, args ...string) error {
	command := append([]string{ifName}, args...)
	result, err := a.ifconfig(ctx, command...)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return ifconfigError(ifName, result)
	}
	return nil
}

func validateVNetInterface(name string) error {
	if len(name) > 15 || !interfaceNamePattern.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidInterface, name)
	}
	return nil
}

func parseGatewayCIDR(value string) (string, string, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() > 30 || prefix.String() != value {
		return "", "", fmt.Errorf("%w: %q must be an IPv4 prefix", ErrInvalidGateway, value)
	}
	if prefix.Addr() == prefix.Masked().Addr() || prefix.Addr() == broadcastAddr(prefix) {
		return "", "", fmt.Errorf("%w: %q must name a host address", ErrInvalidGateway, value)
	}
	return prefix.Addr().String(), value, nil
}

func broadcastAddr(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Masked().Addr().As4()
	for index := prefix.Bits(); index < 32; index++ {
		bytes[index/8] |= 1 << (7 - uint(index%8))
	}
	return netip.AddrFrom4(bytes)
}

func interfaceIsUp(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		index := strings.Index(line, "flags=")
		if index < 0 {
			continue
		}
		flags := line[index+len("flags="):]
		start := strings.IndexByte(flags, '<')
		if start < 0 {
			return false
		}
		end := strings.IndexByte(flags[start:], '>')
		if end < 1 {
			return false
		}
		for _, flag := range strings.Split(flags[start+1:start+end], ",") {
			if strings.TrimSpace(flag) == "UP" {
				return true
			}
		}
		return false
	}
	return false
}

func epairCloneNames(output string) (string, string, error) {
	name := strings.TrimSpace(output)
	if len(name) < 2 || !strings.HasSuffix(name, "a") || !interfaceNamePattern.MatchString(name) {
		return "", "", fmt.Errorf("%w: unexpected epair clone name %q", ErrInvalidInterface, name)
	}
	return name, name[:len(name)-1] + "b", nil
}

func bridgeMemberAbsent(stderr []byte) bool {
	if interfaceAbsent(stderr) {
		return true
	}
	lowered := strings.ToLower(string(stderr))
	return strings.Contains(lowered, "not a member") || strings.Contains(lowered, "not found") ||
		strings.Contains(lowered, "no such")
}

func ifconfigError(label string, result runner.Result) error {
	return fmt.Errorf("ifconfig %s: %s", label, strings.TrimSpace(string(result.Stderr)))
}
