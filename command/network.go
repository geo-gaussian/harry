package command

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/spf13/cobra"
)

var networkCommand = &cobra.Command{
	Use:     "network",
	Short:   "Manage networks",
	Aliases: []string{"net"},
}

// ── subcommands ──────────────────────────────────────────────────────────────

var networkConnectCommand = &cobra.Command{
	Use:   "connect [OPTIONS] NETWORK JAIL",
	Short: "Connect a jail to a network",
	Args:  cobra.ExactArgs(2),
	RunE:  runNetworkConnect,
}

var networkCreateCommand = &cobra.Command{
	Use:   "create [OPTIONS] NETWORK",
	Short: "Create a network",
	Args:  cobra.ExactArgs(1),
	RunE:  runNetworkCreate,
}

var networkDisconnectCommand = &cobra.Command{
	Use:   "disconnect [OPTIONS] NETWORK JAIL",
	Short: "Disconnect a jail from a network",
	Args:  cobra.ExactArgs(2),
	RunE:  runNetworkDisconnect,
}

var networkInspectCommand = &cobra.Command{
	Use:   "inspect [OPTIONS] NETWORK [NETWORK...]",
	Short: "Display detailed information on one or more networks",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runNetworkInspect,
}

var networkListCommand = &cobra.Command{
	Use:     "ls [OPTIONS]",
	Aliases: []string{"list"},
	Short:   "List networks",
	Args:    cobra.NoArgs,
	RunE:    runNetworkList,
}

var networkPruneCommand = &cobra.Command{
	Use:   "prune [OPTIONS]",
	Short: "Remove all unused networks",
	Args:  cobra.NoArgs,
	RunE:  runNetworkPrune,
}

var networkRemoveCommand = &cobra.Command{
	Use:     "rm [OPTIONS] NETWORK [NETWORK...]",
	Aliases: []string{"remove"},
	Short:   "Remove one or more networks",
	Args:    cobra.MinimumNArgs(1),
	RunE:    runNetworkRemove,
}

// ── flag helpers (shared with top-level shorthands) ──────────────────────────

func addNetworkListFlags(target *cobra.Command) {
	target.Flags().StringP("filter", "f", "", "Provide filter values (e.g. 'driver=bridge')")
	target.Flags().String("format", "", "Format output using a custom template")
	target.Flags().Bool("no-trunc", false, "Do not truncate the output")
	target.Flags().BoolP("quiet", "q", false, "Only display network IDs")
}

func init() {
	networkConnectCommand.Flags().StringSlice("alias", nil, "Add network-scoped alias for the jail")
	networkConnectCommand.Flags().String("ip", "", "IPv4 address")
	networkConnectCommand.Flags().String("ip6", "", "IPv6 address")
	networkConnectCommand.Flags().StringSlice("link", nil, "Add link to another jail")
	networkConnectCommand.Flags().StringSlice("link-local-ip", nil, "Add a link-local address for the jail")

	networkCreateCommand.Flags().StringP("driver", "d", "bridge", "Driver to manage the Network (bridge)")
	networkCreateCommand.Flags().StringSlice("gateway", nil, "IPv4 or IPv6 gateway for the master subnet")
	networkCreateCommand.Flags().Bool("ingress", false, "Create swarm routing-mesh network")
	networkCreateCommand.Flags().Bool("internal", false, "Restrict external access to the network")
	networkCreateCommand.Flags().StringSlice("ip-range", nil, "Allocate jail IP from a sub-range")
	networkCreateCommand.Flags().StringToString("ipam-opt", nil, "Set IPAM driver specific options")
	networkCreateCommand.Flags().Bool("ipv6", false, "Enable IPv6 networking")
	networkCreateCommand.Flags().StringSlice("label", nil, "Set metadata on a network")
	networkCreateCommand.Flags().StringToString("opt", nil, "Set driver specific options")
	networkCreateCommand.Flags().String("scope", "", "Control the network's scope")
	networkCreateCommand.Flags().StringSlice("subnet", nil, "Subnet in CIDR format (e.g. 10.0.0.0/24)")

	networkDisconnectCommand.Flags().BoolP("force", "f", false, "Force the jail to disconnect from a network")

	networkInspectCommand.Flags().StringP("format", "f", "", "Format output using a custom template")
	networkInspectCommand.Flags().Bool("verbose", false, "Show detailed information about network resources")

	addNetworkListFlags(networkListCommand)

	networkPruneCommand.Flags().String("filter", "", "Provide filter values (e.g. 'label=k=v')")
	networkPruneCommand.Flags().BoolP("force", "f", false, "Do not prompt for confirmation")
	networkRemoveCommand.Flags().BoolP("force", "f", false, "Force removal of one or more networks")

	networkCommand.AddCommand(
		networkConnectCommand,
		networkCreateCommand,
		networkDisconnectCommand,
		networkInspectCommand,
		networkListCommand,
		networkPruneCommand,
		networkRemoveCommand,
	)
	rootCommand.AddCommand(networkCommand)
}

const defaultNetworkName = "harry"

var networkRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

type networkMembershipService interface {
	ConnectNetwork(
		ctx context.Context, ref, network string, options lifecycle.NetworkConnectOptions,
	) (jail.Jail, error)
	DisconnectNetwork(
		ctx context.Context, ref, network string, force bool,
	) (jail.Jail, error)
}

var networkMembershipFactory = func() (networkMembershipService, error) {
	service, _, err := helperLifecycleRunner(true)
	if err != nil {
		return nil, err
	}
	return service, nil
}

func runNetworkConnect(invoked *cobra.Command, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("network connect requires a network and a jail")
	}
	if err := rejectNetworkConnectFlags(invoked); err != nil {
		return err
	}
	if err := validateNetworkRef(args[0]); err != nil {
		return err
	}
	ip, _ := invoked.Flags().GetString("ip")
	if err := validateNetworkAddress(ip); err != nil {
		return err
	}
	aliases, _ := invoked.Flags().GetStringSlice("alias")
	if err := validateNetworkAliases(aliases); err != nil {
		return err
	}
	service, err := networkMembershipFactory()
	if err != nil {
		return err
	}
	_, err = service.ConnectNetwork(invoked.Context(), args[1], args[0],
		lifecycle.NetworkConnectOptions{IPAddress: ip, Aliases: aliases})
	return err
}

func runNetworkDisconnect(invoked *cobra.Command, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("network disconnect requires a network and a jail")
	}
	if err := validateNetworkRef(args[0]); err != nil {
		return err
	}
	force, _ := invoked.Flags().GetBool("force")
	service, err := networkMembershipFactory()
	if err != nil {
		return err
	}
	_, err = service.DisconnectNetwork(invoked.Context(), args[1], args[0], force)
	return err
}

func rejectNetworkConnectFlags(invoked *cobra.Command) error {
	for _, name := range []string{"ip6", "link", "link-local-ip"} {
		if invoked.Flags().Changed(name) {
			return fmt.Errorf("%w: --%s is not supported", vnet.ErrUnsupportedOption, name)
		}
	}
	return nil
}

func parseRunNetworks(
	invoked *cobra.Command, ip string,
) ([]lifecycle.NetworkSpec, []string, error) {
	names, _ := invoked.Flags().GetStringSlice("network")
	if !invoked.Flags().Changed("network") {
		names = []string{defaultNetworkName}
	} else if len(names) == 0 {
		return nil, nil, fmt.Errorf("%w: --network requires a network name", lifecycle.ErrInvalidOptions)
	}
	specs := make([]lifecycle.NetworkSpec, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if err := validateNetworkRef(name); err != nil {
			return nil, nil, err
		}
		if seen[name] {
			return nil, nil, fmt.Errorf("%w: network %q is selected more than once",
				lifecycle.ErrInvalidOptions, name)
		}
		seen[name] = true
		specs = append(specs, lifecycle.NetworkSpec{Name: name})
	}
	if ip != "" {
		if len(specs) != 1 {
			return nil, nil, fmt.Errorf("%w: --ip requires exactly one network", lifecycle.ErrInvalidOptions)
		}
		if err := validateNetworkAddress(ip); err != nil {
			return nil, nil, err
		}
	}
	aliases, _ := invoked.Flags().GetStringSlice("network-alias")
	if err := validateNetworkAliases(aliases); err != nil {
		return nil, nil, err
	}
	return specs, aliases, nil
}

func validateNetworkAddress(value string) error {
	if value == "" {
		return nil
	}
	address, err := netip.ParseAddr(value)
	if err != nil || !address.Is4() || address.String() != value {
		return fmt.Errorf("%w: network address %q is not a canonical IPv4 address",
			lifecycle.ErrInvalidOptions, value)
	}
	return nil
}

func validateNetworkRef(value string) error {
	if len(value) == 0 || len(value) > 64 || !networkRefPattern.MatchString(value) {
		return fmt.Errorf("%w: network reference %q is invalid", lifecycle.ErrInvalidOptions, value)
	}
	return nil
}

func validateNetworkAliases(values []string) error {
	seen := make(map[string]bool, len(values))
	for _, alias := range values {
		if len(alias) == 0 || len(alias) > 63 || !networkRefPattern.MatchString(alias) {
			return fmt.Errorf("%w: network alias %q is invalid", lifecycle.ErrInvalidOptions, alias)
		}
		if seen[alias] {
			return fmt.Errorf("%w: duplicate network alias %q", lifecycle.ErrInvalidOptions, alias)
		}
		seen[alias] = true
	}
	return nil
}
