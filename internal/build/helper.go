package build

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// WorkspaceRequest identifies a managed build working tree to prepare.
type WorkspaceRequest struct {
	DatasetRoot    string
	ParentSnapshot string
	BuildID        string
}

// Workspace reports the prepared managed dataset and its mountpoint.
type Workspace struct {
	Dataset    string
	Mountpoint string
}

// WorkspaceService prepares a confined build working tree through a helper.
type WorkspaceService interface {
	PrepareWorkspace(ctx context.Context, request WorkspaceRequest) (Workspace, error)
}

// ApplyService performs build filesystem mutations through a helper.
type ApplyService interface {
	ApplyCopy(
		ctx context.Context, reader ContextReader, instruction jailfile.Instruction,
		options ApplyOptions,
	) (ApplyResult, error)
	ApplyAdd(
		ctx context.Context, reader ContextReader, instruction jailfile.Instruction,
		options ApplyOptions,
	) (ApplyResult, error)
	EnsureDirectories(ctx context.Context, options ApplyOptions, paths []string) error
}

// ValidBuildID reports whether id is a canonical build identifier.
func ValidBuildID(id string) bool {
	return buildIDPattern.MatchString(id)
}

// PrepareWorkspace prepares the build dataset roots, clones the parent
// snapshot into the working dataset, mounts it and returns its mountpoint.
func PrepareWorkspace(
	ctx context.Context, datasets zfs.Manager, request WorkspaceRequest,
) (Workspace, error) {
	if err := ctx.Err(); err != nil {
		return Workspace{}, err
	}
	if datasets == nil {
		return Workspace{}, fmt.Errorf("build workspace requires a dataset manager")
	}
	root := strings.TrimRight(request.DatasetRoot, "/")
	if root == "" {
		return Workspace{}, fmt.Errorf("build dataset root is empty")
	}
	if !ValidBuildID(request.BuildID) {
		return Workspace{}, fmt.Errorf("build id %q is invalid", request.BuildID)
	}
	parentDataset, parentSnapshot, found := strings.Cut(request.ParentSnapshot, "@")
	if !found || parentDataset == "" || parentSnapshot == "" ||
		strings.Contains(parentSnapshot, "@") {
		return Workspace{}, fmt.Errorf("parent snapshot %q is invalid", request.ParentSnapshot)
	}
	_, buildRoot, err := prepareBuildDatasets(ctx, datasets, root)
	if err != nil {
		return Workspace{}, err
	}
	workDataset := buildRoot + "/" + request.BuildID
	publisher := newZFSLayerPublisher(datasets)
	fail := func(cause error) (Workspace, error) {
		cleanupErr := publisher.DestroyWorking(context.WithoutCancel(ctx), workDataset)
		if cleanupErr != nil {
			return Workspace{}, errors.Join(
				cause, fmt.Errorf("cleaning failed build workspace %s: %w", workDataset, cleanupErr),
			)
		}
		return Workspace{}, cause
	}
	if err := publisher.CreateWorkingClone(ctx, request.ParentSnapshot, workDataset); err != nil {
		return fail(err)
	}
	mountpoint, err := datasets.GetProperty(ctx, workDataset, "mountpoint")
	if err != nil {
		return fail(fmt.Errorf("reading build workspace mountpoint: %w", err))
	}
	if !usableMountpoint(mountpoint) {
		return fail(fmt.Errorf("build workspace %s has unusable mountpoint %q", workDataset, mountpoint))
	}
	return Workspace{Dataset: workDataset, Mountpoint: mountpoint}, nil
}

// ApplyDirectories creates destination directories inside an image or build
// working tree root with confined path validation and failure cleanup.
func ApplyDirectories(ctx context.Context, options ApplyOptions, paths []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.DestinationRoot == "" {
		return fmt.Errorf("image destination root is empty")
	}
	root, err := absolutePath(options.DestinationRoot)
	if err != nil {
		return fmt.Errorf("resolving image root: %w", err)
	}
	ops := effectiveFileOps(options.ops)
	if err := ensureExistingDirectory(ops, root); err != nil {
		return err
	}
	created := make([]string, 0)
	for _, raw := range paths {
		target, err := resolveDestination(root, raw)
		if err != nil {
			cleanupCreatedPaths(ops, created)
			return err
		}
		if err := ensureDestinationDirectory(ops, root, target, &created); err != nil {
			cleanupCreatedPaths(ops, created)
			return err
		}
	}
	return nil
}
