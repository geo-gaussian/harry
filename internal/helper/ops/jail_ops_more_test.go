package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestJailHandlerCopyOperations(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	inStream := jailFakeStream("archive")
	result, err := jailDispatch(t, registry, jailStreamCtx(inStream), 1000, "jail.copy",
		helper.JailCopyParams{
			ID: "a1b2c3d4e5", Ref: "demo", Dataset: "tank/harry/jails/demo",
			Path: "/etc", Direction: "in", Archive: true, BaseName: "etc",
		})
	if err != nil || result == nil || string(backend.copyInData) != "archive" ||
		backend.copyInParams.Direction != "in" || backend.copyInUID != 1000 ||
		backend.copyInGID != 1000 || inStream.readerChannel != protocol.ChannelData ||
		inStream.readerStream != jailOperationStream {
		t.Fatalf("copy in = %v, %v data=%q params=%+v", result, err, backend.copyInData, backend.copyInParams)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo",
			Path: "/etc", Direction: "in", Stream: true,
		}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("copy in without stream = %v", err)
	}
	backend.copyInErr = errors.New("copy in")
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo",
			Path: "/etc", Direction: "in", Stream: true,
		}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("copy in backend error = %v", err)
	}
	backend.copyInErr = nil
	outStream := jailFakeStream("")
	backend.copyOutData = []byte("file-archive")
	result, err = jailDispatch(t, registry, jailStreamCtx(outStream), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo",
			Path: "/etc", Direction: "out", FollowLink: true,
		})
	if err != nil || result == nil ||
		streamData(outStream.frames, protocol.ChannelData) != "file-archive" ||
		backend.copyOutParams.Direction != "out" || !backend.copyOutParams.FollowLink {
		t.Fatalf("copy out = %v, %v frames=%+v", result, err, outStream.frames)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/etc", Direction: "out",
		}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("copy out without stream = %v", err)
	}
	backend.copyOutErr = errors.New("copy out")
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/etc", Direction: "out",
		}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("copy out backend error = %v", err)
	}
	backend.copyOutErr = nil
	backend.copyOutData = []byte("data")
	writeErr := jailFakeStream("")
	writeErr.sendErr = errors.New("send")
	if _, err := jailDispatch(t, registry, jailStreamCtx(writeErr), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/etc", Direction: "out",
		}); err == nil {
		t.Fatal("copy out write error ignored")
	}
	backend.copyOutData = nil
	closeErr := jailFakeStream("")
	closeErr.sendErr = errors.New("send")
	if _, err := jailDispatch(t, registry, jailStreamCtx(closeErr), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/etc", Direction: "out",
		}); err == nil {
		t.Fatal("copy out close error ignored")
	}
	backend.copyOutData = nil
	invalid := []struct {
		params helper.JailCopyParams
		ctx    context.Context
		code   protocol.ErrorCode
	}{
		{helper.JailCopyParams{Ref: "bad name", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", ID: "bad", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "outside", Path: "/x", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeUnauthorized},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "rel", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/a/../b", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/a\nb", Direction: "out"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "sideways"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "in",
			BaseName: "../x"}, jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "in",
			BaseName: "/x"}, jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "in",
			BaseName: "bad\nx"}, jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
		{helper.JailCopyParams{Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "in"},
			jailStreamCtx(jailFakeStream("")), protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		if _, err := jailDispatch(t, registry, tc.ctx, 1000, "jail.copy", tc.params); errorCodeOf(err) != tc.code {
			t.Fatalf("invalid copy %+v = %v", tc.params, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.copy", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("copy decode = %v", err)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	if _, err := jailDispatch(t, registry, jailStreamCtx(jailFakeStream("")), 1000, "jail.copy",
		helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "out",
		}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign copy = %v", err)
	}
}
func TestJailHandlerPauseWaitAndPrune(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{waitResult: helper.JailWaitResult{ExitCode: 6}}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.pause",
		helper.JailRefParams{Ref: "demo"}); err != nil || backend.pauseRef != "demo" {
		t.Fatalf("pause = %v ref=%q", err, backend.pauseRef)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.unpause",
		helper.JailRefParams{Ref: "demo"}); err != nil || backend.unpauseRef != "demo" {
		t.Fatalf("unpause = %v ref=%q", err, backend.unpauseRef)
	}
	backend.pauseErr = errors.New("pause")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.pause",
		helper.JailRefParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("pause error = %v", err)
	}
	backend.unpauseErr = errors.New("unpause")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.unpause",
		helper.JailRefParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("unpause error = %v", err)
	}
	backend.pauseErr, backend.unpauseErr = nil, nil
	for _, tc := range []struct {
		operation string
		params    helper.JailRefParams
	}{
		{"jail.pause", helper.JailRefParams{Ref: "bad name"}},
		{"jail.pause", helper.JailRefParams{Ref: "demo", ID: "bad"}},
	} {
		if _, err := jailDispatch(t, registry, ctx, 1000, tc.operation, tc.params); err == nil {
			t.Fatalf("invalid pause %+v accepted", tc.params)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.pause", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("pause decode = %v", err)
	}
	result, err := jailDispatch(t, registry, ctx, 1000, "jail.wait",
		helper.JailWaitParams{Ref: "demo", Dataset: "tank/harry/jails/demo"})
	if err != nil || result.(helper.JailWaitResult).ExitCode != 6 ||
		backend.waitParams.Ref != "demo" {
		t.Fatalf("wait = %+v, %v params=%+v", result, err, backend.waitParams)
	}
	backend.waitErr = errors.New("wait")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.wait",
		helper.JailWaitParams{Ref: "demo", Dataset: "tank/harry/jails/demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("wait error = %v", err)
	}
	backend.waitErr = nil
	for _, tc := range []helper.JailWaitParams{
		{Ref: "bad name", Dataset: "tank/harry/jails/demo"},
		{Ref: "demo", Dataset: "outside"},
	} {
		if _, err := jailDispatch(t, registry, ctx, 1000, "jail.wait", tc); err == nil {
			t.Fatalf("invalid wait %+v accepted", tc)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.wait", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("wait decode = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("empty prune = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"bad name"}}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid prune ref = %v", err)
	}
	result, err = jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"demo", "other"}})
	pruned := result.(helper.JailPruneResult)
	if err != nil || len(pruned.Removed) != 2 || len(pruned.Failed) != 0 {
		t.Fatalf("prune = %+v, %v", result, err)
	}
	backend.removeErr = errors.New("remove")
	result, err = jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"demo"}})
	if err != nil || len(result.(helper.JailPruneResult).Failed) != 1 {
		t.Fatalf("failed prune = %+v, %v", result, err)
	}
	backend.removeErr = nil
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	result, err = jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"demo"}})
	if err != nil || len(result.(helper.JailPruneResult).Failed) != 1 {
		t.Fatalf("foreign prune = %+v, %v", result, err)
	}
	saveJailRecords(t, framework)
	unlock, err := framework.Locks().Acquire(ctx, "jail:demo")
	if err != nil {
		t.Fatal(err)
	}
	_, err = jailDispatch(t, registry, cancelledHandlerContext(), 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"demo"}})
	unlock()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prune = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.prune", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("prune decode = %v", err)
	}

	// Ownership mutation failure during prune marks the reference failed.
	backend = &handlerFakeJail{}
	registry, framework, dir := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	backend.removeHook = func() error {
		return os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
	}
	result, err = jailDispatch(t, registry, ctx, 1000, "jail.prune",
		helper.JailPruneParams{Refs: []string{"demo"}})
	if err != nil || len(result.(helper.JailPruneResult).Failed) != 1 {
		t.Fatalf("prune ownership failure = %+v, %v", result, err)
	}
}
func TestJailHandlerAuthorizationBranches(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	checks := []struct {
		operation string
		params    any
		stream    bool
	}{
		{"jail.exec", helper.JailExecParams{Ref: "demo", Command: []string{"true"}}, true},
		{"jail.attach", helper.JailAttachParams{Ref: "demo"}, true},
		{"jail.top", helper.JailTopParams{Ref: "demo"}, true},
		{"jail.copy", helper.JailCopyParams{
			Ref: "demo", Dataset: "tank/harry/jails/demo", Path: "/x", Direction: "out",
		}, true},
		{"jail.pause", helper.JailRefParams{Ref: "demo"}, false},
		{"jail.unpause", helper.JailRefParams{Ref: "demo"}, false},
		{"jail.wait", helper.JailWaitParams{Ref: "demo", Dataset: "tank/harry/jails/demo"}, false},
	}
	for _, tc := range checks {
		streamCtx := ctx
		if tc.stream {
			streamCtx = jailStreamCtx(jailFakeStream(""))
		}
		_, err := jailDispatch(t, registry, streamCtx, 1000, tc.operation, tc.params)
		if errorCodeOf(err) != protocol.CodeNotOwner {
			t.Fatalf("%s foreign error = %v", tc.operation, err)
		}
	}
	limited, limitedFramework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	limitedFramework.policy.Limits.MaxStreamBytes = 0
	for _, tc := range checks {
		if !tc.stream {
			continue
		}
		if _, err := jailDispatch(t, limited, jailStreamCtx(jailFakeStream("")),
			1000, tc.operation, tc.params); err == nil {
			t.Fatalf("%s accepted invalid stream limit", tc.operation)
		}
	}
}
