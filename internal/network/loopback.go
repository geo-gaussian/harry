package network

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// Fixed binary paths and the file host-setup manages.
const (
	DefaultIfconfigBinary = "/sbin/ifconfig"
	DefaultNetstatBinary  = "/usr/bin/netstat"
	DefaultNetifPath      = "/etc/rc.conf.d/netif"

	managedBegin = "# BEGIN harry-potter"
	managedEnd   = "# END harry-potter"
)

// Error classes reported by the loopback adapter.
var (
	// ErrInvalidBlock reports an address block that cannot carry jail addresses.
	ErrInvalidBlock = errors.New("invalid address block")
	// ErrInvalidInterface reports an interface name that is not safe to write.
	ErrInvalidInterface = errors.New("invalid interface name")
	// ErrNetifConflict reports an operator setting the managed block would override.
	ErrNetifConflict = errors.New("rc.conf.d/netif would be overwritten")
)

var (
	interfaceNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	clonedPattern        = regexp.MustCompile(`^\s*cloned_interfaces\s*=\s*"([^"]*)"\s*$`)
)

// LoopbackAdapter manages the loopback that carries jail addresses.
type LoopbackAdapter struct {
	runner         runner.CommandRunner
	ifconfigBinary string
	netstatBinary  string
	netifPath      string
	readFile       func(string) ([]byte, error)
	writeFile      func(string, []byte, os.FileMode) error
}

var _ LoopbackManager = (*LoopbackAdapter)(nil)

// NewLoopback returns an adapter that runs the fixed host tools through r.
func NewLoopback(r runner.CommandRunner) *LoopbackAdapter {
	return &LoopbackAdapter{
		runner:         r,
		ifconfigBinary: DefaultIfconfigBinary,
		netstatBinary:  DefaultNetstatBinary,
		netifPath:      DefaultNetifPath,
		readFile:       os.ReadFile,
		writeFile:      os.WriteFile,
	}
}

// CheckOverlap refuses cidr when it overlaps a route on another interface.
func (a *LoopbackAdapter) CheckOverlap(ctx context.Context, ifName, cidr string) error {
	prefix, _, err := gatewayPrefix(ifName, cidr)
	if err != nil {
		return err
	}

	result, err := a.runner.Run(ctx, a.netstatBinary, "-rn", "-f", "inet", "-n")
	if err != nil {
		return fmt.Errorf("running netstat: %w", err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("netstat: %s", strings.TrimSpace(string(result.Stderr)))
	}

	block := prefix.Masked()
	for _, route := range parseRoutes(result.Stdout) {
		if route.Interface == ifName {
			continue
		}
		if prefixesOverlap(block, route.Prefix) {
			return fmt.Errorf("%w: %s overlaps %s on %s", ErrOverlap, cidr, route.Prefix, route.Interface)
		}
	}
	return nil
}

// CheckLoopback reports whether ifName carries the block's gateway address.
func (a *LoopbackAdapter) CheckLoopback(ctx context.Context, ifName, cidr string) (Report, error) {
	_, hostCIDR, err := gatewayPrefix(ifName, cidr)
	if err != nil {
		return Report{}, err
	}

	result, err := a.runner.Run(ctx, a.ifconfigBinary, ifName)
	if err != nil {
		return Report{}, fmt.Errorf("running ifconfig %s: %w", ifName, err)
	}
	if result.ExitCode != 0 {
		if interfaceAbsent(result.Stderr) {
			return Report{Interface: ifName, Changes: []string{"create interface " + ifName}}, nil
		}
		return Report{}, fmt.Errorf("ifconfig %s: %s", ifName, strings.TrimSpace(string(result.Stderr)))
	}

	report := Report{Interface: ifName}
	if !hasAddress(string(result.Stdout), addressOf(hostCIDR)) {
		report.Changes = append(report.Changes, "add "+hostCIDR+" to "+ifName)
	}
	return report, nil
}

// EnsureLoopback creates or verifies the interface and persists the managed
// /etc/rc.conf.d/netif block. With dryRun it reports the intended changes and
// applies nothing.
func (a *LoopbackAdapter) EnsureLoopback(ctx context.Context, ifName, cidr string, dryRun bool) (Report, error) {
	_, hostCIDR, err := gatewayPrefix(ifName, cidr)
	if err != nil {
		return Report{}, err
	}

	report := Report{Interface: ifName}
	result, err := a.runner.Run(ctx, a.ifconfigBinary, ifName)
	if err != nil {
		return report, fmt.Errorf("running ifconfig %s: %w", ifName, err)
	}

	needCreate := false
	needAddress := false
	if result.ExitCode != 0 {
		if !interfaceAbsent(result.Stderr) {
			return report, fmt.Errorf("ifconfig %s: %s", ifName, strings.TrimSpace(string(result.Stderr)))
		}
		needCreate = true
		needAddress = true
		report.Changes = append(report.Changes,
			"create interface "+ifName,
			"add "+hostCIDR+" to "+ifName)
	} else if !hasAddress(string(result.Stdout), addressOf(hostCIDR)) {
		needAddress = true
		report.Changes = append(report.Changes, "add "+hostCIDR+" to "+ifName)
	}

	updated, netifChanged, err := a.planNetif(ifName, cidr)
	if err != nil {
		return report, err
	}
	if netifChanged {
		report.Changes = append(report.Changes, "update "+a.netifPath)
	}

	if dryRun {
		return report, nil
	}
	if needCreate {
		if err := a.runIfconfig(ctx, ifName, "create"); err != nil {
			return report, err
		}
	}
	if needAddress {
		if err := a.runIfconfig(ctx, ifName, "inet", hostCIDR, "alias"); err != nil {
			return report, err
		}
	}
	if netifChanged {
		if err := a.writeFile(a.netifPath, []byte(updated), 0o644); err != nil {
			return report, fmt.Errorf("writing %s: %w", a.netifPath, err)
		}
	}
	return report, nil
}

// UpdateNetif merges the managed block into the contents of netif. It preserves
// every other line, is idempotent and refuses to override an operator's
// cloned_interfaces value that does not already include ifName.
func UpdateNetif(contents, ifName, cidr string) (string, bool, error) {
	if !interfaceNamePattern.MatchString(ifName) {
		return "", false, fmt.Errorf("%w: %q", ErrInvalidInterface, ifName)
	}
	_, hostCIDR, err := gatewayPrefix(ifName, cidr)
	if err != nil {
		return "", false, err
	}

	lines := splitContents(contents)
	begin, end := blockBounds(lines)
	if (begin == -1) != (end == -1) || (begin != -1 && end < begin) {
		return "", false, fmt.Errorf("%w: the harry-potter block is incomplete", ErrNetifConflict)
	}

	externalCloned := ""
	externalAt := -1
	for index, line := range lines {
		if begin != -1 && index >= begin && index <= end {
			continue
		}
		match := clonedPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if externalAt != -1 {
			return "", false, fmt.Errorf("%w: cloned_interfaces is set more than once", ErrNetifConflict)
		}
		externalCloned = strings.TrimSpace(match[1])
		externalAt = index
	}

	includesInterface := containsField(externalCloned, ifName)
	if externalAt != -1 && !includesInterface {
		replacement := `cloned_interfaces="` + strings.TrimSpace(externalCloned+" "+ifName) + `"`
		return "", false, fmt.Errorf("%w: replace %s with %s",
			ErrNetifConflict, strings.TrimSpace(lines[externalAt]), replacement)
	}

	block := make([]string, 0, 4)
	block = append(block, managedBegin)
	if !includesInterface {
		block = append(block, `cloned_interfaces="`+ifName+`"`)
	}
	block = append(block, `ifconfig_`+ifName+`_alias0="inet `+hostCIDR+`"`)
	block = append(block, managedEnd)

	merged := make([]string, 0, len(lines)+len(block))
	switch {
	case begin != -1:
		merged = append(merged, lines[:begin]...)
		merged = append(merged, block...)
		merged = append(merged, lines[end+1:]...)
	case len(lines) == 0:
		merged = append(merged, block...)
	default:
		merged = append(merged, lines...)
		if lines[len(lines)-1] != "" {
			merged = append(merged, "")
		}
		merged = append(merged, block...)
	}

	updated := strings.Join(merged, "\n") + "\n"
	original := strings.Join(lines, "\n")
	if len(lines) > 0 {
		original += "\n"
	}
	return updated, updated != original, nil
}

func (a *LoopbackAdapter) planNetif(ifName, cidr string) (string, bool, error) {
	contents, err := a.readFile(a.netifPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("reading %s: %w", a.netifPath, err)
	}
	return UpdateNetif(string(contents), ifName, cidr)
}

// AddAddress adds cidr as an alias on ifName.
func (a *LoopbackAdapter) AddAddress(ctx context.Context, ifName, cidr string) error {
	if _, _, err := gatewayPrefix(ifName, cidr); err != nil {
		return err
	}
	return a.runIfconfig(ctx, ifName, "inet", cidr, "alias")
}

// RemoveAddress removes cidr from ifName. A missing interface or address is
// already removed, so stop followed by rm is idempotent.
func (a *LoopbackAdapter) RemoveAddress(ctx context.Context, ifName, cidr string) error {
	if _, _, err := gatewayPrefix(ifName, cidr); err != nil {
		return err
	}
	err := a.runIfconfig(ctx, ifName, "inet", cidr, "-alias")
	if err != nil && addressAbsent(err.Error()) {
		return nil
	}
	return err
}

func (a *LoopbackAdapter) runIfconfig(ctx context.Context, ifName string, args ...string) error {
	command := append([]string{ifName}, args...)
	result, err := a.runner.Run(ctx, a.ifconfigBinary, command...)
	if err != nil {
		return fmt.Errorf("running ifconfig %s: %w", ifName, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("ifconfig %s: %s", ifName, strings.TrimSpace(string(result.Stderr)))
	}
	return nil
}

func gatewayPrefix(ifName, cidr string) (netip.Prefix, string, error) {
	if !interfaceNamePattern.MatchString(ifName) {
		return netip.Prefix{}, "", fmt.Errorf("%w: %q", ErrInvalidInterface, ifName)
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return netip.Prefix{}, "", fmt.Errorf("%w: %q", ErrInvalidBlock, cidr)
	}
	if !prefix.Addr().Is4() || prefix.Bits() > 30 {
		return netip.Prefix{}, "", fmt.Errorf("%w: %q", ErrInvalidBlock, cidr)
	}

	gateway := prefix.Masked().Addr().Next()
	hostCIDR := fmt.Sprintf("%s/%d", gateway, prefix.Bits())
	return prefix, hostCIDR, nil
}

func splitContents(contents string) []string {
	if contents == "" {
		return nil
	}
	lines := strings.Split(contents, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func blockBounds(lines []string) (int, int) {
	begin, end := -1, -1
	for index, line := range lines {
		switch strings.TrimSpace(line) {
		case managedBegin:
			if begin == -1 {
				begin = index
			}
		case managedEnd:
			if end == -1 {
				end = index
			}
		}
	}
	return begin, end
}

func containsField(value, field string) bool {
	for _, token := range strings.Fields(value) {
		if token == field {
			return true
		}
	}
	return false
}

func addressOf(cidr string) string {
	address, _, _ := strings.Cut(cidr, "/")
	return address
}

func hasAddress(output, address string) bool {
	fields := strings.Fields(output)
	for index, field := range fields {
		if field != "inet" || index+1 >= len(fields) {
			continue
		}
		if addressOf(fields[index+1]) == address {
			return true
		}
	}
	return false
}

func interfaceAbsent(stderr []byte) bool {
	lowered := strings.ToLower(string(stderr))
	return strings.Contains(lowered, "does not exist") ||
		strings.Contains(lowered, "device not configured")
}

func addressAbsent(message string) bool {
	lowered := strings.ToLower(message)
	return strings.Contains(lowered, "not found") ||
		strings.Contains(lowered, "does not exist") ||
		strings.Contains(lowered, "not configured") ||
		strings.Contains(lowered, "can't assign requested address") ||
		strings.Contains(lowered, "cannot assign requested address")
}
