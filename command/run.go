package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// runService is the part of lifecycle.Runner the command needs.
type runService interface {
	Run(ctx context.Context, ref string, options lifecycle.RunOptions) (jail.Jail, error)
}

// devfsRulesetFactory is a seam so command tests never read /etc/devfs.rules.
var devfsRulesetFactory = func() (string, error) {
	return host.DevfsRulesetNumber(host.DevfsRulesPath)
}

// runFactory is a seam so command tests never touch the host.
var runFactory = func() (runService, lifecycle.RunOptions, error) {
	return helperLifecycleRunner(false)
}

func runJail(invoked *cobra.Command, args []string) error {
	if err := rejectRunFlags(invoked); err != nil {
		return err
	}
	detach, _ := invoked.Flags().GetBool("detach")
	tty, _ := invoked.Flags().GetBool("tty")
	if tty && !stdinIsTerminal() {
		return fmt.Errorf("run: --tty requires a terminal")
	}
	if len(args) == 0 {
		return fmt.Errorf("run: an image is required")
	}

	runtimeFlag, _ := invoked.Flags().GetString("runtime")
	mode, err := runtimeMode(runtimeFlag)
	if err != nil {
		return err
	}
	if !detach && mode == jail.RuntimeRunControl {
		return fmt.Errorf("run: attached mode requires the entry-point runtime")
	}
	capabilities, err := readCapabilities(invoked)
	if err != nil {
		return err
	}
	name, _ := invoked.Flags().GetString("name")
	hostname, _ := invoked.Flags().GetString("hostname")
	ip, _ := invoked.Flags().GetString("ip")
	networks, networkAliases, err := parseRunNetworks(invoked, ip)
	if err != nil {
		return err
	}
	publish, _ := invoked.Flags().GetStringSlice("publish")
	volumes, _ := invoked.Flags().GetStringSlice("volume")
	volumesFrom, _ := invoked.Flags().GetStringSlice("volumes-from")
	resources, err := readResourceFlags(invoked)
	if err != nil {
		return err
	}
	restart, err := readRestartFlag(invoked)
	if err != nil {
		return err
	}

	reconciler, err := reconcileFactory()
	if err != nil {
		return err
	}
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}

	service, options, err := runFactory()
	if err != nil {
		return err
	}
	options.Name = name
	options.Hostname = hostname
	options.IP = ip
	options.Networks = networks
	options.NetworkAliases = networkAliases
	options.Publish = publish
	options.Volumes = volumes
	options.VolumesFrom = volumesFrom
	options.Resources = resources
	options.RestartPolicy = restart
	options.Capabilities = capabilities
	options.Attach = !detach
	options.RuntimeMode = mode
	options.Command = args[1:]

	record, err := service.Run(invoked.Context(), args[0], options)
	if err != nil {
		return err
	}
	if !detach {
		if record.ExitCode != nil && *record.ExitCode != 0 {
			return &exitStatusError{code: *record.ExitCode}
		}
		return nil
	}
	// A short-lived entry-point command may have exited before the start
	// returned. Reconcile once so its exit status is recorded immediately.
	if _, err := reconciler.Reconcile(invoked.Context()); err != nil {
		return fmt.Errorf("reconciling state: %w", err)
	}
	fmt.Fprintln(invoked.OutOrStdout(), record.ID)
	return nil
}

func rejectRunFlags(invoked *cobra.Command) error {
	supported := map[string]bool{
		"detach":        true,
		"interactive":   true,
		"hostname":      true,
		"name":          true,
		"ip":            true,
		"network":       true,
		"network-alias": true,
		"publish":       true,
		"runtime":       true,
		"tty":           true,
		"cpus":          true,
		"cpuset-cpus":   true,
		"memory":        true,
		"memory-swap":   true,
		"pids-limit":    true,
		"restart":       true,
		"cap-add":       true,
		"cap-drop":      true,
	}
	supported["volume"], supported["volumes-from"] = true, true
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("run: --%s is not supported", unsupported)
	}
	return nil
}

func runtimeMode(value string) (jail.RuntimeMode, error) {
	switch strings.ToLower(value) {
	case "", "ep", "entry-point":
		return jail.RuntimeEntryPoint, nil
	case "rc", "run-control", "run-commands":
		return jail.RuntimeRunControl, nil
	default:
		return "", fmt.Errorf("%w: unknown runtime mode %q", lifecycle.ErrInvalidOptions, value)
	}
}
