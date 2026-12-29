package ops

import (
	"context"
	"errors"
	"regexp"
	"sort"

	buildpkg "github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const (
	maxBuildManifestBytes = 8 << 20
	maxBuildContextFileID = 1 << 20
	buildManifestStream   = 1
)

var buildDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func invalidBuildArgument(message string) error {
	return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: message}
}

type buildBackend interface {
	Prepare(
		ctx context.Context, params helper.BuildPrepareParams,
	) (helper.BuildPrepareResult, error)
	Apply(
		ctx context.Context, params helper.BuildApplyParams, stream helper.RequestStream,
		tempDir string,
	) (helper.BuildApplyResult, error)
}

// BuildHandler exposes closed typed build workspace and apply operations.
type BuildHandler struct {
	backend buildBackend
}

// NewBuildHandler returns production build operations rooted in the helper.
func NewBuildHandler(commandRunner runner.CommandRunner) (*BuildHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("build handler requires a command runner")
	}
	return &BuildHandler{backend: &buildOperations{datasets: zfs.New(commandRunner)}}, nil
}

// Register adds build.prepare and build.apply to registry.
func (h *BuildHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("build handler is not configured")
	}
	handlers := map[string]Handler{
		"build.prepare": HandlerFunc(h.prepare),
		"build.apply":   HandlerFunc(h.apply),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *BuildHandler) prepare(ctx context.Context, call *Call) (any, error) {
	var params helper.BuildPrepareParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.DatasetRoot); err != nil {
		return nil, err
	}
	if err := validateSnapshotReference(call, params.ParentSnapshot); err != nil {
		return nil, err
	}
	if !buildpkg.ValidBuildID(params.BuildID) {
		return nil, invalidBuildArgument("build id is invalid")
	}
	result, err := h.backend.Prepare(ctx, params)
	if err != nil {
		return nil, buildOperationError(err)
	}
	return result, nil
}

func (h *BuildHandler) apply(ctx context.Context, call *Call) (any, error) {
	var params helper.BuildApplyParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if err := validateManagedDataset(call, params.Dataset); err != nil {
		return nil, err
	}
	result, err := h.backend.Apply(
		ctx, params, helper.RequestStreamFromContext(ctx), call.Framework.Policy().State.Dir,
	)
	if err != nil {
		return nil, buildOperationError(err)
	}
	return result, nil
}

func buildOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, buildpkg.ErrLayerConflict):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, buildpkg.ErrDanglingLayer):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	case errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, zfs.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "zfs resource already exists"}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: "zfs resource is busy"}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: "zfs operation is not permitted"}
	case errors.Is(err, jail.ErrInvalidParams):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, jail.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, jail.ErrExists):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, jail.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: err.Error()}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	}
}
