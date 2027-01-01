package build

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jailfile"
)

type helperWorkspaceStub struct {
	h     *engineHarness
	calls int
	err   error
}

func (w *helperWorkspaceStub) PrepareWorkspace(
	ctx context.Context, request WorkspaceRequest,
) (Workspace, error) {
	w.calls++
	if w.err != nil {
		return Workspace{}, w.err
	}
	dataset := request.DatasetRoot + "/build/" + request.BuildID
	if err := w.h.publisher.CreateWorkingClone(ctx, request.ParentSnapshot, dataset); err != nil {
		return Workspace{}, err
	}
	return Workspace{Dataset: dataset, Mountpoint: w.h.zfs.property(dataset, "mountpoint")}, nil
}

type helperApplyStub struct {
	copyCalls int
	addCalls  int
	dirCalls  int
}

func (a *helperApplyStub) ApplyCopy(
	ctx context.Context, reader ContextReader, instruction jailfile.Instruction,
	options ApplyOptions,
) (ApplyResult, error) {
	a.copyCalls++
	return ApplyCopy(ctx, reader, instruction, options)
}

func (a *helperApplyStub) ApplyAdd(
	ctx context.Context, reader ContextReader, instruction jailfile.Instruction,
	options ApplyOptions,
) (ApplyResult, error) {
	a.addCalls++
	return ApplyAdd(ctx, reader, instruction, options)
}

func (a *helperApplyStub) EnsureDirectories(
	ctx context.Context, options ApplyOptions, paths []string,
) error {
	a.dirCalls++
	return ApplyDirectories(ctx, options, paths)
}

type helperSessionStub struct {
	*fakeBuildJail
	h            *engineHarness
	publishCalls int
	publishErr   error
	cleanupCalls int
}

func (s *helperSessionStub) Publish(
	ctx context.Context, request PublishRequest,
) (PublishResult, error) {
	s.publishCalls++
	if s.publishErr != nil {
		return PublishResult{}, s.publishErr
	}
	dataset, err := LayerDataset(request.DatasetRoot, request.LayerIdentity)
	if err != nil {
		return PublishResult{}, err
	}
	if err := s.h.publishLayer(ctx, request.WorkingDataset, dataset, request.LayerIdentity,
		request.Parent, request.Mode); err != nil {
		return PublishResult{}, err
	}
	return PublishResult{LayerDataset: dataset, Published: true}, nil
}

func (s *helperSessionStub) Cleanup(context.Context, CleanupRequest) error {
	s.cleanupCalls++
	return nil
}

func TestEngineHelperSeamsBuildCopyRunVolume(t *testing.T) {
	h := newEngineHarness(t)
	h.writeContextFile(t, "app.txt", "hello")
	h.useFixture(t, "copy-run-volume.jailfile")
	workspace := &helperWorkspaceStub{h: h}
	apply := &helperApplyStub{}
	session := &helperSessionStub{fakeBuildJail: h.jails, h: h}
	h.engine.WithWorkspace(workspace).WithApply(apply)
	h.engine.buildJail = session

	result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
	if err != nil {
		t.Fatalf("Build error: %v", err)
	}
	if result.Identity == "" || workspace.calls != 5 || apply.copyCalls != 1 ||
		apply.dirCalls != 2 || session.publishCalls != 5 || session.runCalls != 1 {
		t.Fatalf("result=%+v workspace=%d copy=%d dirs=%d publish=%d run=%d",
			result, workspace.calls, apply.copyCalls, apply.dirCalls,
			session.publishCalls, session.runCalls)
	}
}

func TestEngineHelperSeamsAddAndErrors(t *testing.T) {
	t.Run("add uses helper apply", func(t *testing.T) {
		h := newEngineHarness(t)
		h.writeContextFile(t, "app.txt", "hello")
		h.useFixture(t, "add-file.jailfile")
		apply := &helperApplyStub{}
		h.engine.WithWorkspace(&helperWorkspaceStub{h: h}).WithApply(apply)
		h.engine.buildJail = &helperSessionStub{fakeBuildJail: h.jails, h: h}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); err != nil {
			t.Fatalf("ADD Build error: %v", err)
		}
		if apply.addCalls != 1 {
			t.Fatalf("ADD calls = %d", apply.addCalls)
		}
	})
	t.Run("workspace failure", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		boom := errors.New("workspace")
		h.engine.WithWorkspace(&helperWorkspaceStub{h: h, err: boom})
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "preparing working workspace") {
			t.Fatalf("Build error = %v", err)
		}
	})
	t.Run("publish failure", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "basic.jailfile")
		boom := errors.New("publish")
		h.engine.WithWorkspace(&helperWorkspaceStub{h: h})
		h.engine.buildJail = &helperSessionStub{fakeBuildJail: h.jails, h: h, publishErr: boom}
		if _, err := h.engine.Build(context.Background(), h.options("demo:latest")); !errors.Is(err, boom) ||
			!strings.Contains(err.Error(), "publishing layer") {
			t.Fatalf("Build error = %v", err)
		}
	})
}
