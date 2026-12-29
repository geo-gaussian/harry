package ops

import (
	"context"
	"io"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/lifecycle"
)

func (o *jailOperations) CopyIn(
	ctx context.Context, params helper.JailCopyParams, archive io.Reader,
	fallbackUID, fallbackGID int,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mountpoint, err := o.datasetMountpoint(ctx, params.Dataset)
	if err != nil {
		return err
	}
	dest := joinJailCopyPath(mountpoint, params.Path)
	if params.Stream {
		return lifecycle.ReadStreamArchive(
			mountpoint, dest, params.Archive, fallbackUID, fallbackGID, archive,
		)
	}
	return lifecycle.ReadTreeArchive(
		mountpoint, dest, params.BaseName, true, params.Archive, fallbackUID, fallbackGID, archive,
	)
}

func (o *jailOperations) CopyOut(
	ctx context.Context, params helper.JailCopyParams, archive io.Writer,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mountpoint, err := o.datasetMountpoint(ctx, params.Dataset)
	if err != nil {
		return err
	}
	source := joinJailCopyPath(mountpoint, params.Path)
	if params.Stream {
		return lifecycle.WriteStreamArchive(
			mountpoint, source, params.Path, params.FollowLink, archive,
		)
	}
	return lifecycle.WriteTreeArchive(mountpoint, source, true, params.FollowLink, archive)
}

func joinJailCopyPath(root, jailPath string) string {
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(jailPath, "/")))
}
