package command

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type buildService interface {
	Build(ctx context.Context, options build.Options) (build.Result, error)
}

type buildRequest struct {
	contextDir    string
	filePath      string
	fileSet       bool
	tag           string
	noCache       bool
	quiet         bool
	keepRunOutput bool
	progress      build.ProgressMode
	discovery     jailfile.DiscoveryOptions
}

// buildModeOptions extracts and validates the Phase 2 build-file mode flags.
// Rejecting mutually exclusive flags happens before any file read or
// host/state mutation.
func buildModeOptions(invoked *cobra.Command) (jailfile.DiscoveryOptions, error) {
	strictDocker, _ := invoked.Flags().GetBool("strict-docker-mode")
	strictBSD, _ := invoked.Flags().GetBool("strict-bsd-mode")
	if err := jailfile.ValidateFlags(strictDocker, strictBSD); err != nil {
		return jailfile.DiscoveryOptions{}, fmt.Errorf("build: %w", err)
	}
	return jailfile.DiscoveryOptions{
		StrictDocker: strictDocker,
		StrictBSD:    strictBSD,
	}, nil
}

func rejectBuildFlags(invoked *cobra.Command) error {
	supported := map[string]bool{
		"file": true, "tag": true, "no-cache": true, "quiet": true,
		"keep-run-output": true, "progress": true,
		"strict-docker-mode": true, "strict-bsd-mode": true,
	}
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("build: --%s is not supported in Phase 2", unsupported)
	}
	return nil
}

func parseBuildRequest(invoked *cobra.Command, args []string) (buildRequest, error) {
	discovery, err := buildModeOptions(invoked)
	if err != nil {
		return buildRequest{}, err
	}
	if err := rejectBuildFlags(invoked); err != nil {
		return buildRequest{}, err
	}
	if len(args) > 1 {
		return buildRequest{}, fmt.Errorf("build: accepts at most one local context path")
	}
	contextDir := "."
	if len(args) == 1 {
		contextDir = args[0]
	}
	if contextDir == "-" {
		return buildRequest{}, fmt.Errorf("build: stdin contexts are not supported")
	}
	lowered := strings.ToLower(contextDir)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "git@") {
		return buildRequest{}, fmt.Errorf("build: URL contexts are not supported")
	}
	filePath, _ := invoked.Flags().GetString("file")
	fileSet := invoked.Flags().Changed("file")
	if fileSet && filePath == "" {
		return buildRequest{}, fmt.Errorf("build: --file requires a path")
	}
	tags, _ := invoked.Flags().GetStringArray("tag")
	if len(tags) != 1 || strings.TrimSpace(tags[0]) == "" {
		return buildRequest{}, fmt.Errorf("build: exactly one --tag is required")
	}
	noCache, _ := invoked.Flags().GetBool("no-cache")
	quiet, _ := invoked.Flags().GetBool("quiet")
	keepRunOutput, _ := invoked.Flags().GetBool("keep-run-output")
	progressValue, _ := invoked.Flags().GetString("progress")
	progress, err := build.ParseProgressMode(progressValue)
	if err != nil {
		return buildRequest{}, fmt.Errorf("build: %w", err)
	}
	return buildRequest{
		contextDir: contextDir, filePath: filePath, fileSet: fileSet,
		tag: tags[0], noCache: noCache, quiet: quiet, keepRunOutput: keepRunOutput,
		progress: progress, discovery: discovery,
	}, nil
}

// buildFactory is a seam so command tests never touch the host.
var buildFactory = func(cmd *cobra.Command, request buildRequest) (buildService, build.Options, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, build.Options{}, err
	}
	ruleset, err := devfsRulesetFactory()
	if err != nil {
		return nil, build.Options{}, err
	}
	hostRunner := runner.New()
	store := state.New(cfg.DataDir)
	addresses := network.NewLoopback(hostRunner)
	service := build.NewEngine(store, zfs.New(hostRunner), nil, jail.New(hostRunner)).
		WithAddressLeases(lifecycle.NewBuildAddressLease(
			store, addresses, cfg.Network.LoopbackInterface, cfg.Network.LoopbackSubnet))
	progressMode := request.progress
	if progressMode == "" {
		progressMode = build.ProgressModeAuto
	}
	return service, build.Options{
		ContextDir:       request.contextDir,
		FilePath:         request.filePath,
		FileSet:          request.fileSet,
		Tag:              request.tag,
		NoCache:          request.noCache,
		StrictDocker:     request.discovery.StrictDocker,
		StrictBSD:        request.discovery.StrictBSD,
		DatasetRoot:      cfg.ZFS.Dataset,
		DataDir:          cfg.DataDir,
		Subnet:           cfg.Network.LoopbackSubnet,
		Loopback:         cfg.Network.LoopbackInterface,
		DevfsRuleset:     ruleset,
		Progress:         cmd.OutOrStdout(),
		ProgressMode:     progressMode,
		ProgressTerminal: stdoutIsTerminal(),
		Quiet:            request.quiet,
		KeepRunOutput:    request.keepRunOutput,
	}, nil
}

func runBuild(invoked *cobra.Command, args []string) error {
	request, err := parseBuildRequest(invoked, args)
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
	service, options, err := buildFactory(invoked, request)
	if err != nil {
		return err
	}
	result, err := service.Build(invoked.Context(), options)
	if err != nil {
		return err
	}
	return renderBuildResult(invoked.OutOrStdout(), result, buildRenderSettings{
		mode: request.progress, terminal: stdoutIsTerminal(), quiet: request.quiet,
	})
}

type buildRenderSettings struct {
	mode     build.ProgressMode
	terminal bool
	quiet    bool
}

func renderBuildResult(output io.Writer, result build.Result, settings ...buildRenderSettings) error {
	if result.ProgressStreamed {
		return nil
	}
	value := buildRenderSettings{}
	if len(settings) > 0 {
		value = settings[0]
	}
	return build.RenderResult(output, result, value.mode, value.terminal, value.quiet)
}
