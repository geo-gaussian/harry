package command

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/build"
	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type buildService interface {
	Build(ctx context.Context, options build.Options) (build.Result, error)
}

type buildRequest struct {
	contextDir string
	filePath   string
	fileSet    bool
	tag        string
	noCache    bool
	discovery  jailfile.DiscoveryOptions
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
		"file": true, "tag": true, "no-cache": true,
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
	return buildRequest{
		contextDir: contextDir, filePath: filePath, fileSet: fileSet,
		tag: tags[0], noCache: noCache, discovery: discovery,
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
	return service, build.Options{
		ContextDir:   request.contextDir,
		FilePath:     request.filePath,
		FileSet:      request.fileSet,
		Tag:          request.tag,
		NoCache:      request.noCache,
		StrictDocker: request.discovery.StrictDocker,
		StrictBSD:    request.discovery.StrictBSD,
		DatasetRoot:  cfg.ZFS.Dataset,
		DataDir:      cfg.DataDir,
		Subnet:       cfg.Network.LoopbackSubnet,
		Loopback:     cfg.Network.LoopbackInterface,
		DevfsRuleset: ruleset,
		Progress:     cmd.ErrOrStderr(),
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
	renderBuildResult(invoked.OutOrStdout(), result)
	return nil
}

func renderBuildResult(output io.Writer, result build.Result) {
	fmt.Fprintln(output, jailfile.FormatSelection(result.Selection))
	deferred := 0
	for _, warning := range result.Warnings {
		if warning.Phase > 0 && warning.Line > 0 && warning.Directive != "" {
			fmt.Fprintf(output, "warning: line %d: %s is deferred to Phase %d and was skipped\n",
				warning.Line, warning.Directive, warning.Phase)
			deferred++
			continue
		}
		if warning.Line > 0 {
			fmt.Fprintf(output, "warning: line %d: %s\n", warning.Line, warning.Message)
			continue
		}
		fmt.Fprintf(output, "warning: %s\n", warning.Message)
	}
	if deferred > 0 {
		fmt.Fprintf(output, "warning: %d deferred directive(s) were skipped; the resulting image may differ from a Docker build\n", deferred)
	}
	fmt.Fprintf(output, "built %s\n", result.Identity)
}
