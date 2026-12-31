package jail

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ErrInvalidParams reports jail parameters that cannot be rendered safely.
var ErrInvalidParams = errors.New("invalid jail parameters")

// ErrLegacyLoopback reports a legacy loopback-alias jail that requires manual
// migration instead of silent conversion or start.
var ErrLegacyLoopback = errors.New("legacy loopback-alias jail requires migration")

const (
	// MigrationGuide is the documented v0.2.0 to v0.3.0 migration guide.
	MigrationGuide = "docs/migration-v0.2-to-v0.3.md"
	// LegacyJailsPath is the v0.2.0 loopback jail state location.
	LegacyJailsPath = "/var/db/harry/jails.json"
)

var (
	jailNamePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	interfacePattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	rulesetIDPattern  = regexp.MustCompile(`^[0-9]+$`)
	allowedParameters = map[string]bool{
		"chflags":                 true,
		"mlock":                   true,
		"mount":                   true,
		"mount.devfs":             true,
		"mount.nullfs":            true,
		"mount.procfs":            true,
		"mount.tmpfs":             true,
		"mount.zfs":               true,
		"quotas":                  true,
		"raw_sockets":             true,
		"read_msgbuf":             true,
		"reserved_ports":          true,
		"socket_af":               true,
		"suser":                   true,
		"unprivileged_proc_debug": true,
	}
)

// ValidName reports whether name is safe to use as a jail name and block name.
func ValidName(name string) bool {
	return jailNamePattern.MatchString(name)
}

// RequireVNETNetwork rejects legacy loopback-alias records before start,
// restart, run, network connect and disconnect. VNET records must carry at
// least one endpoint.
func RequireVNETNetwork(record Jail) error {
	switch record.NetworkMode {
	case NetworkModeVNET:
		if len(record.Networks) == 0 {
			return fmt.Errorf("%w: jail %q has no network endpoints", ErrInvalidParams, record.Name)
		}
		return nil
	case NetworkLoopbackAlias:
		return fmt.Errorf(
			"%w: jail %q uses loopback-alias networking; stop, export and recreate it as a VNET jail, "+
				"then remove the old record as described in %s (v0.2.0 state: %s)",
			ErrLegacyLoopback, record.Name, MigrationGuide, LegacyJailsPath,
		)
	default:
		return fmt.Errorf("%w: jail %q has unknown network mode %q",
			ErrInvalidParams, record.Name, record.NetworkMode)
	}
}

// ConfigPath returns the helper-owned jail configuration path for name.
func ConfigPath(dir, name string) (string, error) {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || hasControl(dir) {
		return "", fmt.Errorf("%w: config directory %q must be a clean absolute path", ErrInvalidParams, dir)
	}
	if !ValidName(name) {
		return "", fmt.Errorf("%w: name %q is not a valid jail name", ErrInvalidParams, name)
	}
	return filepath.Join(dir, name+".conf"), nil
}

// RenameConfigHeader updates the jail block name in a generated config.
func RenameConfigHeader(data []byte, oldName, newName string) ([]byte, bool) {
	oldBlock := []byte(oldName + " {")
	newBlock := []byte(newName + " {")
	if bytes.HasPrefix(data, oldBlock) {
		out := append([]byte(nil), newBlock...)
		return append(out, data[len(oldBlock):]...), true
	}
	marker := []byte("\n" + oldName + " {")
	index := bytes.Index(data, marker)
	if index < 0 {
		return data, false
	}
	out := make([]byte, 0, len(data)+len(newName)-len(oldName))
	out = append(out, data[:index+1]...)
	out = append(out, newBlock...)
	out = append(out, data[index+1+len(oldBlock):]...)
	return out, true
}

// RenderConfig returns the jail(8) configuration for params.
//
// The file is not a shell script: values are quoted once for the jail config
// parser, and the entry-point command is shell-quoted before it is embedded in
// exec.start. The adapter passes the config path to jail(8) as a separate
// argument, so no parameter is ever interpolated into a host shell command.
func RenderConfig(params Params) ([]byte, error) {
	if !ValidName(params.Name) {
		return nil, fmt.Errorf("%w: name %q is not a valid jail name", ErrInvalidParams, params.Name)
	}
	if params.Path == "" || !filepath.IsAbs(params.Path) || hasControl(params.Path) {
		return nil, fmt.Errorf("%w: path %q must be an absolute path", ErrInvalidParams, params.Path)
	}
	if params.ConfigPath == "" || !filepath.IsAbs(params.ConfigPath) ||
		filepath.Ext(params.ConfigPath) != ".conf" || hasControl(params.ConfigPath) {
		return nil, fmt.Errorf("%w: config path %q must be an absolute .conf file", ErrInvalidParams, params.ConfigPath)
	}

	hostname := params.Hostname
	if hostname == "" {
		hostname = params.Name
	}
	if !jailNamePattern.MatchString(hostname) {
		return nil, fmt.Errorf("%w: hostname %q is not valid", ErrInvalidParams, hostname)
	}

	networkMode := params.NetworkMode
	if networkMode == "" {
		networkMode = NetworkLoopbackAlias
	}
	var address netip.Addr
	switch networkMode {
	case NetworkLoopbackAlias:
		if len(params.Networks) != 0 {
			return nil, fmt.Errorf("%w: loopback-alias mode does not accept VNET endpoints", ErrInvalidParams)
		}
		parsed, err := netip.ParseAddr(params.IP4Addr)
		if err != nil || !parsed.Is4() {
			return nil, fmt.Errorf("%w: ip4.addr %q is not an IPv4 address", ErrInvalidParams, params.IP4Addr)
		}
		address = parsed
	case NetworkModeVNET:
		if len(params.Networks) == 0 {
			return nil, fmt.Errorf("%w: VNET mode requires at least one endpoint", ErrInvalidParams)
		}
		seen := make(map[string]bool, len(params.Networks))
		for _, endpoint := range params.Networks {
			if !validInterfaceName(endpoint.EpairJail) || !validInterfaceName(endpoint.EpairHost) {
				return nil, fmt.Errorf("%w: VNET endpoint epair names %q/%q are invalid",
					ErrInvalidParams, endpoint.EpairHost, endpoint.EpairJail)
			}
			if seen[endpoint.EpairJail] {
				return nil, fmt.Errorf("%w: duplicate VNET interface %q", ErrInvalidParams, endpoint.EpairJail)
			}
			seen[endpoint.EpairJail] = true
		}
	default:
		return nil, fmt.Errorf("%w: unknown network mode %q", ErrInvalidParams, networkMode)
	}
	if err := ValidateCapabilities(params.Capabilities); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidParams, err)
	}
	if !rulesetIDPattern.MatchString(params.DevfsRuleset) {
		return nil, fmt.Errorf("%w: devfs_ruleset %q must be a numeric ruleset id", ErrInvalidParams, params.DevfsRuleset)
	}

	mode := params.RuntimeMode
	if mode == "" {
		mode = RuntimeEntryPoint
	}
	var start string
	switch mode {
	case RuntimeEntryPoint:
		if _, err := RenderStartScriptWith(params.Command, params.Launch()); err != nil {
			return nil, err
		}
		// jail(8) waits for the start script, which daemonizes the command and
		// returns. The script records the command's exit status.
		start = "/bin/sh " + DefaultStartScript
	case RuntimeRunControl:
		if len(params.Command) != 0 {
			return nil, fmt.Errorf("%w: run-control does not accept a command", ErrInvalidParams)
		}
		start = "/bin/sh /etc/rc"
	default:
		return nil, fmt.Errorf("%w: unknown runtime mode %q", ErrInvalidParams, mode)
	}

	allow := make([]string, 0, len(params.Allow))
	seen := make(map[string]bool, len(params.Allow))
	for _, parameter := range params.Allow {
		if !allowedParameters[parameter] {
			return nil, fmt.Errorf("%w: unsupported allow parameter %q", ErrInvalidParams, parameter)
		}
		if seen[parameter] {
			continue
		}
		seen[parameter] = true
		allow = append(allow, parameter)
	}
	sort.Strings(allow)

	var config strings.Builder
	config.WriteString("# Generated by harry. Do not edit.\n\n")
	config.WriteString(params.Name + " {\n")
	fmt.Fprintf(&config, "\thost.hostname = %s;\n", quote(hostname))
	fmt.Fprintf(&config, "\tpath = %s;\n", quote(params.Path))
	if networkMode == NetworkModeVNET {
		config.WriteString("\tvnet;\n")
		for _, endpoint := range params.Networks {
			fmt.Fprintf(&config, "\tvnet.interface = %s;\n", quote(endpoint.EpairJail))
		}
	} else {
		fmt.Fprintf(&config, "\tip4.addr = %s;\n", quote(address.String()))
	}
	fmt.Fprintf(&config, "\tdevfs_ruleset = %s;\n", quote(params.DevfsRuleset))
	config.WriteString("\tmount.devfs;\n")
	for _, capability := range params.Capabilities {
		fmt.Fprintf(&config, "\t%s = %q;\n", capability, "new")
	}
	if mode == RuntimeRunControl {
		// /etc/rc exits after starting services; the jail must remain until
		// explicitly stopped. Entry-point jails stay alive while their
		// daemonized workload runs and disappear with its process tree.
		config.WriteString("\tpersist;\n")
	}
	for _, parameter := range allow {
		fmt.Fprintf(&config, "\tallow.%s = true;\n", parameter)
	}
	fmt.Fprintf(&config, "\texec.start = %s;\n", quote(start))
	fmt.Fprintf(&config, "\texec.stop = %s;\n", quote("/bin/sh /etc/rc.shutdown"))
	config.WriteString("}\n")
	return []byte(config.String()), nil
}

func validInterfaceName(name string) bool {
	return len(name) > 0 && len(name) <= 15 && interfacePattern.MatchString(name)
}

func quote(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	return `"` + escaped + `"`
}

func shellQuote(value string) string {
	return `'` + strings.ReplaceAll(value, `'`, `'\''`) + `'`
}

func shellQuoteAll(values []string) []string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = shellQuote(value)
	}
	return quoted
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}
