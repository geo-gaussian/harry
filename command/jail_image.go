package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/state"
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

type exportService interface {
	Export(ctx context.Context, jailID string, w io.Writer) error
}

type importService interface {
	Import(ctx context.Context, options jailimage.ImportOptions) (jail.Image, error)
}

type exportFile interface {
	io.Writer
	Close() error
	Name() string
}

var (
	createExportTemp = func(dir, pattern string) (exportFile, error) {
		return os.CreateTemp(dir, pattern)
	}
	renameExportFile = os.Rename
)

var (
	newJailImageRemote = func(client *helper.Client) (jailimage.HelperRemote, error) {
		return helper.NewImageClient(client)
	}
	newJailImageService = func(
		store state.Store, remote jailimage.HelperRemote,
	) (jailimage.Service, error) {
		return jailimage.NewHelperService(store, remote)
	}
)

func jailImageHelperService(cfg *config.Config) (jailimage.Service, error) {
	client, err := newHelperClient()
	if err != nil {
		return nil, err
	}
	remote, err := newJailImageRemote(client)
	if err != nil {
		return nil, err
	}
	return newJailImageService(state.New(cfg.DataDir), remote)
}

var commitFactory = func() (commitService, jailimage.CommitOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, jailimage.CommitOptions{}, err
	}
	service, err := jailImageHelperService(cfg)
	if err != nil {
		return nil, jailimage.CommitOptions{}, err
	}
	return service, jailimage.CommitOptions{DatasetRoot: cfg.ZFS.Dataset}, nil
}

var diffFactory = func() (diffService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return jailImageHelperService(cfg)
}

var exportFactory = func() (exportService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	return jailImageHelperService(cfg)
}

var importFactory = func() (importService, jailimage.ImportOptions, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, jailimage.ImportOptions{}, err
	}
	service, err := jailImageHelperService(cfg)
	if err != nil {
		return nil, jailimage.ImportOptions{}, err
	}
	return service, jailimage.ImportOptions{DatasetRoot: cfg.ZFS.Dataset}, nil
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

func rejectExportFlags(invoked *cobra.Command) error {
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && flag.Name != "output" && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("export: --%s is not supported", unsupported)
	}
	return nil
}

func rejectImportFlags(invoked *cobra.Command) error {
	supported := map[string]bool{"change": true, "message": true}
	unsupported := ""
	invoked.Flags().Visit(func(flag *pflag.Flag) {
		if flag.Changed && !supported[flag.Name] && !globalFlag(flag.Name) && unsupported == "" {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("import: --%s is not supported in Phase 3", unsupported)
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

func runExport(invoked *cobra.Command, args []string) error {
	if err := rejectExportFlags(invoked); err != nil {
		return err
	}
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("export requires one jail")
	}
	output, _ := invoked.Flags().GetString("output")
	if invoked.Flags().Changed("output") && strings.TrimSpace(output) == "" {
		return fmt.Errorf("export: --output requires a path")
	}
	service, err := exportFactory()
	if err != nil {
		return err
	}
	if output == "" {
		return service.Export(invoked.Context(), args[0], invoked.OutOrStdout())
	}
	return writeExportFile(output, func(w io.Writer) error {
		return service.Export(invoked.Context(), args[0], w)
	})
}

func writeExportFile(path string, write func(io.Writer) error) error {
	temp, err := createExportTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temporary export file for %s: %w", path, err)
	}
	name := temp.Name()
	published := false
	defer func() {
		if !published {
			_ = temp.Close()
			_ = os.Remove(name)
		}
	}()
	if err := write(temp); err != nil {
		return fmt.Errorf("exporting to %s: %w", path, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("closing temporary export file for %s: %w", path, err)
	}
	if err := renameExportFile(name, path); err != nil {
		return fmt.Errorf("publishing export file %s: %w", path, err)
	}
	published = true
	return nil
}

func runImport(invoked *cobra.Command, args []string) error {
	if err := rejectImportFlags(invoked); err != nil {
		return err
	}
	if len(args) < 1 || len(args) > 2 || args[0] == "" {
		return fmt.Errorf("import requires a local archive or - and an optional repository[:tag]")
	}
	message, _ := invoked.Flags().GetString("message")
	changes, _ := invoked.Flags().GetStringSlice("change")
	service, options, err := importFactory()
	if err != nil {
		return err
	}
	options.Source = args[0]
	if len(args) == 2 {
		options.Tag = args[1]
	}
	options.Message = message
	options.Changes = changes
	options.Stdin = invoked.InOrStdin()
	record, err := service.Import(invoked.Context(), options)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(invoked.OutOrStdout(), record.Identity)
	return err
}
