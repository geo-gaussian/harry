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
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

type fakeJailBackendManager struct {
	startParams    jail.Params
	startJID       int
	startErr       error
	startHook      func(jail.Params) error
	listResult     []jail.Runtime
	listErr        error
	listHook       func(call int) ([]jail.Runtime, error)
	listCalls      int
	execResult     runner.Result
	execErr        error
	execRef        string
	execCommand    []string
	execAttached   bool
	execStreamRes  runner.Result
	execStreamErr  error
	execStreamRef  string
	execStreamCmd  []string
	execStreamHook func(stdin io.Reader, stdout, stderr io.Writer) (runner.Result, error)
	stopErr        error
	stopRef        string
	stopSignal     string
	stopTimeout    time.Duration
	unmountErr     error
	unmountCalls   []string
	renameErr      error
	renameHook     func(ref, newName string) error
	renameCalls    []string
	removeErr      error
	removeCalls    []string
}

func (f *fakeJailBackendManager) Start(_ context.Context, params jail.Params) (int, error) {
	f.startParams = params
	if f.startHook != nil {
		if err := f.startHook(params); err != nil {
			return 0, err
		}
	}
	return f.startJID, f.startErr
}

func (f *fakeJailBackendManager) List(ctx context.Context) ([]jail.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.listCalls++
	if f.listHook != nil {
		return f.listHook(f.listCalls)
	}
	return f.listResult, f.listErr
}

func (f *fakeJailBackendManager) Exec(
	_ context.Context, ref string, command []string, attached bool,
) (runner.Result, error) {
	f.execRef, f.execCommand, f.execAttached = ref, command, attached
	return f.execResult, f.execErr
}

func (f *fakeJailBackendManager) ExecStream(
	_ context.Context, ref string, command []string,
	stdin io.Reader, stdout, stderr io.Writer,
) (runner.Result, error) {
	f.execStreamRef, f.execStreamCmd = ref, command
	if f.execStreamHook != nil {
		return f.execStreamHook(stdin, stdout, stderr)
	}
	return f.execStreamRes, f.execStreamErr
}

func (f *fakeJailBackendManager) Stop(
	_ context.Context, ref, signal string, timeout time.Duration,
) error {
	f.stopRef, f.stopSignal, f.stopTimeout = ref, signal, timeout
	return f.stopErr
}

func (f *fakeJailBackendManager) Unmount(_ context.Context, path string) error {
	f.unmountCalls = append(f.unmountCalls, path)
	return f.unmountErr
}

func (f *fakeJailBackendManager) Rename(_ context.Context, ref, newName string) error {
	f.renameCalls = append(f.renameCalls, ref+">"+newName)
	if f.renameHook != nil {
		return f.renameHook(ref, newName)
	}
	return f.renameErr
}

func (f *fakeJailBackendManager) Remove(_ context.Context, ref string) error {
	f.removeCalls = append(f.removeCalls, ref)
	return f.removeErr
}

func jailBackendFixture(
	t *testing.T,
) (*jailOperations, *fakeJailBackendManager, *buildBackendZFS, string) {
	t.Helper()
	root := t.TempDir()
	runtimeDir := t.TempDir()
	datasets := newBuildBackendZFS(root)
	manager := &fakeJailBackendManager{}
	operations, err := newJailOperations(datasets, manager, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	return operations, manager, datasets, runtimeDir
}

func jailStartParams() helper.JailStartParams {
	uid, gid := 1000, 1001
	return helper.JailStartParams{
		ID: "a1b2c3d4e5", Name: "demo", Dataset: "tank/harry/jails/demo",
		Hostname: "demo-host", Address: "10.0.0.2", DevfsRuleset: "10",
		RuntimeMode: jail.RuntimeEntryPoint, Command: []string{"/bin/sh", "-c", "true"},
		Env: map[string]string{"A": "1"}, WorkDir: "/work", UserID: &uid, GroupID: &gid,
		Allow: []string{"raw_sockets"},
	}
}

func TestJailBackendConstructorListStartStop(t *testing.T) {
	root := t.TempDir()
	runtimeDir := t.TempDir()
	datasets := newBuildBackendZFS(root)
	manager := &fakeJailBackendManager{}
	if _, err := newJailOperations(nil, manager, runtimeDir); err == nil {
		t.Fatal("nil datasets accepted")
	}
	if _, err := newJailOperations(datasets, nil, runtimeDir); err == nil {
		t.Fatal("nil jails accepted")
	}
	for _, invalid := range []string{"", "relative", runtimeDir + "/../x"} {
		if _, err := newJailOperations(datasets, manager, invalid); err == nil {
			t.Fatalf("runtime dir %q accepted", invalid)
		}
	}
	operations, manager, datasets, runtimeDir := jailBackendFixture(t)
	root = datasets.defaultMountpoint
	ctx := context.Background()
	if _, err := operations.List(ctx); err != nil {
		t.Fatalf("List = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := operations.List(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled List = %v", err)
	}
	manager.listErr = errors.New("list")
	if _, err := operations.List(ctx); !errors.Is(err, manager.listErr) {
		t.Fatalf("List error = %v", err)
	}
	manager.listErr = nil
	manager.startJID = 12
	params := jailStartParams()
	configPath := filepath.Join(runtimeDir, "demo.conf")
	logFile, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	result, err := operations.Start(ctx, params, logFile)
	if err != nil || result.JID != 12 {
		t.Fatalf("Start = %+v, %v", result, err)
	}
	if manager.startParams.ConfigPath != configPath ||
		manager.startParams.Path != datasets.defaultMountpoint ||
		manager.startParams.Dataset != params.Dataset || manager.startParams.IP4Addr != params.Address ||
		manager.startParams.LogWriter != logFile || manager.startParams.Attach ||
		manager.startParams.Env["A"] != "1" || manager.startParams.Allow[0] != "raw_sockets" {
		t.Fatalf("start params = %+v", manager.startParams)
	}
	script, err := os.ReadFile(filepath.Join(root, ".harry-start"))
	if err != nil || !bytes.Contains(script, []byte("true")) {
		t.Fatalf("start script = %q, %v", script, err)
	}
	params.Attach = true
	params.Name = "attached"
	params.Command = nil
	if _, err := operations.Start(ctx, params, nil); err != nil {
		t.Fatalf("attached Start = %v", err)
	}
	if manager.startParams.LogWriter != nil ||
		!bytes.Equal(mustReadJailScript(t, root), jail.RenderAttachedScript()) {
		t.Fatalf("attached Start params=%+v", manager.startParams)
	}
	runControl := jailStartParams()
	runControl.Name = "boot"
	runControl.RuntimeMode = jail.RuntimeRunControl
	runControl.Command = nil
	runControl.Attach = true
	if err := os.Remove(filepath.Join(root, ".harry-start")); err != nil {
		t.Fatal(err)
	}
	if _, err := operations.Start(ctx, runControl, nil); err != nil {
		t.Fatalf("run-control Start = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".harry-start")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run-control start script = %v", err)
	}
	defaultMode := jailStartParams()
	defaultMode.Name = "default-mode"
	defaultMode.RuntimeMode = ""
	if _, err := operations.Start(ctx, defaultMode, nil); err != nil {
		t.Fatalf("default-mode Start = %v", err)
	}
	if _, err := operations.Start(cancelled, params, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Start = %v", err)
	}
	if _, err := operations.Start(ctx, helper.JailStartParams{Name: "bad name"}, nil); err == nil {
		t.Fatal("invalid name accepted")
	}

	baseStart := jailStartParams()
	invalidStarts := []struct {
		name      string
		params    helper.JailStartParams
		configure func(*buildBackendZFS, *fakeJailBackendManager, *jailOperations)
	}{
		{"unmounted", baseStart, func(z *buildBackendZFS, _ *fakeJailBackendManager, _ *jailOperations) {
			z.mounted[params.Dataset] = "no"
		}},
		{"mounted error", baseStart, func(z *buildBackendZFS, _ *fakeJailBackendManager, _ *jailOperations) {
			z.getErrors[baseStart.Dataset+"|mounted"] = errors.New("mounted")
		}},
		{"bad mountpoint", baseStart, func(z *buildBackendZFS, _ *fakeJailBackendManager, _ *jailOperations) {
			z.defaultMountpoint = "relative"
		}},
		{"mountpoint error", baseStart, func(z *buildBackendZFS, _ *fakeJailBackendManager, _ *jailOperations) {
			z.getErrors[baseStart.Dataset+"|mountpoint"] = errors.New("mountpoint")
		}},
		{"invalid command", func() helper.JailStartParams {
			p := baseStart
			p.Command = []string{"/bin/echo", "bad\nline"}
			return p
		}(), func(*buildBackendZFS, *fakeJailBackendManager, *jailOperations) {}},
		{"invalid config", func() helper.JailStartParams {
			p := baseStart
			p.Address = "bad"
			return p
		}(), func(*buildBackendZFS, *fakeJailBackendManager, *jailOperations) {}},
		{"script write", func() helper.JailStartParams {
			p := baseStart
			p.Name = "scriptdir"
			return p
		}(), func(z *buildBackendZFS, _ *fakeJailBackendManager, o *jailOperations) {
			if err := os.Mkdir(filepath.Join(root, ".harry-start"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range invalidStarts {
		t.Run(tc.name, func(t *testing.T) {
			operations, manager, datasets, _ := jailBackendFixture(t)
			if tc.name == "script write" {
				root = datasets.defaultMountpoint
				tc.configure(datasets, manager, operations)
			} else {
				tc.configure(datasets, manager, operations)
			}
			if _, err := operations.Start(ctx, tc.params, nil); err == nil {
				t.Fatal("invalid Start succeeded")
			}
		})
	}
	// Failed start removes the config and joins cleanup failures.
	operations, manager, _, runtimeDir = jailBackendFixture(t)
	manager.startErr = errors.New("start")
	manager.startHook = func(params jail.Params) error {
		return os.WriteFile(params.ConfigPath, []byte("config"), 0o600)
	}
	if _, err := operations.Start(ctx, params, nil); !errors.Is(err, manager.startErr) {
		t.Fatalf("start failure = %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, "demo.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config residue = %v", err)
	}
	operations, manager, _, runtimeDir = jailBackendFixture(t)
	manager.startErr = errors.New("start")
	manager.startHook = func(params jail.Params) error {
		return os.WriteFile(params.ConfigPath, []byte("config"), 0o600)
	}
	operations.removeFile = func(string) error { return errors.New("remove") }
	if _, err := operations.Start(ctx, params, nil); err == nil ||
		!strings.Contains(err.Error(), "removing jail config") {
		t.Fatalf("start cleanup error = %v", err)
	}

	// Stop maps timeout and cleans devfs from the config.
	operations, manager, _, runtimeDir = jailBackendFixture(t)
	config := filepath.Join(runtimeDir, "demo.conf")
	if err := os.WriteFile(config, []byte("demo {\n\tpath = \"/tank/mount\";\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operations.Stop(ctx, helper.JailStopParams{
		Ref: "demo", Signal: "SIGTERM", TimeoutMS: 1500,
	}); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if manager.stopRef != "demo" || manager.stopSignal != "SIGTERM" ||
		manager.stopTimeout != 1500*time.Millisecond ||
		len(manager.unmountCalls) != 1 || manager.unmountCalls[0] != "/tank/mount/dev" {
		t.Fatalf("stop manager = %+v", manager)
	}
	if err := operations.Stop(ctx, helper.JailStopParams{Ref: "missing"}); err != nil ||
		len(manager.unmountCalls) != 1 {
		t.Fatalf("missing Stop = %v calls=%v", err, manager.unmountCalls)
	}
	if err := operations.Stop(ctx, helper.JailStopParams{Ref: "bad name"}); err != nil {
		t.Fatalf("invalid-ref Stop = %v", err)
	}
	if err := operations.Stop(cancelled, helper.JailStopParams{Ref: "demo"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Stop = %v", err)
	}
	manager.stopErr = errors.New("stop")
	if err := operations.Stop(ctx, helper.JailStopParams{Ref: "demo"}); !errors.Is(err, manager.stopErr) {
		t.Fatalf("Stop error = %v", err)
	}
}

func mustReadJailScript(t *testing.T, root string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".harry-start"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestJailBackendRemoveAndConfigParsing(t *testing.T) {
	ctx := context.Background()
	operations, manager, _, runtimeDir := jailBackendFixture(t)
	config := filepath.Join(runtimeDir, "demo.conf")
	if err := os.WriteFile(config, []byte("demo {\n\tpath = \"/tank/mount\";\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operations.Remove(ctx, "demo"); err != nil || len(manager.removeCalls) != 1 ||
		len(manager.unmountCalls) != 1 || manager.unmountCalls[0] != "/tank/mount/dev" {
		t.Fatalf("Remove = %v calls=%v unmounts=%v", err, manager.removeCalls, manager.unmountCalls)
	}
	if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config remained: %v", err)
	}
	manager.removeErr = jail.ErrNotFound
	if err := operations.Remove(ctx, "demo"); err != nil {
		t.Fatalf("missing Remove = %v", err)
	}
	manager.removeErr = errors.New("remove")
	operations.removeFile = func(string) error { return errors.New("file") }
	if err := operations.Remove(ctx, "demo"); err == nil ||
		!strings.Contains(err.Error(), "removing jail demo") ||
		!strings.Contains(err.Error(), "removing jail config") {
		t.Fatalf("Remove errors = %v", err)
	}
	if err := operations.Remove(cancelledContext(), "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Remove = %v", err)
	}
	if err := operations.Remove(ctx, "bad name"); err == nil {
		t.Fatal("invalid Remove ref accepted")
	}

	// Config mountpoint parsing branches.
	for _, tc := range []struct {
		content string
		want    string
	}{
		{"live {\n\tpath = \"/tank/mount\";\n}\n", "/tank/mount"},
		{"# Generated\nhost.hostname = \"x\";\npath = \"/other\";\n", "/other"},
		{"path = \"\";\n", ""},
		{"path = \"relative\";\n", ""},
		{"path = \"/bad/../path\";\n", ""},
		{"path = \"bad\\n\";\n", ""},
		{"path = \"unterminated;\n", ""},
		{"demo {\n}\n", ""},
	} {
		path := filepath.Join(t.TempDir(), "config.conf")
		if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := configMountpoint(path); got != tc.want {
			t.Fatalf("configMountpoint(%q) = %q, want %q", tc.content, got, tc.want)
		}
	}
	if configMountpoint(filepath.Join(t.TempDir(), "missing")) != "" {
		t.Fatal("missing config returned mountpoint")
	}
	if err := os.Mkdir(filepath.Join(runtimeDir, "configdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := newJailOperations(
		newBuildBackendZFS(t.TempDir()), manager, runtimeDir,
	); err != nil {
		t.Fatal(err)
	}
}

func TestHasRuntimeName(t *testing.T) {
	runtimes := []jail.Runtime{{Name: "alpha"}, {Name: "beta"}}
	if !hasRuntimeName(runtimes, "beta") {
		t.Fatal("existing runtime name not found")
	}
	if hasRuntimeName(runtimes, "missing") {
		t.Fatal("missing runtime name found")
	}
	if hasRuntimeName(nil, "alpha") {
		t.Fatal("nil runtime list matched")
	}
}

func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
