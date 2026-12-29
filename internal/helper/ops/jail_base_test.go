package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestJailHandlerOwnershipHelpersAndErrors(t *testing.T) {
	ctx := context.Background()
	nonJail := helper.OwnershipFile{Records: []helper.OwnershipRecord{{
		ID: "a1b2c3d4e5", Kind: "volume", Name: "vol", OwnerUID: 1000, State: "active",
	}}}
	if findJailRecord(&nonJail, "a1b2c3d4e5", "vol") != -1 {
		t.Fatal("non-jail record matched")
	}
	withJail := helper.OwnershipFile{Records: []helper.OwnershipRecord{{
		ID: "a1b2c3d4e5", Kind: "jail", Name: "demo", OwnerUID: 1000, State: "active",
	}}}
	if findJailRecord(&withJail, "", "a1b2c3d4e5") != 0 ||
		findJailRecord(&withJail, "a1b2c3d4e5", "") != 0 ||
		findJailRecord(&withJail, "", "demo") != 0 ||
		findJailRecord(&withJail, "", "missing") != -1 {
		t.Fatal("jail record matching failed")
	}
	framework, state, dir := testFramework(t)
	call := &Call{Peer: helper.PeerIdentity{UID: 1000}, Framework: framework}
	if _, err := claimJail(ctx, call, "bad", "demo"); err == nil {
		t.Fatal("invalid ownership claim accepted")
	}
	if created, err := claimJail(ctx, call, "a1b2c3d4e5", "demo"); err != nil || !created {
		t.Fatalf("claim = %v, %v", created, err)
	}
	if created, err := claimJail(ctx, call, "a1b2c3d4e5", "demo"); err != nil || created {
		t.Fatalf("repeat claim = %v, %v", created, err)
	}
	if _, err := claimJail(ctx, &Call{
		Peer: helper.PeerIdentity{UID: 2000}, Framework: framework,
	}, "a1b2c3d4e5", "demo"); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign claim = %v", err)
	}
	if created, err := claimJail(ctx, call, "ffffffffff", "other"); err != nil || !created {
		t.Fatalf("second claim = %v, %v", created, err)
	}
	if _, err := claimJail(ctx, call, "a1b2c3d4e5", "different"); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("identity mismatch claim = %v", err)
	}
	if err := authorizeJail(call, "", "missing"); err != nil {
		t.Fatalf("missing authorize = %v", err)
	}
	if err := authorizeJail(&Call{
		Peer: helper.PeerIdentity{UID: 2000}, Framework: framework,
	}, "", "demo"); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign authorize = %v", err)
	}
	if err := authorizeJailRename(call, "", "demo", "fresh"); err != nil {
		t.Fatalf("rename authorize = %v", err)
	}
	if err := authorizeJailRename(call, "", "demo", "other"); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("rename authorize conflict = %v", err)
	}
	if err := authorizeJailRename(&Call{
		Peer: helper.PeerIdentity{UID: 2000}, Framework: framework,
	}, "", "demo", "fresh"); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign rename authorize = %v", err)
	}
	if err := authorizeJailRename(call, "", "missing", "other"); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("missing rename authorize conflict = %v", err)
	}
	if err := authorizeJailRename(call, "", "missing", "fresh"); err != nil {
		t.Fatalf("missing rename authorize = %v", err)
	}
	if err := renameJailOwnership(ctx, call, "", "missing", "fresh"); err != nil {
		t.Fatalf("missing rename ownership = %v", err)
	}
	if err := renameJailOwnership(ctx, call, "", "demo", "other"); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("rename ownership conflict = %v", err)
	}
	if err := renameJailOwnership(ctx, call, "", "demo", "renamed"); err != nil {
		t.Fatalf("rename ownership = %v", err)
	}
	foreign := &Call{Peer: helper.PeerIdentity{UID: 2000}, Framework: framework}
	if err := renameJailOwnership(ctx, foreign, "", "renamed", "fresh"); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign rename ownership = %v", err)
	}
	if err := removeJailOwnership(ctx, foreign, "", "renamed"); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign remove ownership = %v", err)
	}
	if err := removeJailOwnership(ctx, call, "", "missing"); err != nil {
		t.Fatalf("missing remove ownership = %v", err)
	}
	other := jailOwnershipRecord("b1b2c3d4e5", "other", 1000)
	if err := removeJailOwnership(ctx, call, "", "other"); err != nil {
		t.Fatalf("remove ownership = %v", err)
	}
	_ = other
	runtimes := []jail.Runtime{{Name: "renamed"}, {Name: "other"}, {Name: "unknown"}}
	visible, err := visibleJails(call, runtimes)
	if err != nil || len(visible) != 1 || visible[0].Name != "renamed" {
		t.Fatalf("visible = %+v, %v", visible, err)
	}
	if all, err := visibleJails(&Call{Peer: helper.PeerIdentity{UID: 0}, Framework: framework},
		runtimes); err != nil || len(all) != 3 {
		t.Fatalf("root visible = %+v, %v", all, err)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := authorizeJail(call, "", "x"); err == nil {
		t.Fatal("corrupt authorize succeeded")
	}
	if err := authorizeJailRename(call, "", "x", "y"); err == nil {
		t.Fatal("corrupt rename authorize succeeded")
	}
	if _, err := visibleJails(call, runtimes); err == nil {
		t.Fatal("corrupt visible succeeded")
	}
	if err := renameJailOwnership(ctx, call, "", "x", "y"); err == nil {
		t.Fatal("corrupt rename ownership succeeded")
	}
	if err := removeJailOwnership(ctx, call, "", "x"); err == nil {
		t.Fatal("corrupt remove ownership succeeded")
	}
	_ = state
	unlock, err := call.Framework.Locks().Acquire(ctx, "jail:x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withJailLock(cancelledHandlerContext(), call, []string{"x"}, func() (any, error) {
		return nil, nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lock = %v", err)
	}
	unlock()
}

func TestJailOperationErrorMapping(t *testing.T) {
	if jailOperationError(nil) != nil {
		t.Fatal("nil map failed")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if got := jailOperationError(detail); got != detail {
		t.Fatalf("detail passthrough = %v", got)
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if got := jailOperationError(err); !errors.Is(got, err) {
			t.Fatalf("context map %v = %v", err, got)
		}
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{zfs.ErrNotFound, protocol.CodeNotFound},
		{zfs.ErrExists, protocol.CodeConflict},
		{zfs.ErrBusy, protocol.CodeBusy},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
		{jail.ErrInvalidParams, protocol.CodeInvalidArgument},
		{lifecycle.ErrInvalidOptions, protocol.CodeInvalidArgument},
		{jail.ErrNotFound, protocol.CodeNotFound},
		{jail.ErrExists, protocol.CodeConflict},
		{jail.ErrPermission, protocol.CodeUnauthorized},
		{errors.New("plain"), protocol.CodeInternal},
	} {
		if got := jailOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("map %v = %v, want %s", tc.err, got, tc.code)
		}
	}
	if !strings.Contains(jailOperationError(jail.ErrInvalidParams).Error(), "invalid") {
		t.Fatal("mapped error lost message")
	}
}

func TestJailHandlerBaseValidationAndLock(t *testing.T) {
	if _, err := NewJailHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewJailHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewJailHandler = %v, %v", handler, err)
	}
	operations, ok := handler.backend.(*jailOperations)
	if !ok || operations.runtimeDir != helper.DefaultRuntimeJailDir {
		t.Fatalf("backend = %#v", handler.backend)
	}
	ctx := context.Background()
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	call := &Call{Peer: helper.PeerIdentity{UID: 1000}, Framework: framework}
	params := jailStartParams()
	if err := validateJailStart(call, params); err != nil {
		t.Fatalf("valid start validation = %v", err)
	}
	defaultMode := params
	defaultMode.RuntimeMode = ""
	if err := validateJailStart(call, defaultMode); err != nil {
		t.Fatalf("default mode validation = %v", err)
	}
	invalid := []struct {
		name   string
		mutate func(*helper.JailStartParams)
		policy func(*helper.Policy)
		code   protocol.ErrorCode
	}{
		{"id", func(p *helper.JailStartParams) { p.ID = "bad" }, nil, protocol.CodeInvalidArgument},
		{"name", func(p *helper.JailStartParams) { p.Name = "bad name" }, nil, protocol.CodeInvalidArgument},
		{"dataset", func(p *helper.JailStartParams) { p.Dataset = "outside" }, nil, protocol.CodeUnauthorized},
		{"runtime", func(*helper.JailStartParams) {}, func(p *helper.Policy) {
			p.Managed.RuntimeDirs = []string{"/tmp"}
		}, protocol.CodeInternal},
		{"address", func(p *helper.JailStartParams) { p.Address = "bad" }, nil, protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			local, _, _ := testFramework(t)
			local.policy.Managed.Datasets = framework.policy.Managed.Datasets
			local.policy.Managed.RuntimeDirs = framework.policy.Managed.RuntimeDirs
			if tc.policy != nil {
				tc.policy(local.policy)
			}
			input := params
			tc.mutate(&input)
			if err := validateJailStart(&Call{Framework: local}, input); errorCodeOf(err) != tc.code {
				t.Fatalf("validation error = %v, want %s", err, tc.code)
			}
		})
	}
	if err := validateJailRef("demo"); err != nil {
		t.Fatalf("valid ref = %v", err)
	}
	if err := validateJailRef("bad name"); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid ref = %v", err)
	}
	if err := validateOptionalJailID(""); err != nil {
		t.Fatalf("empty id = %v", err)
	}
	if err := validateOptionalJailID("a1b2c3d4e5"); err != nil {
		t.Fatalf("valid id = %v", err)
	}
	if err := validateOptionalJailID("bad"); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid id = %v", err)
	}
	if _, err := withJailLock(ctx, nil, []string{"x"}, func() (any, error) { return nil, nil }); err == nil {
		t.Fatal("nil call lock accepted")
	}
	if _, err := withJailLock(ctx, &Call{}, []string{"x"}, func() (any, error) { return nil, nil }); err == nil {
		t.Fatal("nil framework lock accepted")
	}
	unlock, err := framework.Locks().Acquire(ctx, "jail:x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := withJailLock(cancelledHandlerContext(), call, []string{"x"},
		func() (any, error) { return nil, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lock = %v", err)
	}
	unlock()
	if _, err := withJailLock(ctx, call, []string{"y"}, func() (any, error) {
		return "ok", nil
	}); err != nil {
		t.Fatalf("successful lock = %v", err)
	}
}

func cancelledHandlerContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func jailOwnershipRecord(id, name string, owner uint32) helper.OwnershipRecord {
	now := time.Now().UTC()
	return helper.OwnershipRecord{
		ID: id, Kind: "jail", Name: name, OwnerUID: owner,
		State: "active", CreatedAt: now, UpdatedAt: now,
	}
}
