package command

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type commitService interface {
	Commit(ctx context.Context, options jailimage.CommitOptions) (jail.Image, error)
}

type diffService interface {
	Diff(ctx context.Context, jailID string) ([]jailimage.DiffEntry, error)
}

var commitFactory = func() (commitService, jailimage.CommitOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, jailimage.CommitOptions{}, err
	}
	hostRunner := runner.New()
	service := jailimage.New(state.New(cfg.DataDir), zfs.New(hostRunner), jail.New(hostRunner))
	return service, jailimage.CommitOptions{DatasetRoot: cfg.ZFS.Dataset}, nil
}

var diffFactory = func() (diffService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	hostRunner := runner.New()
	return jailimage.New(state.New(cfg.DataDir), zfs.New(hostRunner), jail.New(hostRunner)), nil
}

func diffColumns() []format.Column {
	return []format.Column{
		{Header: "PATH", Field: "path"},
		{Header: "KIND", Field: "kind"},
	}
}

func rejectCommitFlags(invoked *cobra.Command) error {
	supported := map[string]bool{"author": true, "change": true, "message": true, "pause": true}
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("commit: --%s is not supported", unsupported)
	}
	return nil
}

func rejectDiffFlags(invoked *cobra.Command) error {
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && flag.Name != "format" && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("diff: --%s is not supported", unsupported)
	}
	return nil
}

func runCommit(invoked *cobra.Command, args []string) error {
	if err := rejectCommitFlags(invoked); err != nil {
		return err
	}
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("commit requires a jail and optional repository[:tag]")
	}
	author, _ := invoked.Flags().GetString("author")
	message, _ := invoked.Flags().GetString("message")
	changes, _ := invoked.Flags().GetStringSlice("change")
	pause, _ := invoked.Flags().GetBool("pause")
	target := ""
	if len(args) == 2 {
		target = args[1]
	}
	service, options, err := commitFactory()
	if err != nil {
		return err
	}
	options.Jail = args[0]
	options.Tag = target
	options.Author = author
	options.Message = message
	options.Changes = changes
	options.Pause = pause
	record, err := service.Commit(invoked.Context(), options)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(invoked.OutOrStdout(), record.Identity)
	return err
}

func runDiff(invoked *cobra.Command, args []string) error {
	if err := rejectDiffFlags(invoked); err != nil {
		return err
	}
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("diff requires one jail")
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	service, err := diffFactory()
	if err != nil {
		return err
	}
	entries, err := service.Diff(invoked.Context(), args[0])
	if err != nil {
		return err
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, diffColumns(), entries)
}
