package command

import (
	"context"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry-potter/internal/config"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type copyService interface {
	Copy(ctx context.Context, src, dst string, options lifecycle.CopyOptions) error
}

type attachService interface {
	Attach(ctx context.Context, ref string, options lifecycle.AttachOptions) error
}

type topService interface {
	Top(ctx context.Context, ref string, args []string, w io.Writer) error
}

func newCopyService() (*lifecycle.CopyService, error) {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return nil, err
	}
	reconciler, err := reconcileFactory()
	if err != nil {
		return nil, err
	}
	return lifecycle.NewCopy(reconciler, zfs.New(runner.New()), state.New(cfg.DataDir)), nil
}

var copyFactory = func() (copyService, error) { return newCopyService() }
var attachFactory = func() (attachService, error) { return newLifecycleService() }
var topFactory = func() (topService, error) { return newLifecycleService() }

func runCopy(invoked *cobra.Command, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("cp: a source and destination are required")
	}
	archive, _ := invoked.Flags().GetBool("archive")
	followLink, _ := invoked.Flags().GetBool("follow-link")
	quiet, _ := invoked.Flags().GetBool("quiet")
	service, err := copyFactory()
	if err != nil {
		return err
	}
	return service.Copy(invoked.Context(), args[0], args[1], lifecycle.CopyOptions{
		Archive: archive, FollowLink: followLink, Quiet: quiet,
		Stdin: invoked.InOrStdin(), Stdout: invoked.OutOrStdout(),
	})
}

func runAttach(invoked *cobra.Command, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("attach: a jail is required")
	}
	detachKeys, _ := invoked.Flags().GetString("detach-keys")
	noStdin, _ := invoked.Flags().GetBool("no-stdin")
	sigProxy, _ := invoked.Flags().GetBool("sig-proxy")
	service, err := attachFactory()
	if err != nil {
		return err
	}
	return service.Attach(invoked.Context(), args[0], lifecycle.AttachOptions{
		DetachKeys: detachKeys, NoStdin: noStdin, SigProxy: sigProxy,
	})
}

func runTop(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("top: a jail is required")
	}
	service, err := topFactory()
	if err != nil {
		return err
	}
	return service.Top(invoked.Context(), args[0], args[1:], invoked.OutOrStdout())
}
