package lifecycle

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// ErrInvalidPortBinding reports a malformed or duplicated publish value.
var ErrInvalidPortBinding = errors.New("invalid port binding")

// ParsePublish parses repeated -p values into port bindings.
func ParsePublish(values []string) ([]jail.PortBinding, error) {
	bindings := make([]jail.PortBinding, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		binding, err := ParsePortBinding(value)
		if err != nil {
			return nil, err
		}
		key := portBindingKey(binding)
		if seen[key] {
			return nil, fmt.Errorf("%w: %q repeats %s:%s/%s",
				ErrInvalidPortBinding, value, binding.HostIP, binding.HostPort, binding.Protocol)
		}
		seen[key] = true
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// ParsePortBinding parses [host_ip:]host_port:jail_port[/protocol]. The host
// address defaults to 0.0.0.0 and the protocol to tcp.
func ParsePortBinding(value string) (jail.PortBinding, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return jail.PortBinding{}, fmt.Errorf("%w: empty value", ErrInvalidPortBinding)
	}

	spec, protocol, hasProtocol := strings.Cut(value, "/")
	if hasProtocol {
		protocol = strings.ToLower(strings.TrimSpace(protocol))
		if protocol != "tcp" && protocol != "udp" {
			return jail.PortBinding{}, fmt.Errorf("%w: %q has an unsupported protocol %q",
				ErrInvalidPortBinding, value, protocol)
		}
	} else {
		protocol = "tcp"
	}
	if strings.TrimSpace(spec) == "" {
		return jail.PortBinding{}, fmt.Errorf("%w: %q has no ports", ErrInvalidPortBinding, value)
	}

	parts := strings.Split(spec, ":")
	var hostIP, hostPort, jailPort string
	switch len(parts) {
	case 2:
		hostIP, hostPort, jailPort = "0.0.0.0", parts[0], parts[1]
	case 3:
		hostIP, hostPort, jailPort = parts[0], parts[1], parts[2]
	default:
		return jail.PortBinding{}, fmt.Errorf("%w: %q must be [host_ip:]host_port:jail_port[/protocol]",
			ErrInvalidPortBinding, value)
	}

	hostIP = strings.TrimSpace(hostIP)
	if hostIP == "" {
		return jail.PortBinding{}, fmt.Errorf("%w: %q has an empty host address", ErrInvalidPortBinding, value)
	}
	address, err := netip.ParseAddr(hostIP)
	if err != nil || !address.Is4() {
		return jail.PortBinding{}, fmt.Errorf("%w: %q has an invalid IPv4 host address %q",
			ErrInvalidPortBinding, value, hostIP)
	}

	host, err := publishPort(hostPort)
	if err != nil {
		return jail.PortBinding{}, fmt.Errorf("%w: %q host port: %v", ErrInvalidPortBinding, value, err)
	}
	container, err := publishPort(jailPort)
	if err != nil {
		return jail.PortBinding{}, fmt.Errorf("%w: %q jail port: %v", ErrInvalidPortBinding, value, err)
	}

	return jail.PortBinding{
		HostIP:   address.String(),
		HostPort: strconv.Itoa(host),
		JailPort: strconv.Itoa(container),
		Protocol: protocol,
	}, nil
}

func publishPort(value string) (int, error) {
	value = strings.TrimSpace(value)
	if !numeric(value) {
		return 0, fmt.Errorf("%q is not a number", value)
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("%q is outside 1..65535", value)
	}
	return port, nil
}

func portBindingKey(binding jail.PortBinding) string {
	return binding.HostIP + "/" + binding.HostPort + "/" + binding.Protocol
}
