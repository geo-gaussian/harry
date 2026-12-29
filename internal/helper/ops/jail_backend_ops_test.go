package ops

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

func TestJailBackendRename(t *testing.T) {
	ctx := context.Background()
	operations, manager, _, runtimeDir := jailBackendFixture(t)
	config := filepath.Join(runtimeDir, "demo.conf")
	if err := os.WriteFile(config, []byte("demo {\n\tpath = \"/tank/mount\";\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "demo", NewName: "renamed",
	}); err != nil {
		t.Fatalf("stopped Rename = %v", err)
	}
	newConfig := filepath.Join(runtimeDir, "renamed.conf")
	data, err := os.ReadFile(newConfig)
	if err != nil || !strings.Contains(string(data), "renamed {") ||
		!strings.Contains(string(data), `path = "/tank/mount"`) {
		t.Fatalf("renamed config = %q, %v", data, err)
	}
	if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old config remained: %v", err)
	}
	if len(manager.renameCalls) != 0 {
		t.Fatalf("stopped Rename called host: %v", manager.renameCalls)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "renamed", NewName: "renamed",
	}); err != nil {
		t.Fatalf("same-name Rename = %v", err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "absent", NewName: "missing",
	}); err != nil {
		t.Fatalf("configless Rename = %v", err)
	}
	manager.listResult = []jail.Runtime{{Name: "live"}}
	if err := os.WriteFile(filepath.Join(runtimeDir, "live.conf"),
		[]byte("live {\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "live", NewName: "new",
	}); err != nil || strings.Join(manager.renameCalls, ",") != "live>new" {
		t.Fatalf("live Rename = %v calls=%v", err, manager.renameCalls)
	}
	manager.renameErr = errors.New("rename")
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "live", NewName: "new2",
	}); !errors.Is(err, manager.renameErr) {
		t.Fatalf("host Rename error = %v", err)
	}
	manager.renameErr = nil
	if err := operations.Rename(cancelledContext(), helper.JailRenameParams{
		Ref: "new", NewName: "other",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Rename = %v", err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "bad name", NewName: "other",
	}); err == nil {
		t.Fatal("invalid Rename ref accepted")
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "new", NewName: "bad name",
	}); err == nil {
		t.Fatal("invalid Rename target accepted")
	}
	manager.listErr = errors.New("list")
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "new", NewName: "other",
	}); !errors.Is(err, manager.listErr) {
		t.Fatalf("Rename list error = %v", err)
	}
	manager.listErr = nil
	if err := os.Mkdir(filepath.Join(runtimeDir, "dir.conf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "dir", NewName: "other",
	}); err == nil || !strings.Contains(err.Error(), "reading jail config") {
		t.Fatalf("Rename config read error = %v", err)
	}

	// Config write and old-removal failures roll back live renames.
	operations, manager, _, runtimeDir = jailBackendFixture(t)
	manager.listResult = []jail.Runtime{{Name: "live"}}
	old := filepath.Join(runtimeDir, "live.conf")
	if err := os.WriteFile(old, []byte("live {\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(runtimeDir, "blocked.conf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "live", NewName: "blocked",
	}); err == nil || strings.Join(manager.renameCalls, ",") != "live>blocked,blocked>live" {
		t.Fatalf("Rename write rollback = %v calls=%v", err, manager.renameCalls)
	}
	manager.renameCalls = nil
	operations.removeFile = func(path string) error {
		if path == old {
			return errors.New("old remove")
		}
		return os.Remove(path)
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "live", NewName: "fresh",
	}); err == nil || strings.Join(manager.renameCalls, ",") != "live>fresh,fresh>live" {
		t.Fatalf("Rename remove rollback = %v calls=%v", err, manager.renameCalls)
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, "fresh.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new config residue = %v", err)
	}
	manager.renameCalls = nil
	manager.renameHook = func(ref, newName string) error {
		if ref == "fresh" && newName == "live" {
			return errors.New("rollback")
		}
		return nil
	}
	if err := operations.Rename(ctx, helper.JailRenameParams{
		Ref: "live", NewName: "fresh",
	}); err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("Rename rollback join = %v", err)
	}

}

func TestJailBackendExecTopAndPause(t *testing.T) {
	ctx := context.Background()
	operations, manager, _, _ := jailBackendFixture(t)
	var out, errOut bytes.Buffer
	manager.execStreamHook = func(stdin io.Reader, stdout, stderr io.Writer) (runner.Result, error) {
		data := []byte(nil)
		if stdin != nil {
			data, _ = io.ReadAll(stdin)
		}
		_, _ = stdout.Write(append([]byte("in:"), data...))
		_, _ = stderr.Write([]byte("err"))
		return runner.Result{ExitCode: 7}, nil
	}
	code, err := operations.Exec(ctx, helper.JailExecParams{
		Ref: "demo", Command: []string{"/bin/cat"}, Attached: true,
	}, strings.NewReader("data"), &out, &errOut)
	if err != nil || code != 7 || out.String() != "in:data" || errOut.String() != "err" ||
		manager.execStreamRef != "demo" || strings.Join(manager.execStreamCmd, " ") != "/bin/cat" {
		t.Fatalf("Exec = %d, %v out=%q err=%q", code, err, out.String(), errOut.String())
	}
	if _, err := operations.Exec(
		cancelledContext(), helper.JailExecParams{}, nil, nil, nil,
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Exec = %v", err)
	}
	manager.execStreamHook = nil
	manager.execStreamErr = errors.New("exec")
	if _, err := operations.Exec(
		ctx, helper.JailExecParams{Ref: "demo"}, nil, nil, nil,
	); !errors.Is(err, manager.execStreamErr) {
		t.Fatalf("Exec error = %v", err)
	}
	manager.execStreamErr = nil
	manager.execStreamHook = func(_ io.Reader, stdout, stderr io.Writer) (runner.Result, error) {
		_, _ = stdout.Write([]byte("ps"))
		_, _ = stderr.Write([]byte("warn"))
		return runner.Result{ExitCode: 4}, nil
	}
	var topOut bytes.Buffer
	top, err := operations.Top(ctx, "demo", []string{"-ax"}, &topOut)
	if err != nil || top.ExitCode != 4 || top.Stderr != "warn" || topOut.String() != "ps" ||
		strings.Join(manager.execStreamCmd, " ") != "/bin/ps -ax" {
		t.Fatalf("Top = %+v, %v out=%q", top, err, topOut.String())
	}
	if _, err := operations.Top(cancelledContext(), "demo", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Top = %v", err)
	}
	manager.execStreamHook = nil
	manager.execStreamErr = errors.New("top")
	if _, err := operations.Top(ctx, "demo", nil, nil); !errors.Is(err, manager.execStreamErr) {
		t.Fatalf("Top error = %v", err)
	}

	manager.execErr = nil
	manager.execResult = runner.Result{ExitCode: 0}
	if err := operations.Pause(ctx, "demo"); err != nil ||
		manager.execRef != "demo" || strings.Join(manager.execCommand, " ") != "/bin/kill -STOP -1" ||
		manager.execAttached {
		t.Fatalf("Pause = %v command=%v", err, manager.execCommand)
	}
	if err := operations.Unpause(ctx, "demo"); err != nil ||
		strings.Join(manager.execCommand, " ") != "/bin/kill -CONT -1" {
		t.Fatalf("Unpause = %v command=%v", err, manager.execCommand)
	}
	if err := operations.Pause(cancelledContext(), "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Pause = %v", err)
	}
	manager.execErr = errors.New("signal")
	if err := operations.Pause(ctx, "demo"); !errors.Is(err, manager.execErr) {
		t.Fatalf("Pause error = %v", err)
	}
	manager.execErr = nil
	manager.execResult = runner.Result{ExitCode: 2}
	if err := operations.Pause(ctx, "demo"); err == nil ||
		!strings.Contains(err.Error(), "exit status 2") {
		t.Fatalf("Pause exit error = %v", err)
	}
	manager.execResult = runner.Result{ExitCode: 2, Stderr: []byte("denied\n")}
	if err := operations.Unpause(ctx, "demo"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("Unpause stderr error = %v", err)
	}
}

func TestJailBackendWait(t *testing.T) {
	ctx := context.Background()
	operations, manager, datasets, _ := jailBackendFixture(t)
	datasets.defaultMountpoint = t.TempDir()
	if err := os.WriteFile(filepath.Join(datasets.defaultMountpoint, ".harry-exit"),
		[]byte("3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/harry/jails/demo",
	})
	if err != nil || result.ExitCode != 3 {
		t.Fatalf("Wait = %+v, %v", result, err)
	}
	operations.sleep = func(time.Duration) {}
	manager.listHook = func(call int) ([]jail.Runtime, error) {
		if call == 1 {
			return []jail.Runtime{{Name: "demo"}}, nil
		}
		return nil, nil
	}
	if result, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/harry/jails/demo",
	}); err != nil || result.ExitCode != 3 {
		t.Fatalf("looped Wait = %+v, %v", result, err)
	}
	if _, err := operations.Wait(cancelledContext(), helper.JailWaitParams{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Wait = %v", err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	manager.listHook = nil
	manager.listResult = []jail.Runtime{{Name: "demo"}}
	operations.sleep = func(time.Duration) { cancel() }
	if _, err := operations.Wait(cancelCtx, helper.JailWaitParams{Ref: "demo"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sleep Wait = %v", err)
	}
	manager.listResult = nil
	manager.listErr = errors.New("list")
	if _, err := operations.Wait(ctx, helper.JailWaitParams{}); !errors.Is(err, manager.listErr) {
		t.Fatalf("Wait list error = %v", err)
	}
	manager.listErr = nil
	operations.sleep = func(time.Duration) {}
	datasets.getErrors["tank/x|mounted"] = errors.New("mounted")
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); err == nil {
		t.Fatal("Wait dataset error ignored")
	}
	datasets.getErrors = map[string]error{}
	datasets.mounted["tank/x"] = "no"
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); !protocolDetailCode(err, protocol.CodeUnavailable) {
		t.Fatalf("Wait unmounted = %v", err)
	}
	datasets.mounted["tank/x"] = "yes"
	datasets.defaultMountpoint = "relative"
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); !protocolDetailCode(err, protocol.CodeInvalidPath) {
		t.Fatalf("Wait bad mountpoint = %v", err)
	}
	empty := t.TempDir()
	datasets.defaultMountpoint = empty
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); !protocolDetailCode(err, protocol.CodeNotFound) {
		t.Fatalf("Wait missing exit = %v", err)
	}
	if err := os.WriteFile(filepath.Join(empty, ".harry-exit"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); !protocolDetailCode(err, protocol.CodeNotFound) {
		t.Fatalf("Wait bad exit = %v", err)
	}
	if err := os.WriteFile(filepath.Join(empty, ".harry-exit"), []byte("300"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := operations.Wait(ctx, helper.JailWaitParams{
		Ref: "demo", Dataset: "tank/x",
	}); !protocolDetailCode(err, protocol.CodeNotFound) {
		t.Fatalf("Wait out-of-range exit = %v", err)
	}
}

func protocolDetailCode(err error, code protocol.ErrorCode) bool {
	detail, ok := protocol.AsErrorDetail(err)
	return ok && detail.Code == code
}
