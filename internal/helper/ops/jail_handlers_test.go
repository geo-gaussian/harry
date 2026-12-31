package ops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type handlerFakeJail struct {
	listResult []jail.Runtime
	listErr    error

	startResult helper.JailStartResult
	startErr    error
	startParams helper.JailStartParams
	startLog    *os.File

	stopParams helper.JailStopParams
	stopErr    error
	stopHook   func()

	removeRef  string
	removeErr  error
	removeHook func() error

	renameParams helper.JailRenameParams
	renameCalls  []helper.JailRenameParams
	renameErr    error
	renameHook   func(helper.JailRenameParams) error

	execParams helper.JailExecParams
	execStdin  []byte
	execStdout string
	execStderr string
	execCode   int
	execErr    error
	execHook   func(stdin io.Reader, stdout, stderr io.Writer) (int, error)

	topParams helper.JailTopParams
	topArgs   []string
	topOut    io.Writer
	topOutput string
	topCode   int
	topStderr string
	topErr    error

	pauseRef   string
	pauseErr   error
	unpauseRef string
	unpauseErr error

	waitParams helper.JailWaitParams
	waitResult helper.JailWaitResult
	waitErr    error

	copyInParams  helper.JailCopyParams
	copyInData    []byte
	copyInUID     int
	copyInGID     int
	copyInErr     error
	copyOutParams helper.JailCopyParams
	copyOutData   []byte
	copyOutErr    error
}

func (f *handlerFakeJail) List(ctx context.Context) ([]jail.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.listResult, f.listErr
}

func (f *handlerFakeJail) Start(
	_ context.Context, params helper.JailStartParams, log *os.File,
) (helper.JailStartResult, error) {
	f.startParams, f.startLog = params, log
	return f.startResult, f.startErr
}

func (f *handlerFakeJail) Stop(_ context.Context, params helper.JailStopParams) error {
	f.stopParams = params
	if f.stopHook != nil {
		f.stopHook()
	}
	return f.stopErr
}

func (f *handlerFakeJail) Remove(_ context.Context, ref string) error {
	f.removeRef = ref
	if f.removeHook != nil {
		if err := f.removeHook(); err != nil {
			return err
		}
	}
	return f.removeErr
}

func (f *handlerFakeJail) Exec(
	_ context.Context, params helper.JailExecParams,
	stdin io.Reader, stdout, stderr io.Writer,
) (int, error) {
	f.execParams = params
	if stdin != nil {
		f.execStdin, _ = io.ReadAll(stdin)
	}
	if f.execHook != nil {
		return f.execHook(stdin, stdout, stderr)
	}
	if stdout != nil && f.execStdout != "" {
		_, _ = io.WriteString(stdout, f.execStdout)
	}
	if stderr != nil && f.execStderr != "" {
		_, _ = io.WriteString(stderr, f.execStderr)
	}
	return f.execCode, f.execErr
}

func (f *handlerFakeJail) Top(
	_ context.Context, ref string, args []string, stdout io.Writer,
) (helper.JailTopResult, error) {
	f.topParams = helper.JailTopParams{Ref: ref, Args: args}
	f.topArgs, f.topOut = args, stdout
	if stdout != nil && f.topOutput != "" {
		_, _ = io.WriteString(stdout, f.topOutput)
	}
	return helper.JailTopResult{ExitCode: f.topCode, Stderr: f.topStderr}, f.topErr
}

func (f *handlerFakeJail) Pause(_ context.Context, ref string) error {
	f.pauseRef = ref
	return f.pauseErr
}

func (f *handlerFakeJail) Unpause(_ context.Context, ref string) error {
	f.unpauseRef = ref
	return f.unpauseErr
}

func (f *handlerFakeJail) Wait(
	_ context.Context, params helper.JailWaitParams,
) (helper.JailWaitResult, error) {
	f.waitParams = params
	return f.waitResult, f.waitErr
}

func (f *handlerFakeJail) Rename(_ context.Context, params helper.JailRenameParams) error {
	f.renameParams = params
	f.renameCalls = append(f.renameCalls, params)
	if f.renameHook != nil {
		return f.renameHook(params)
	}
	return f.renameErr
}

func (f *handlerFakeJail) CopyIn(
	_ context.Context, params helper.JailCopyParams, archive io.Reader,
	uid, gid int,
) error {
	f.copyInParams, f.copyInUID, f.copyInGID = params, uid, gid
	if archive != nil {
		f.copyInData, _ = io.ReadAll(archive)
	}
	return f.copyInErr
}

func (f *handlerFakeJail) CopyOut(
	_ context.Context, params helper.JailCopyParams, archive io.Writer,
) error {
	f.copyOutParams = params
	if f.copyOutErr == nil && archive != nil {
		_, _ = archive.Write(f.copyOutData)
	}
	return f.copyOutErr
}

func jailHandlerFixture(
	t *testing.T, backend *handlerFakeJail, runtimeDirs []string,
) (*Registry, *Framework, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = runtimeDirs
	framework.policy.Limits.MaxStreamBytes = 1024
	if runtimeDirs == nil {
		framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &JailHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry, framework, dir
}

func jailDispatch(
	t *testing.T, registry *Registry, ctx context.Context, uid uint32, operation string, params any,
) (any, error) {
	t.Helper()
	if operation == "build.run" && helper.RequestStreamFromContext(ctx) == nil {
		ctx = helper.WithRequestStream(ctx, &fakeImageStream{})
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: uid, GID: 1000},
		registryRequest(operation, string(raw)))
}

func saveJailRecords(t *testing.T, framework *Framework, records ...helper.OwnershipRecord) {
	t.Helper()
	file := helper.OwnershipFile{SchemaVersion: helper.HelperStateVersion, Records: records}
	if err := framework.State().SaveOwnership(file); err != nil {
		t.Fatal(err)
	}
}

func TestJailHandlerConstructionAndRegistration(t *testing.T) {
	if _, err := NewJailHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewJailHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewJailHandler = %v, %v", handler, err)
	}
	operations, ok := handler.backend.(*jailOperations)
	if !ok || operations.runtimeDir != helper.DefaultRuntimeJailDir ||
		operations.datasets == nil || operations.jails == nil {
		t.Fatalf("backend = %#v", handler.backend)
	}
	var nilHandler *JailHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&JailHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	framework, _, _ := testFramework(t)
	registry, _ := NewRegistry(framework)
	if err := handler.Register(registry); err != nil {
		t.Fatalf("real registration = %v", err)
	}
	if err := handler.Register(registry); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	if _, err := withJailLock(context.Background(), nil, []string{"x"}, func() (any, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("nil call lock accepted")
	}
	if _, err := withJailLock(context.Background(), &Call{}, []string{"x"}, func() (any, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("nil framework lock accepted")
	}
	registry, _, _ = jailHandlerFixture(t, &handlerFakeJail{}, []string{"/var/run/harry"})
	result, err := jailDispatch(t, registry, context.Background(), 1000, "jail.list", struct{}{})
	if err != nil || len(result.(helper.JailListResult).Jails) != 0 {
		t.Fatalf("prefix runtime list = %+v, %v", result, err)
	}
}

func TestJailHandlerListVisibilityAndErrors(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{listResult: []jail.Runtime{
		{JID: 1, Name: "demo", IP: "10.0.0.2"},
		{JID: 2, Name: "other", IP: "10.0.0.3"},
		{JID: 3, Name: "legacy"},
	}}
	registry, framework, dir := jailHandlerFixture(t, backend, nil)
	saveJailRecords(t, framework,
		jailOwnershipRecord("a1b2c3d4e5", "demo", 1000),
		jailOwnershipRecord("b1b2c3d4e5", "other", 2000),
	)
	result, err := jailDispatch(t, registry, ctx, 1000, "jail.list", struct{}{})
	if err != nil || len(result.(helper.JailListResult).Jails) != 1 ||
		result.(helper.JailListResult).Jails[0].Name != "demo" {
		t.Fatalf("non-root list = %+v, %v", result, err)
	}
	all, err := jailDispatch(t, registry, ctx, 0, "jail.list", struct{}{})
	if err != nil || len(all.(helper.JailListResult).Jails) != 3 {
		t.Fatalf("root list = %+v, %v", all, err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.list", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("list decode = %v", err)
	}
	backend.listErr = zfs.ErrNotFound
	_, err = jailDispatch(t, registry, ctx, 1000, "jail.list", struct{}{})
	if errorCodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("list backend error = %v", err)
	}
	backend.listErr = nil
	if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = jailDispatch(t, registry, ctx, 1000, "jail.list", struct{}{})
	if errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("corrupt list = %v", err)
	}
}

func TestJailHandlerStartOwnershipAndErrors(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{startResult: helper.JailStartResult{JID: 7}}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	params := jailStartParams()
	logFile, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	result, err := jailDispatch(t, registry,
		helper.WithRequestDescriptor(ctx, logFile), 1000, "jail.start", params)
	if err != nil || result.(helper.JailStartResult).JID != 7 || backend.startLog != logFile ||
		backend.startParams.ID != params.ID {
		t.Fatalf("start = %+v, %v", result, err)
	}
	ownership, err := framework.State().LoadOwnership()
	if err != nil || len(ownership.Records) != 1 || ownership.Records[0].OwnerUID != 1000 {
		t.Fatalf("ownership = %+v, %v", ownership, err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1001, "jail.start", params); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign start = %v", err)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("ffffffffff", "demo", 1000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("mismatched identity start = %v", err)
	}

	backend = &handlerFakeJail{startErr: errors.New("start")}
	registry, framework, _ = jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("start backend error = %v", err)
	}
	ownership, _ = framework.State().LoadOwnership()
	if len(ownership.Records) != 0 {
		t.Fatalf("failed start left ownership: %+v", ownership.Records)
	}
	saveJailRecords(t, framework, jailOwnershipRecord(params.ID, params.Name, 1000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", params); err == nil {
		t.Fatal("existing-record start error ignored")
	}
	ownership, _ = framework.State().LoadOwnership()
	if len(ownership.Records) != 1 {
		t.Fatalf("failed existing start removed ownership: %+v", ownership.Records)
	}

	invalid := []struct {
		name    string
		params  helper.JailStartParams
		code    protocol.ErrorCode
		runtime []string
		ctx     context.Context
	}{
		{"id", func() helper.JailStartParams { p := params; p.ID = "bad"; return p }(),
			protocol.CodeInvalidArgument, nil, ctx},
		{"name", func() helper.JailStartParams { p := params; p.Name = "bad name"; return p }(),
			protocol.CodeInvalidArgument, nil, ctx},
		{"dataset", func() helper.JailStartParams { p := params; p.Dataset = "outside"; return p }(),
			protocol.CodeUnauthorized, nil, ctx},
		{"runtime", params, protocol.CodeInternal, []string{"/tmp"}, ctx},
		{"address", func() helper.JailStartParams { p := params; p.Address = "bad"; return p }(),
			protocol.CodeInvalidArgument, nil, ctx},
		{"canceled lock", params, protocol.CodeCancelled, nil, cancelledHandlerContext()},
	}
	for _, tc := range invalid {
		runtimeDirs := tc.runtime
		if tc.code != protocol.CodeInternal && runtimeDirs == nil {
			runtimeDirs = []string{helper.DefaultRuntimeJailDir}
		}
		registry, _, _ := jailHandlerFixture(t, &handlerFakeJail{}, runtimeDirs)
		_, err := jailDispatch(t, registry, tc.ctx, 1000, "jail.start", tc.params)
		if tc.code == protocol.CodeCancelled {
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%s error = %v", tc.name, err)
			}
			continue
		}
		if errorCodeOf(err) != tc.code {
			t.Fatalf("%s error = %v", tc.name, err)
		}
	}
	registry, _, _ = jailHandlerFixture(t, &handlerFakeJail{}, []string{helper.DefaultRuntimeJailDir})
	defaultMode := params
	defaultMode.RuntimeMode = ""
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.start", defaultMode); err != nil {
		t.Fatalf("default-mode start = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.start", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("start decode = %v", err)
	}
}

func TestJailHandlerStopRemoveRename(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{}
	registry, framework, dir := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	params := helper.JailStopParams{Ref: "demo", Signal: "SIGTERM", TimeoutMS: 10}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop", params); err != nil ||
		backend.stopParams.Ref != "demo" {
		t.Fatalf("stop = %v params=%+v", err, backend.stopParams)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop", params); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign stop = %v", err)
	}
	backend.stopErr = errors.New("stop")
	saveJailRecords(t, framework)
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop", params); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("stop error = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.stop",
		helper.JailStopParams{Ref: "bad name"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid stop = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.stop", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("stop decode = %v", err)
	}

	backend = &handlerFakeJail{}
	registry, framework, dir = jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "demo"}); err != nil || backend.removeRef != "demo" {
		t.Fatalf("remove = %v ref=%q", err, backend.removeRef)
	}
	ownership, _ := framework.State().LoadOwnership()
	if len(ownership.Records) != 0 {
		t.Fatalf("remove kept ownership: %+v", ownership.Records)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "missing"}); err != nil {
		t.Fatalf("configless remove = %v", err)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign remove = %v", err)
	}
	saveJailRecords(t, framework)
	backend.removeErr = errors.New("remove")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("remove error = %v", err)
	}
	backend.removeErr = nil
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "demo", ID: "bad"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid remove id = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "bad name"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid remove ref = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.remove", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("remove decode = %v", err)
	}
	backend.removeHook = func() error {
		return os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.remove",
		helper.JailRefParams{Ref: "demo"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("remove ownership error = %v", err)
	}

	backend = &handlerFakeJail{}
	registry, framework, dir = jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "demo"}); err != nil ||
		len(backend.renameCalls) != 0 {
		t.Fatalf("same-name rename = %v calls=%v", err, backend.renameCalls)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "renamed"}); err != nil ||
		len(backend.renameCalls) != 1 {
		t.Fatalf("rename = %v calls=%v", err, backend.renameCalls)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "renamed"}); err != nil {
		t.Fatalf("owned rename = %v", err)
	}
	ownership, _ = framework.State().LoadOwnership()
	if len(ownership.Records) != 1 || ownership.Records[0].Name != "renamed" {
		t.Fatalf("renamed ownership = %+v", ownership.Records)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 2000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "new"}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign rename = %v", err)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000),
		jailOwnershipRecord("b1b2c3d4e5", "taken", 2000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "taken"}); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("rename conflict = %v", err)
	}
	saveJailRecords(t, framework, jailOwnershipRecord("b1b2c3d4e5", "taken", 2000))
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "taken"}); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("rename absent conflict = %v", err)
	}
	saveJailRecords(t, framework)
	backend.renameErr = errors.New("rename")
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "new"}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("rename backend error = %v", err)
	}
	backend.renameErr = nil
	backend.renameCalls = nil
	saveJailRecords(t, framework, jailOwnershipRecord("a1b2c3d4e5", "demo", 1000))
	backend.renameHook = func(params helper.JailRenameParams) error {
		if len(backend.renameCalls) == 1 {
			_ = os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
			return nil
		}
		return nil
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "new"}); errorCodeOf(err) != protocol.CodeInternal ||
		len(backend.renameCalls) != 2 {
		t.Fatalf("rename rollback = %v calls=%v", err, backend.renameCalls)
	}
	backend.renameHook = nil
	backend.renameCalls = nil
	registry, framework, _ = jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "bad name"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid rename target = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "bad name", NewName: "new"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid rename ref = %v", err)
	}
	if _, err := jailDispatch(t, registry, ctx, 1000, "jail.rename",
		helper.JailRenameParams{Ref: "demo", NewName: "new", ID: "bad"}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid rename id = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.rename", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("rename decode = %v", err)
	}
}

func TestJailCapabilityAuditDetail(t *testing.T) {
	ctx := helper.WithAuditDetail(context.Background())
	recordJailCapabilityAudit(ctx, nil)
	if got := helper.ReadAuditDetail(ctx); got != "" {
		t.Fatalf("empty capabilities detail = %q", got)
	}
	recordJailCapabilityAudit(ctx, []jail.Capability{
		jail.CapabilitySysVShm, jail.CapabilitySysVShm, "sysvipc", jail.CapabilitySysVMsg,
	})
	if got := helper.ReadAuditDetail(ctx); got != "capabilities=sysvmsg,sysvshm" {
		t.Fatalf("capabilities detail = %q", got)
	}
	recordJailCapabilityAudit(ctx, []jail.Capability{"inherit"})
	if got := helper.ReadAuditDetail(ctx); got != "capabilities=none" {
		t.Fatalf("invalid capabilities detail = %q", got)
	}
	registry, _, _ := jailHandlerFixture(t, &handlerFakeJail{}, []string{helper.DefaultRuntimeJailDir})
	malformedCtx := helper.WithAuditDetail(context.Background())
	if _, err := registry.Dispatch(malformedCtx, helper.PeerIdentity{UID: 1000},
		registryRequest("jail.start", `{"bad":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("malformed start = %v", err)
	}
	if got := helper.ReadAuditDetail(malformedCtx); got != "capabilities=none" {
		t.Fatalf("malformed capabilities detail = %q", got)
	}
}

func TestJailCapabilityValidationAndStartAuthorisation(t *testing.T) {
	ctx := context.Background()
	backend := &handlerFakeJail{startResult: helper.JailStartResult{JID: 12}}
	registry, framework, _ := jailHandlerFixture(t, backend, []string{helper.DefaultRuntimeJailDir})
	framework.policy.Policy.AllowedCapabilities = []jail.Capability{
		jail.CapabilitySysVShm, jail.CapabilitySysVMsg,
	}
	params := jailStartParams()
	params.Capabilities = []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm}
	auditCtx := helper.WithAuditDetail(ctx)
	result, err := jailDispatch(t, registry, auditCtx, 1000, "jail.start", params)
	if err != nil || result.(helper.JailStartResult).JID != 12 ||
		len(backend.startParams.Capabilities) != 2 ||
		backend.startParams.Capabilities[0] != jail.CapabilitySysVMsg ||
		helper.ReadAuditDetail(auditCtx) != "capabilities=sysvmsg,sysvshm" {
		t.Fatalf("capability start result=%+v err=%v params=%+v detail=%q",
			result, err, backend.startParams.Capabilities, helper.ReadAuditDetail(auditCtx))
	}

	deniedRegistry, deniedFramework, _ := jailHandlerFixture(
		t, &handlerFakeJail{}, []string{helper.DefaultRuntimeJailDir},
	)
	deniedFramework.policy.Policy.AllowedCapabilities = []jail.Capability{jail.CapabilitySysVShm}
	deniedCtx := helper.WithAuditDetail(ctx)
	if _, err := jailDispatch(t, deniedRegistry, deniedCtx, 1000, "jail.start", params); errorCodeOf(err) !=
		protocol.CodeUnauthorized {
		t.Fatalf("policy-denied start = %v", err)
	}
	if helper.ReadAuditDetail(deniedCtx) != "capabilities=sysvmsg,sysvshm" {
		t.Fatalf("denied audit detail = %q", helper.ReadAuditDetail(deniedCtx))
	}
	ownership, err := deniedFramework.State().LoadOwnership()
	if err != nil || len(ownership.Records) != 0 {
		t.Fatalf("denied start left ownership = %+v, %v", ownership.Records, err)
	}

	invalid := []struct {
		name         string
		capabilities []jail.Capability
		detail       string
		code         protocol.ErrorCode
	}{
		{"alias", []jail.Capability{"sysvipc"}, "capabilities=none", protocol.CodeInvalidArgument},
		{"duplicate", []jail.Capability{jail.CapabilitySysVShm, jail.CapabilitySysVShm},
			"capabilities=sysvshm", protocol.CodeInvalidArgument},
		{"unsorted", []jail.Capability{jail.CapabilitySysVShm, jail.CapabilitySysVMsg},
			"capabilities=sysvmsg,sysvshm", protocol.CodeInvalidArgument},
		{"unknown", []jail.Capability{"inherit"}, "capabilities=none", protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			params := jailStartParams()
			params.Capabilities = tc.capabilities
			registry, framework, _ := jailHandlerFixture(
				t, &handlerFakeJail{}, []string{helper.DefaultRuntimeJailDir},
			)
			framework.policy.Policy.AllowedCapabilities = []jail.Capability{
				jail.CapabilitySysVMsg, jail.CapabilitySysVSem, jail.CapabilitySysVShm,
			}
			auditCtx := helper.WithAuditDetail(ctx)
			if _, err := jailDispatch(t, registry, auditCtx, 1000, "jail.start", params); errorCodeOf(err) !=
				tc.code {
				t.Fatalf("invalid start = %v", err)
			}
			if helper.ReadAuditDetail(auditCtx) != tc.detail {
				t.Fatalf("invalid audit detail = %q, want %q",
					helper.ReadAuditDetail(auditCtx), tc.detail)
			}
			ownership, err := framework.State().LoadOwnership()
			if err != nil || len(ownership.Records) != 0 {
				t.Fatalf("invalid start left ownership = %+v, %v", ownership.Records, err)
			}
		})
	}
}

func TestJailBackendStartRendersCapabilities(t *testing.T) {
	operations, manager, _, _ := jailBackendFixture(t)
	manager.startJID = 18
	params := jailStartParams()
	params.Capabilities = []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm}
	result, err := operations.Start(context.Background(), params, nil)
	if err != nil || result.JID != 18 ||
		len(manager.startParams.Capabilities) != 2 ||
		manager.startParams.Capabilities[0] != jail.CapabilitySysVMsg {
		t.Fatalf("Start = %+v, %v params=%+v", result, err, manager.startParams.Capabilities)
	}
	config, err := jail.RenderConfig(manager.startParams)
	if err != nil {
		t.Fatal(err)
	}
	text := string(config)
	if !strings.Contains(text, "sysvshm = \"new\";") ||
		!strings.Contains(text, "sysvmsg = \"new\";") ||
		strings.Contains(text, "allow.sysvipc") || strings.Contains(text, "inherit") {
		t.Fatalf("rendered config = %s", config)
	}
}
