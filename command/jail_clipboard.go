package command

import (
	"context"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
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

var copyFactory = func() (copyService, error) { return newHelperCopyService() }
var attachFactory = func() (attachService, error) { return newHelperLifecycleService() }
var topFactory = func() (topService, error) { return newHelperLifecycleService() }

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
