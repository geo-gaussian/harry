package command

import (
	"context"
	"fmt"
	"os/signal"
	"syscall"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/ops"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
)

type helperSetupService interface {
	Setup(ctx context.Context, options helper.BootstrapOptions) (helper.BootstrapReport, error)
}

type helperServeService interface {
	Run(ctx context.Context, configPath string) error
}

type helperRepairService interface {
	Run(ctx context.Context, options helper.RepairOptions) (helper.RepairReport, error)
}

var helperSetupFactory = func(cmd *cobra.Command) (helperSetupService, helper.BootstrapOptions, error) {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	yes, _ := cmd.Flags().GetBool("yes")
	hostRunner := runner.New()
	service := helper.NewBootstrap(
		hostRunner, zfs.New(hostRunner), newSetupConfirmer(cmd, dryRun), runningAsRoot,
	)
	return service, helper.BootstrapOptions{DryRun: dryRun, Yes: yes}, nil
}

var helperRepairFactory = func(cmd *cobra.Command) (helperRepairService, helper.RepairOptions, error) {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	yes, _ := cmd.Flags().GetBool("yes")
	values, _ := cmd.Flags().GetStringArray("transfer")
	transfers := make([]helper.OwnershipTransfer, 0, len(values))
	for _, value := range values {
		transfer, err := helper.ParseOwnershipTransfer(value)
		if err != nil {
			return nil, helper.RepairOptions{}, fmt.Errorf("helper repair: %w", err)
		}
		transfers = append(transfers, transfer)
	}
	service := helper.NewRepair(runner.New(), newSetupConfirmer(cmd, dryRun), runningAsRoot)
	return service, helper.RepairOptions{DryRun: dryRun, Yes: yes, Transfers: transfers}, nil
}

var (
	newHelperRegistry    = ops.NewRegistry
	newHelperHostHandler = func(r runner.CommandRunner) (*ops.HostHandler, error) {
		return ops.NewHostHandler(r)
	}
	newHelperZFSHandler = func(r runner.CommandRunner) (*ops.ZFSHandler, error) {
		return ops.NewZFSHandler(zfs.New(r))
	}
	newHelperImageHandler = func(r runner.CommandRunner) (*ops.ImageHandler, error) {
		return ops.NewImageHandler(r)
	}
	newHelperBuildHandler = func(r runner.CommandRunner) (*ops.BuildHandler, error) {
		return ops.NewBuildHandler(r)
	}
	newHelperBuildJailHandler = func(r runner.CommandRunner) (*ops.BuildJailHandler, error) {
		return ops.NewBuildJailHandler(r)
	}
	newHelperJailHandler = func(r runner.CommandRunner) (*ops.JailHandler, error) {
		return ops.NewJailHandler(r)
	}
	newHelperVolumeHandler = func(r runner.CommandRunner) (*ops.VolumeHandler, error) {
		return ops.NewVolumeHandler(r)
	}
	newHelperLimitsHandler = func(r runner.CommandRunner) (*ops.LimitsHandler, error) {
		return ops.NewLimitsHandler(r)
	}
	newHelperNetworkHandler = func(r runner.CommandRunner) (*ops.NetworkHandler, error) {
		return ops.NewNetworkHandler(r)
	}
	newHelperObserveHandler = func(r runner.CommandRunner) (*ops.ObserveHandler, error) {
		return ops.NewObserveHandler(r)
	}
)

func helperOperationBinder(commandRunner runner.CommandRunner) helper.OperationBinder {
	return func(policy *helper.Policy, state *helper.HelperState, dispatcher *helper.Dispatcher) error {
		framework, err := ops.NewFramework(state, policy)
		if err != nil {
			return err
		}
		registry, err := newHelperRegistry(framework)
		if err != nil {
			return err
		}
		hostHandler, err := newHelperHostHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := hostHandler.Register(registry); err != nil {
			return err
		}
		zfsHandler, err := newHelperZFSHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := zfsHandler.Register(registry); err != nil {
			return err
		}
		imageHandler, err := newHelperImageHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := imageHandler.Register(registry); err != nil {
			return err
		}
		buildHandler, err := newHelperBuildHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := buildHandler.Register(registry); err != nil {
			return err
		}
		buildJailHandler, err := newHelperBuildJailHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := buildJailHandler.Register(registry); err != nil {
			return err
		}
		jailHandler, err := newHelperJailHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := jailHandler.Register(registry); err != nil {
			return err
		}
		volumeHandler, err := newHelperVolumeHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := volumeHandler.Register(registry); err != nil {
			return err
		}
		limitsHandler, err := newHelperLimitsHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := limitsHandler.Register(registry); err != nil {
			return err
		}
		networkHandler, err := newHelperNetworkHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := networkHandler.Register(registry); err != nil {
			return err
		}
		observeHandler, err := newHelperObserveHandler(commandRunner)
		if err != nil {
			return err
		}
		if err := observeHandler.Register(registry); err != nil {
			return err
		}
		return registry.Bind(dispatcher)
	}
}

func defaultHelperServeService() helperServeService {
	return helper.NewService().WithOperations(helperOperationBinder(runner.New()))
}

var helperServeFactory = func(*cobra.Command) (helperServeService, string, error) {
	return defaultHelperServeService(), configFile, nil
}

func helperPreRun(cmd *cobra.Command, _ []string) error {
	initErr = nil
	if !isRoot() {
		return fmt.Errorf("%w: %s requires root", ErrRootRequired, cmd.CommandPath())
	}
	return nil
}

var helperCommand = &cobra.Command{
	Use:               "helper",
	Short:             "Bootstrap, repair and serve the narrow root potter helper",
	PersistentPreRunE: helperPreRun,
}

var helperSetupCommand = &cobra.Command{
	Use:   "setup",
	Short: "Install or repair the root potter helper service",
	Long: `Prepare the root-owned helper service installation.

The command validates and reports every change before applying it: group,
policy, state and runtime directories, managed datasets, rc.d service script
and enable flag, then starts or restarts the service. Existing valid policy
content is preserved. Pass --dry-run to report without applying; -y/--yes skips
interactive confirmation.`,
	Args: cobra.NoArgs,
	RunE: runHelperSetup,
}

var helperRepairCommand = &cobra.Command{
	Use:   "repair",
	Short: "Reconcile root helper state ownership leases and host resources",
	Long: `Reconcile the root helper state, ownership, leases, journals and managed
host resources with observed host facts. Ownership can be transferred explicitly
with repeatable --transfer KIND:ID=UID options; every applied transfer is audited.`,
	Args: cobra.NoArgs,
	RunE: runHelperRepair,
}

var helperServeCommand = &cobra.Command{
	Use:    "serve",
	Short:  "Run the foreground root potter helper service",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE:   runHelperServe,
}

func runHelperSetup(invoked *cobra.Command, _ []string) error {
	service, options, err := helperSetupFactory(invoked)
	if err != nil {
		return err
	}
	report, err := service.Setup(invoked.Context(), options)
	if err != nil {
		return err
	}
	if options.DryRun || options.Yes {
		renderSetupPlan(invoked.OutOrStdout(), report.Checks, report.Changes, report.Warnings, options.DryRun)
	}
	return nil
}

func runHelperRepair(invoked *cobra.Command, _ []string) error {
	service, options, err := helperRepairFactory(invoked)
	if err != nil {
		return err
	}
	report, err := service.Run(invoked.Context(), options)
	if err != nil {
		return err
	}
	if options.DryRun || options.Yes {
		renderSetupPlan(invoked.OutOrStdout(), report.Checks, report.Changes, report.Warnings, options.DryRun)
	}
	return nil
}

func runHelperServe(invoked *cobra.Command, _ []string) error {
	service, path, err := helperServeFactory(invoked)
	if err != nil {
		return err
	}
	parent := invoked.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := signal.NotifyContext(parent, syscall.SIGTERM)
	defer stop()
	return service.Run(ctx, path)
}

func init() {
	helperSetupCommand.Flags().Bool("dry-run", false, "Report every intended change without applying it")
	helperSetupCommand.Flags().BoolP("yes", "y", false, "Apply the planned changes without prompting")
	helperRepairCommand.Flags().Bool("dry-run", false, "Report every intended change without applying it")
	helperRepairCommand.Flags().BoolP("yes", "y", false, "Apply the planned changes without prompting")
	helperRepairCommand.Flags().StringArray("transfer", nil,
		"Transfer ownership as KIND:ID=UID (repeatable)")
	helperCommand.AddCommand(helperSetupCommand, helperRepairCommand, helperServeCommand)
	rootCommand.AddCommand(helperCommand)
}
