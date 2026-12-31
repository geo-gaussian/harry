package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	buildpkg "github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

type buildJailManager interface {
	Run(ctx context.Context, spec jail.BuildJailSpec) (jail.BuildJailResult, error)
	Remove(ctx context.Context, ref string) error
	Unmount(ctx context.Context, path string) error
}

type buildJailOperations struct {
	datasets   helper.ZFSManager
	jails      buildJailManager
	runtimeDir string
}

func newBuildJailOperations(
	datasets helper.ZFSManager, jails buildJailManager, runtimeDir string,
) (*buildJailOperations, error) {
	if datasets == nil || jails == nil {
		return nil, errors.New("build jail operations require dataset and jail managers")
	}
	if runtimeDir == "" || !filepath.IsAbs(runtimeDir) || filepath.Clean(runtimeDir) != runtimeDir {
		return nil, errors.New("build jail runtime directory is invalid")
	}
	return &buildJailOperations{datasets: datasets, jails: jails, runtimeDir: runtimeDir}, nil
}

func (o *buildJailOperations) Run(
	ctx context.Context, params helper.BuildRunParams,
) (helper.BuildRunResult, error) {
	if err := ctx.Err(); err != nil {
		return helper.BuildRunResult{}, err
	}
	if !buildpkg.ValidBuildID(params.BuildID) {
		return helper.BuildRunResult{}, invalidBuildArgument("build id is invalid")
	}
	mountpoint, err := (&buildOperations{datasets: o.datasets}).workingRoot(ctx, params.WorkingDataset)
	if err != nil {
		return helper.BuildRunResult{}, err
	}
	name := "hp-build-" + params.BuildID
	configPath := filepath.Join(o.runtimeDir, name+".conf")
	spec := jail.BuildJailSpec{
		ID: params.BuildID, Name: name, Path: mountpoint,
		WorkingDataset: params.WorkingDataset, DevfsRuleset: params.DevfsRuleset,
		ConfigPath: configPath, Address: params.Address, NetworkMode: params.NetworkMode,
		Networks: params.NetworkEndpoints, NetworkCIDR: params.NetworkCIDR,
		Command: params.Command, Env: params.Env, WorkDir: params.WorkDir,
		UserID: params.UserID, GroupID: params.GroupID, ResolverConfig: params.ResolverConfig,
	}
	result, runErr := o.jails.Run(ctx, spec)
	cleanupErr := o.cleanupJail(ctx, name, mountpoint, configPath)
	if runErr != nil || cleanupErr != nil {
		return helper.BuildRunResult{}, errors.Join(runErr, cleanupErr)
	}
	return helper.BuildRunResult{
		ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr,
	}, nil
}

func (o *buildJailOperations) cleanupJail(
	ctx context.Context, name, mountpoint, configPath string,
) error {
	cleanupCtx := context.WithoutCancel(ctx)
	failures := make([]error, 0)
	if err := o.jails.Remove(cleanupCtx, name); err != nil && !errors.Is(err, jail.ErrNotFound) {
		failures = append(failures, fmt.Errorf("removing build jail %s: %w", name, err))
	}
	if mountpoint != "" {
		_ = o.jails.Unmount(cleanupCtx, filepath.Join(mountpoint, "dev"))
	}
	if err := os.Remove(configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, fmt.Errorf("removing build jail config %s: %w", configPath, err))
	}
	return errors.Join(failures...)
}

func (o *buildJailOperations) Publish(
	ctx context.Context, params helper.BuildPublishParams,
) (helper.BuildPublishResult, error) {
	if err := ctx.Err(); err != nil {
		return helper.BuildPublishResult{}, err
	}
	result, err := buildpkg.PublishBuildLayer(ctx, o.datasets, buildpkg.PublishRequest{
		DatasetRoot: params.DatasetRoot, WorkingDataset: params.WorkingDataset,
		LayerIdentity: params.LayerIdentity, Parent: params.Parent, Mode: params.Mode,
	})
	if err != nil {
		return helper.BuildPublishResult{}, err
	}
	return helper.BuildPublishResult{
		LayerDataset: result.LayerDataset, Published: result.Published,
	}, nil
}

func (o *buildJailOperations) Cleanup(ctx context.Context, params helper.BuildCleanupParams) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !buildpkg.ValidBuildID(params.BuildID) {
		return invalidBuildArgument("build id is invalid")
	}
	cleanupCtx := context.WithoutCancel(ctx)
	failures := make([]error, 0)
	if params.LayerDataset != "" {
		if err := o.destroyDataset(cleanupCtx, params.LayerDataset); err != nil {
			failures = append(failures, fmt.Errorf(
				"destroying build layer dataset %s: %w", params.LayerDataset, err,
			))
		}
	}
	mountpoint := ""
	if params.WorkingDataset != "" {
		mountpoint = o.cleanupMountpoint(cleanupCtx, params.WorkingDataset)
		if err := o.destroyDataset(cleanupCtx, params.WorkingDataset); err != nil {
			failures = append(failures, fmt.Errorf(
				"destroying build working dataset %s: %w", params.WorkingDataset, err,
			))
		}
	}
	name := "hp-build-" + params.BuildID
	configPath := filepath.Join(o.runtimeDir, name+".conf")
	if err := o.cleanupJail(cleanupCtx, name, mountpoint, configPath); err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		return protocol.ErrorDetail{
			Code: protocol.CodeInternal, Message: errors.Join(failures...).Error(),
		}
	}
	return nil
}

func (o *buildJailOperations) destroyDataset(ctx context.Context, dataset string) error {
	return buildpkg.DestroyBuildDataset(ctx, o.datasets, dataset)
}

func (o *buildJailOperations) cleanupMountpoint(ctx context.Context, dataset string) string {
	value, err := o.datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil || value == "" || value == "none" || value == "legacy" ||
		!filepath.IsAbs(value) {
		return ""
	}
	return filepath.Clean(value)
}
