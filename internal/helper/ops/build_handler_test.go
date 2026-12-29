package ops

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	buildpkg "github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeBuildBackend struct {
	prepareParams helper.BuildPrepareParams
	prepareResult helper.BuildPrepareResult
	prepareErr    error
	applyParams   helper.BuildApplyParams
	applyStream   helper.RequestStream
	applyTemp     string
	applyResult   helper.BuildApplyResult
	applyErr      error
}

func (f *fakeBuildBackend) Prepare(
	_ context.Context, params helper.BuildPrepareParams,
) (helper.BuildPrepareResult, error) {
	f.prepareParams = params
	return f.prepareResult, f.prepareErr
}

func (f *fakeBuildBackend) Apply(
	_ context.Context, params helper.BuildApplyParams, stream helper.RequestStream, tempDir string,
) (helper.BuildApplyResult, error) {
	f.applyParams, f.applyStream, f.applyTemp = params, stream, tempDir
	return f.applyResult, f.applyErr
}

func buildTestRegistry(t *testing.T, backend *fakeBuildBackend) (*Registry, *helper.Policy) {
	t.Helper()
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.State.Dir = t.TempDir()
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &BuildHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(registry); err == nil {
		t.Fatal("duplicate build registration accepted")
	}
	return registry, framework.policy
}

func buildDispatch(
	t *testing.T, registry *Registry, ctx context.Context, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000}, registryRequest(operation, string(raw)))
}

func TestBuildHandlerRegistrationAndConstruction(t *testing.T) {
	if _, err := NewBuildHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewBuildHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewBuildHandler = %v, %v", handler, err)
	}
	if _, ok := handler.backend.(*buildOperations); !ok {
		t.Fatalf("backend = %#v", handler.backend)
	}
	var nilHandler *BuildHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&BuildHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	framework, _, _ := testFramework(t)
	registry, _ := NewRegistry(framework)
	if err := handler.Register(registry); err != nil {
		t.Fatalf("real build registration = %v", err)
	}
}

func TestBuildHandlerPrepareAndApply(t *testing.T) {
	ctx := context.Background()
	backend := &fakeBuildBackend{
		prepareResult: helper.BuildPrepareResult{
			Dataset: "tank/harry/build/a1b2c3d4e5", Mountpoint: "/tank/harry/build/a1b2c3d4e5",
		},
		applyResult: helper.BuildApplyResult{Digest: "sha256:digest",
			Warnings: []string{"warning"}},
	}
	registry, policy := buildTestRegistry(t, backend)
	params := helper.BuildPrepareParams{
		DatasetRoot: "tank/harry", ParentSnapshot: "tank/harry/images/base@base",
		BuildID: "a1b2c3d4e5",
	}
	result, err := buildDispatch(t, registry, ctx, "build.prepare", params)
	if err != nil || result.(helper.BuildPrepareResult).Dataset != params.DatasetRoot+"/build/a1b2c3d4e5" ||
		backend.prepareParams.BuildID != params.BuildID {
		t.Fatalf("prepare = %+v, %v backend=%+v", result, err, backend.prepareParams)
	}
	invalidPrepare := []struct {
		name   string
		params helper.BuildPrepareParams
		code   protocol.ErrorCode
	}{
		{"dataset", helper.BuildPrepareParams{DatasetRoot: "outside",
			ParentSnapshot: params.ParentSnapshot, BuildID: params.BuildID}, protocol.CodeUnauthorized},
		{"parent", helper.BuildPrepareParams{DatasetRoot: "tank/harry",
			ParentSnapshot: "outside/base@base", BuildID: params.BuildID}, protocol.CodeUnauthorized},
		{"parent format", helper.BuildPrepareParams{DatasetRoot: "tank/harry",
			ParentSnapshot: "no-at", BuildID: params.BuildID}, protocol.CodeInvalidArgument},
		{"build id", helper.BuildPrepareParams{DatasetRoot: "tank/harry",
			ParentSnapshot: params.ParentSnapshot, BuildID: "bad"}, protocol.CodeInvalidArgument},
	}
	for _, tc := range invalidPrepare {
		if _, err := buildDispatch(t, registry, ctx, "build.prepare", tc.params); errorCodeOf(err) != tc.code {
			t.Fatalf("prepare %s error = %v", tc.name, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.prepare", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("prepare decode error = %v", err)
	}
	backend.prepareErr = zfs.ErrNotFound
	_, err = buildDispatch(t, registry, ctx, "build.prepare", params)
	if errorCodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("prepare backend error = %v", err)
	}

	applyParams := helper.BuildApplyParams{
		Dataset: "tank/harry/build/a1b2c3d4e5", Kind: "COPY", Mode: "docker",
		Args: []string{"ctx", "/dest"},
	}
	stream := &buildFakeStream{}
	streamCtx := helper.WithRequestStream(ctx, stream)
	result, err = buildDispatch(t, registry, streamCtx, "build.apply", applyParams)
	if err != nil || result.(helper.BuildApplyResult).Digest != "sha256:digest" ||
		backend.applyStream != stream || backend.applyTemp != policy.State.Dir ||
		backend.applyParams.Kind != "COPY" {
		t.Fatalf("apply = %+v, %v backend=%+v", result, err, backend)
	}
	backend.applyStream = nil
	if _, err := buildDispatch(t, registry, ctx, "build.apply", helper.BuildApplyParams{
		Dataset: "tank/harry/build/a1b2c3d4e5", Kind: "VOLUME", Args: []string{"/x"},
	}); err != nil || backend.applyStream != nil {
		t.Fatalf("directory apply = %v stream=%v", err, backend.applyStream)
	}
	if _, err := buildDispatch(t, registry, ctx, "build.apply", helper.BuildApplyParams{
		Dataset: "outside/jail",
	}); errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("apply unauthorized = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.apply", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("apply decode error = %v", err)
	}
	backend.applyErr = zfs.ErrBusy
	_, err = buildDispatch(t, registry, streamCtx, "build.apply", applyParams)
	if errorCodeOf(err) != protocol.CodeBusy {
		t.Fatalf("apply backend error = %v", err)
	}
}

func TestBuildOperationErrorMapping(t *testing.T) {
	if buildOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if got := buildOperationError(detail); got != detail {
		t.Fatalf("detail passthrough = %v", got)
	}
	if got := buildOperationError(context.Canceled); !errors.Is(got, context.Canceled) {
		t.Fatalf("cancel mapping = %v", got)
	}
	if got := buildOperationError(context.DeadlineExceeded); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("deadline mapping = %v", got)
	}
	cases := []struct {
		err  error
		code protocol.ErrorCode
	}{
		{buildpkg.ErrLayerConflict, protocol.CodeConflict},
		{buildpkg.ErrDanglingLayer, protocol.CodeUnavailable},
		{zfs.ErrNotFound, protocol.CodeNotFound},
		{zfs.ErrExists, protocol.CodeConflict},
		{zfs.ErrBusy, protocol.CodeBusy},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
		{errors.New("invalid"), protocol.CodeInvalidArgument},
	}
	for _, tc := range cases {
		if got := buildOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("map %v = %v, want %s", tc.err, got, tc.code)
		}
	}
}
