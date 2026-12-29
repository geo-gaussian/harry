package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

type buildOperations struct {
	datasets helper.ZFSManager
}

func newBuildOperations(datasets helper.ZFSManager) (*buildOperations, error) {
	if datasets == nil {
		return nil, errors.New("build handler requires a dataset manager")
	}
	return &buildOperations{datasets: datasets}, nil
}

func (o *buildOperations) Prepare(
	ctx context.Context, params helper.BuildPrepareParams,
) (helper.BuildPrepareResult, error) {
	workspace, err := build.PrepareWorkspace(ctx, o.datasets, build.WorkspaceRequest{
		DatasetRoot: params.DatasetRoot, ParentSnapshot: params.ParentSnapshot,
		BuildID: params.BuildID,
	})
	if err != nil {
		return helper.BuildPrepareResult{}, err
	}
	return helper.BuildPrepareResult{Dataset: workspace.Dataset, Mountpoint: workspace.Mountpoint}, nil
}

func (o *buildOperations) Apply(
	ctx context.Context, params helper.BuildApplyParams, stream helper.RequestStream, tempDir string,
) (helper.BuildApplyResult, error) {
	switch params.Kind {
	case "WORKDIR", "VOLUME":
		return o.applyDirectories(ctx, params)
	case "COPY", "ADD":
	default:
		return helper.BuildApplyResult{}, invalidBuildArgument("unsupported build apply kind")
	}
	mode := jailfile.Mode(params.Mode)
	if mode != jailfile.ModeDocker && mode != jailfile.ModeBSD {
		return helper.BuildApplyResult{}, invalidBuildArgument("build apply mode is invalid")
	}
	if stream == nil {
		return helper.BuildApplyResult{}, protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: "request stream is unavailable",
		}
	}
	manifest, err := decodeBuildManifest(stream.Reader(buildManifestStream, protocol.ChannelData))
	if err != nil {
		return helper.BuildApplyResult{}, err
	}
	mountpoint, err := o.workingRoot(ctx, params.Dataset)
	if err != nil {
		return helper.BuildApplyResult{}, err
	}
	cacheDir, err := os.MkdirTemp(tempDir, "harry-build-apply-*")
	if err != nil {
		return helper.BuildApplyResult{}, fmt.Errorf("creating build context cache: %w", err)
	}
	defer func() { _ = os.RemoveAll(cacheDir) }()
	reader, err := newStreamBuildContextReader(manifest, stream, cacheDir)
	if err != nil {
		return helper.BuildApplyResult{}, err
	}
	instruction := jailfile.Instruction{
		Kind: params.Kind, Line: params.Line, Args: params.Args,
		Modifiers: jailfile.Modifiers{
			Chown: params.Chown, Chmod: params.Chmod, Exclude: params.Exclude,
		},
	}
	options := build.ApplyOptions{
		Mode: mode, Profile: jailfile.ProfileFor(mode), DestinationRoot: mountpoint,
		WorkingDataset: params.Dataset, Passwd: manifest.Passwd, Group: manifest.Group,
	}
	var result build.ApplyResult
	if params.Kind == "COPY" {
		result, err = build.ApplyCopy(ctx, reader, instruction, options)
	} else {
		result, err = build.ApplyAdd(ctx, reader, instruction, options)
	}
	if err != nil {
		return helper.BuildApplyResult{}, err
	}
	return helper.BuildApplyResult{Digest: result.Digest, Warnings: result.Warnings}, nil
}

func (o *buildOperations) applyDirectories(
	ctx context.Context, params helper.BuildApplyParams,
) (helper.BuildApplyResult, error) {
	mountpoint, err := o.workingRoot(ctx, params.Dataset)
	if err != nil {
		return helper.BuildApplyResult{}, err
	}
	if err := build.ApplyDirectories(ctx, build.ApplyOptions{
		DestinationRoot: mountpoint, WorkingDataset: params.Dataset,
	}, params.Args); err != nil {
		return helper.BuildApplyResult{}, err
	}
	return helper.BuildApplyResult{}, nil
}

func (o *buildOperations) workingRoot(ctx context.Context, dataset string) (string, error) {
	if strings.TrimSpace(dataset) == "" {
		return "", invalidBuildArgument("working dataset is required")
	}
	mounted, err := o.datasets.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		return "", err
	}
	if mounted != "yes" {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeUnavailable, Message: "build workspace dataset is not mounted",
		}
	}
	mountpoint, err := o.datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil {
		return "", err
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" ||
		!filepath.IsAbs(mountpoint) {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeInvalidPath, Message: "build workspace mountpoint is unusable",
		}
	}
	return filepath.Clean(mountpoint), nil
}
