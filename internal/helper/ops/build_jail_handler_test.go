package ops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	buildpkg "github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

type fakeBuildJailBackend struct {
	runParams      helper.BuildRunParams
	runResult      helper.BuildRunResult
	runErr         error
	stdout         string
	stderr         string
	runCtx         context.Context
	runWithContext func(context.Context, helper.BuildRunParams) (helper.BuildRunResult, error)
	onRun          func()
	publishParams  helper.BuildPublishParams
	publishResult  helper.BuildPublishResult
	publishErr     error
	cleanupParams  helper.BuildCleanupParams
	cleanupErr     error
}

func (f *fakeBuildJailBackend) Run(
	ctx context.Context, params helper.BuildRunParams,
) (helper.BuildRunResult, error) {
	f.runParams, f.runCtx = params, ctx
	if f.runWithContext != nil {
		return f.runWithContext(ctx, params)
	}
	if f.onRun != nil {
		f.onRun()
	}
	if f.stdout != "" && params.Stdout != nil {
		if _, err := io.WriteString(params.Stdout, f.stdout); err != nil {
			return helper.BuildRunResult{}, err
		}
	}
	if f.stderr != "" && params.Stderr != nil {
		if _, err := io.WriteString(params.Stderr, f.stderr); err != nil {
			return helper.BuildRunResult{}, err
		}
	}
	return f.runResult, f.runErr
}

func (f *fakeBuildJailBackend) Publish(
	_ context.Context, params helper.BuildPublishParams,
) (helper.BuildPublishResult, error) {
	f.publishParams = params
	return f.publishResult, f.publishErr
}

func (f *fakeBuildJailBackend) Cleanup(
	_ context.Context, params helper.BuildCleanupParams,
) error {
	f.cleanupParams = params
	return f.cleanupErr
}

func buildJailTestRegistry(
	t *testing.T, backend *fakeBuildJailBackend, runtimeDirs []string,
) (*Registry, *helper.Policy) {
	t.Helper()
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = runtimeDirs
	framework.policy.Limits.MaxStreamBytes = 1024
	framework.policy.State.Dir = t.TempDir()
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &BuildJailHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := handler.Register(registry); err == nil {
		t.Fatal("duplicate build jail registration accepted")
	}
	return registry, framework.policy
}

func buildJailDispatch(
	t *testing.T, registry *Registry, ctx context.Context, operation string, params any,
) (any, error) {
	t.Helper()
	if helper.RequestStreamFromContext(ctx) == nil {
		ctx = helper.WithRequestStream(ctx, &fakeImageStream{})
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000}, registryRequest(operation, string(raw)))
}

func requireBuildCode(
	t *testing.T, registry *Registry, ctx context.Context, operation string, params any,
	code protocol.ErrorCode,
) {
	t.Helper()
	_, err := buildJailDispatch(t, registry, ctx, operation, params)
	if errorCodeOf(err) != code {
		t.Fatalf("%s error = %v, want %s", operation, err, code)
	}
}

func TestBuildJailHandlerRegistrationAndRun(t *testing.T) {
	if _, err := NewBuildJailHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewBuildJailHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewBuildJailHandler = %v, %v", handler, err)
	}
	operations, ok := handler.backend.(*buildJailOperations)
	if !ok || operations.runtimeDir != helper.DefaultRuntimeJailDir ||
		operations.datasets == nil || operations.jails == nil ||
		handler.memberships == nil || handler.networks == nil {
		t.Fatalf("handler = %#v backend = %#v", handler, handler.backend)
	}
	var nilHandler *BuildJailHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&BuildJailHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	framework, _, _ := testFramework(t)
	registry, _ := NewRegistry(framework)
	if err := handler.Register(registry); err != nil {
		t.Fatalf("real handler registration = %v", err)
	}
	ctx := context.Background()
	backend := &fakeBuildJailBackend{
		runResult: helper.BuildRunResult{ExitCode: 5}, stdout: "out", stderr: "err",
	}
	registry, policy := buildJailTestRegistry(t, backend, []string{helper.DefaultRuntimeJailDir})
	params := helper.BuildRunParams{
		WorkingDataset: "tank/harry/build/a1b2c3d4e5", BuildID: "a1b2c3d4e5",
		DevfsRuleset: "4", Address: "10.0.0.2", Command: []string{"/bin/sh", "-c", "true"},
		Env: map[string]string{"A": "1"}, WorkDir: "/work", UserID: intPtr(1000),
		GroupID: intPtr(1001), ResolverConfig: []byte("nameserver 127.0.0.1\n"),
	}
	stream := &fakeImageStream{}
	streamCtx := helper.WithRequestStream(ctx, stream)
	result, err := buildJailDispatch(t, registry, streamCtx, "build.run", params)
	if err != nil || result.(helper.BuildRunResult).ExitCode != 5 ||
		backend.runParams.WorkingDataset != params.WorkingDataset ||
		backend.runParams.BuildID != params.BuildID ||
		streamData(stream.frames, protocol.ChannelStdout) != "out" ||
		streamData(stream.frames, protocol.ChannelStderr) != "err" {
		t.Fatalf("run = %+v, %v backend=%+v frames=%+v", result, err, backend, stream.frames)
	}
	for _, channel := range []protocol.Channel{protocol.ChannelStdout, protocol.ChannelStderr} {
		var eof bool
		var seq uint64
		for _, frame := range stream.frames {
			if frame.Channel != channel {
				continue
			}
			if frame.Seq != seq || frame.Stream != 1 {
				t.Fatalf("frame order = %+v", stream.frames)
			}
			seq++
			eof = frame.EOF
		}
		if !eof {
			t.Fatalf("channel %s missing EOF: %+v", channel, stream.frames)
		}
	}
	invalid := []struct {
		name   string
		params helper.BuildRunParams
		code   protocol.ErrorCode
	}{
		{"dataset", helper.BuildRunParams{WorkingDataset: "outside", BuildID: params.BuildID,
			DevfsRuleset: "4", Address: "10.0.0.2", Command: []string{"true"}}, protocol.CodeUnauthorized},
		{"build id", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: "bad",
			DevfsRuleset: "4", Address: "10.0.0.2", Command: []string{"true"}},
			protocol.CodeInvalidArgument},
		{"address", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: params.BuildID,
			DevfsRuleset: "4", Address: "bad", Command: []string{"true"}}, protocol.CodeInvalidArgument},
		{"ipv6", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: params.BuildID,
			DevfsRuleset: "4", Address: "::1", Command: []string{"true"}}, protocol.CodeInvalidArgument},
		{"ruleset", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: params.BuildID,
			DevfsRuleset: "bad", Address: "10.0.0.2", Command: []string{"true"}},
			protocol.CodeInvalidArgument},
		{"command", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: params.BuildID,
			DevfsRuleset: "4", Address: "10.0.0.2"}, protocol.CodeInvalidArgument},
		{"env", helper.BuildRunParams{WorkingDataset: params.WorkingDataset, BuildID: params.BuildID,
			DevfsRuleset: "4", Address: "10.0.0.2", Command: []string{"true"},
			Env: map[string]string{"bad key": "x"}}, protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		requireBuildCode(t, registry, ctx, "build.run", tc.params, tc.code)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.run", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("run decode error = %v", err)
	}
	backend.runErr = jail.ErrInvalidParams
	requireBuildCode(t, registry, ctx, "build.run", params, protocol.CodeInvalidArgument)
	backend.runErr = jail.ErrNotFound
	requireBuildCode(t, registry, ctx, "build.run", params, protocol.CodeNotFound)
	backend.runErr = jail.ErrExists
	requireBuildCode(t, registry, ctx, "build.run", params, protocol.CodeConflict)
	backend.runErr = jail.ErrPermission
	requireBuildCode(t, registry, ctx, "build.run", params, protocol.CodeUnauthorized)
	noRuntime, _ := buildJailTestRegistry(t, backend, nil)
	requireBuildCode(t, noRuntime, ctx, "build.run", params, protocol.CodeInternal)
	prefixRuntime, _ := buildJailTestRegistry(t, backend, []string{"/var/run/harry"})
	backend.runErr = nil
	if _, err := buildJailDispatch(t, prefixRuntime, ctx, "build.run", params); err != nil {
		t.Fatalf("prefix runtime directory = %v", err)
	}
	_ = policy
}

func TestBuildJailHandlerPublishAndCleanup(t *testing.T) {
	ctx := context.Background()
	backend := &fakeBuildJailBackend{
		publishResult: helper.BuildPublishResult{
			LayerDataset: "tank/harry/layers/x", Published: true,
		},
	}
	registry, _ := buildJailTestRegistry(t, backend, []string{helper.DefaultRuntimeJailDir})
	publish := helper.BuildPublishParams{
		DatasetRoot: "tank/harry", WorkingDataset: "tank/harry/build/a1b2c3d4e5",
		LayerIdentity: "sha256:" + strings64('b'), Parent: "sha256:" + strings64('a'),
		Mode: "docker",
	}
	result, err := buildJailDispatch(t, registry, ctx, "build.publish", publish)
	if err != nil || !result.(helper.BuildPublishResult).Published ||
		backend.publishParams.LayerIdentity != publish.LayerIdentity {
		t.Fatalf("publish = %+v, %v backend=%+v", result, err, backend)
	}
	scratch := publish
	scratch.Parent = jail.ScratchParent
	if _, err := buildJailDispatch(t, registry, ctx, "build.publish", scratch); err != nil {
		t.Fatalf("scratch publish = %v", err)
	}
	for _, mutate := range []func(*helper.BuildPublishParams){
		func(p *helper.BuildPublishParams) { p.DatasetRoot = "outside" },
		func(p *helper.BuildPublishParams) { p.WorkingDataset = "outside" },
		func(p *helper.BuildPublishParams) { p.LayerIdentity = "bad" },
		func(p *helper.BuildPublishParams) { p.Parent = "bad" },
		func(p *helper.BuildPublishParams) { p.Mode = "bad" },
	} {
		invalid := publish
		mutate(&invalid)
		if _, err := buildJailDispatch(t, registry, ctx, "build.publish", invalid); err == nil {
			t.Fatalf("invalid publish %+v accepted", invalid)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.publish", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("publish decode error = %v", err)
	}
	backend.publishErr = buildpkg.ErrLayerConflict
	requireBuildCode(t, registry, ctx, "build.publish", publish, protocol.CodeConflict)

	cleanup := helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5", WorkingDataset: "tank/harry/build/a1b2c3d4e5",
		LayerDataset: "tank/harry/layers/x",
	}
	backend.cleanupErr = nil
	result, err = buildJailDispatch(t, registry, ctx, "build.cleanup", cleanup)
	if err != nil || backend.cleanupParams.WorkingDataset != cleanup.WorkingDataset {
		t.Fatalf("cleanup = %+v, %v backend=%+v", result, err, backend)
	}
	if _, err := buildJailDispatch(t, registry, ctx, "build.cleanup", helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5",
	}); err != nil {
		t.Fatalf("minimal cleanup = %v", err)
	}
	for _, mutate := range []func(*helper.BuildCleanupParams){
		func(p *helper.BuildCleanupParams) { p.BuildID = "bad" },
		func(p *helper.BuildCleanupParams) { p.WorkingDataset = "outside" },
		func(p *helper.BuildCleanupParams) { p.LayerDataset = "outside" },
	} {
		invalid := cleanup
		mutate(&invalid)
		if _, err := buildJailDispatch(t, registry, ctx, "build.cleanup", invalid); err == nil {
			t.Fatalf("invalid cleanup %+v accepted", invalid)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.cleanup", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("cleanup decode error = %v", err)
	}
	backend.cleanupErr = protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "cleanup failed"}
	requireBuildCode(t, registry, ctx, "build.cleanup", cleanup, protocol.CodeInternal)
	noRuntime, _ := buildJailTestRegistry(t, backend, nil)
	requireBuildCode(t, noRuntime, ctx, "build.cleanup", cleanup, protocol.CodeInternal)
	if _, err := buildJailDispatch(t, registry, ctx, "build.cleanup", cleanup); err == nil {
		t.Fatal("protocol cleanup error ignored")
	}
}

func TestBuildOperationJailErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{jail.ErrInvalidParams, protocol.CodeInvalidArgument},
		{jail.ErrNotFound, protocol.CodeNotFound},
		{jail.ErrExists, protocol.CodeConflict},
		{jail.ErrPermission, protocol.CodeUnauthorized},
	} {
		if got := buildOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("jail map %v = %v, want %s", tc.err, got, tc.code)
		}
	}
	if got := buildOperationError(errors.New("plain")); errorCodeOf(got) != protocol.CodeInvalidArgument {
		t.Fatalf("plain map = %v", got)
	}
}

func TestBuildJailHandlerBuildRunStreamErrors(t *testing.T) {
	ctx := context.Background()
	backend := &fakeBuildJailBackend{}
	registry, _ := buildJailTestRegistry(t, backend, []string{helper.DefaultRuntimeJailDir})
	params := helper.BuildRunParams{
		WorkingDataset: "tank/harry/build/a1b2c3d4e5", BuildID: "a1b2c3d4e5",
		DevfsRuleset: "4", Address: "10.0.0.2", Command: []string{"/bin/sh", "-c", "true"},
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("build.run", string(raw))); errorCodeOf(err) != protocol.CodeInternal ||
		backend.runParams.BuildID != "" {
		t.Fatalf("missing request stream = %v", err)
	}
	for _, failAfter := range []int{0, 1} {
		stream := &fakeImageStream{sendErr: errors.New("stream send failed"), failAfter: failAfter}
		streamCtx := helper.WithRequestStream(ctx, stream)
		if _, err := buildJailDispatch(t, registry, streamCtx, "build.run", params); err == nil {
			t.Fatalf("stream send error failAfter=%d ignored", failAfter)
		}
	}
	backend.runResult = helper.BuildRunResult{ExitCode: 1}
	stream := &fakeImageStream{}
	if _, err := buildJailDispatch(t, registry,
		helper.WithRequestStream(ctx, stream), "build.run", params); err != nil {
		t.Fatalf("nonzero exit stream = %v", err)
	}
	if got := streamData(stream.frames, protocol.ChannelStdout); got != "" {
		t.Fatalf("unexpected output %q", got)
	}
	backend.runErr = nil
	backend.stdout = "out"
	backend.runWithContext = nil
	stream = &fakeImageStream{sendErr: errors.New("write failed"), failAfter: 0}
	if _, err := buildJailDispatch(t, registry,
		helper.WithRequestStream(ctx, stream), "build.run", params); err == nil {
		t.Fatal("stream write failure ignored")
	}
}
