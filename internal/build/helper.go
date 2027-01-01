package build

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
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

// PublishRequest identifies one working build dataset to snapshot and publish
// as an immutable layer dataset.
type PublishRequest struct {
	DatasetRoot    string
	WorkingDataset string
	LayerIdentity  string
	Parent         string
	Mode           string
}

// PublishResult reports the deterministic layer dataset and whether the
// working dataset was renamed to it.
type PublishResult struct {
	LayerDataset string
	Published    bool
}

// CleanupRequest identifies helper-owned build session resources to remove.
type CleanupRequest struct {
	BuildID        string
	WorkingDataset string
	LayerDataset   string
}

// BuildSessionService runs build-jail commands, publishes layers and cleans up
// build session resources through a helper.
type BuildSessionService interface {
	BuildJail
	Publish(ctx context.Context, request PublishRequest) (PublishResult, error)
	Cleanup(ctx context.Context, request CleanupRequest) error
}

// ValidLayerIdentity reports whether identity is a canonical layer identity.
func ValidLayerIdentity(identity string) bool {
	return layerIdentityPattern.MatchString(identity)
}

// PublishBuildLayer snapshots the working dataset as an immutable layer and
// renames it to the deterministic layer dataset with matching properties.
func PublishBuildLayer(
	ctx context.Context, datasets zfs.Manager, request PublishRequest,
) (PublishResult, error) {
	if err := ctx.Err(); err != nil {
		return PublishResult{}, err
	}
	if datasets == nil {
		return PublishResult{}, fmt.Errorf("build publish requires a dataset manager")
	}
	if strings.TrimSpace(request.DatasetRoot) == "" {
		return PublishResult{}, fmt.Errorf("build dataset root is empty")
	}
	if strings.TrimSpace(request.WorkingDataset) == "" {
		return PublishResult{}, fmt.Errorf("build working dataset is empty")
	}
	if request.Mode != string(jailfile.ModeDocker) && request.Mode != string(jailfile.ModeBSD) {
		return PublishResult{}, fmt.Errorf("build mode %q is invalid", request.Mode)
	}
	layerDataset, err := LayerDataset(request.DatasetRoot, request.LayerIdentity)
	if err != nil {
		return PublishResult{}, err
	}
	if request.Parent != jail.ScratchParent && !ValidLayerIdentity(request.Parent) {
		return PublishResult{}, fmt.Errorf("parent layer identity %q is invalid", request.Parent)
	}
	publisher := newZFSLayerPublisher(datasets)
	if err := publisher.Snapshot(ctx, request.WorkingDataset, LayerSnapshotName); err != nil {
		return PublishResult{LayerDataset: layerDataset},
			fmt.Errorf("snapshotting working layer: %w", err)
	}
	published, err := publisher.Publish(ctx, request.WorkingDataset, layerDataset,
		request.LayerIdentity, request.Parent, request.Mode)
	return PublishResult{LayerDataset: layerDataset, Published: published}, err
}

// DestroyBuildDataset unmounts and recursively destroys a managed build or
// layer dataset, treating an absent dataset as already cleaned.
func DestroyBuildDataset(ctx context.Context, datasets zfs.Manager, dataset string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if datasets == nil {
		return fmt.Errorf("build cleanup requires a dataset manager")
	}
	if strings.TrimSpace(dataset) == "" {
		return fmt.Errorf("build cleanup dataset is empty")
	}
	return newZFSLayerPublisher(datasets).DestroyWorking(ctx, dataset)
}
