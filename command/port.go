package command

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type portOutputRecord struct {
	HostIP   string `json:"host_ip"`
	HostPort string `json:"host_port"`
	JailPort string `json:"jail_port"`
	Protocol string `json:"protocol"`
}

type portService interface {
	List(ctx context.Context, ref string) ([]portOutputRecord, error)
}

// portFactory is a seam so command tests never touch host state.
var portFactory = func() (portService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return &statePortService{store: state.New(cfg.DataDir)}, nil
}

var errPortJailAmbiguous = errors.New("jail reference is ambiguous")

type statePortService struct {
	store state.Store
}

func (s *statePortService) List(ctx context.Context, ref string) ([]portOutputRecord, error) {
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}
	matches := make([]jail.Jail, 0, 1)
	for _, record := range file.Jails {
		if record.ID == ref || record.Name == ref {
			matches = append(matches, record)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("%w: %s", lifecycle.ErrJailNotFound, ref)
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%w: %s", errPortJailAmbiguous, ref)
	}
	outputs := make([]portOutputRecord, 0, len(matches[0].Ports))
	for _, binding := range matches[0].Ports {
		hostIP := binding.HostIP
		if hostIP == "" {
			hostIP = "0.0.0.0"
		}
		protocol := strings.ToLower(binding.Protocol)
		if protocol == "" {
			protocol = "tcp"
		}
		outputs = append(outputs, portOutputRecord{
			HostIP: hostIP, HostPort: binding.HostPort, JailPort: binding.JailPort, Protocol: protocol,
		})
	}
	sort.Slice(outputs, func(i, j int) bool {
		left, right := outputs[i], outputs[j]
		if left.Protocol != right.Protocol {
			return left.Protocol < right.Protocol
		}
		leftPort, rightPort := portNumber(left.JailPort), portNumber(right.JailPort)
		if leftPort != rightPort {
			return leftPort < rightPort
		}
		if left.HostIP != right.HostIP {
			return left.HostIP < right.HostIP
		}
		return portNumber(left.HostPort) < portNumber(right.HostPort)
	})
	return outputs, nil
}

func portNumber(value string) int {
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return number
}

func parsePrivatePort(value string) (string, string, error) {
	if strings.TrimSpace(value) == "" {
		return "", "", fmt.Errorf("private port is required")
	}
	portPart, protocol, hasProtocol := strings.Cut(strings.TrimSpace(value), "/")
	if hasProtocol {
		protocol = strings.ToLower(strings.TrimSpace(protocol))
		if protocol != "tcp" && protocol != "udp" {
			return "", "", fmt.Errorf("unsupported port protocol %q", protocol)
		}
	} else {
		protocol = "tcp"
	}
	port, err := strconv.Atoi(portPart)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portPart {
		return "", "", fmt.Errorf("invalid private port %q", value)
	}
	return strconv.Itoa(port), protocol, nil
}

func runPort(invoked *cobra.Command, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("port requires a jail and optional private port")
	}
	filterPort, filterProtocol := "", ""
	if len(args) == 2 {
		var err error
		filterPort, filterProtocol, err = parsePrivatePort(args[1])
		if err != nil {
			return fmt.Errorf("port: %w", err)
		}
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	service, err := portFactory()
	if err != nil {
		return err
	}
	outputs, err := service.List(invoked.Context(), args[0])
	if err != nil {
		return err
	}
	if filterPort != "" {
		filtered := make([]portOutputRecord, 0, len(outputs))
		for _, output := range outputs {
			if output.JailPort == filterPort && output.Protocol == filterProtocol {
				filtered = append(filtered, output)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("no port mapping for private port %s/%s", filterPort, filterProtocol)
		}
		outputs = filtered
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, portListColumns(), outputs)
}
