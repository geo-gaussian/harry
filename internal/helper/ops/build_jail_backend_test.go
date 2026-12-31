package ops

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

type fakeBuildJailManager struct {
	runResult    jail.BuildJailResult
	runErr       error
	removeErr    error
	unmountErr   error
	spec         jail.BuildJailSpec
	runCalls     int
	removeCalls  []string
	unmountCalls []string
	onRun        func(jail.BuildJailSpec) error
}

func (f *fakeBuildJailManager) Run(
	_ context.Context, spec jail.BuildJailSpec,
) (jail.BuildJailResult, error) {
	f.runCalls++
	f.spec = spec
	if f.onRun != nil {
		if err := f.onRun(spec); err != nil {
			return jail.BuildJailResult{}, err
		}
	}
	return f.runResult, f.runErr
}

func (f *fakeBuildJailManager) Remove(_ context.Context, ref string) error {
	f.removeCalls = append(f.removeCalls, ref)
	return f.removeErr
}

func (f *fakeBuildJailManager) Unmount(_ context.Context, path string) error {
	f.unmountCalls = append(f.unmountCalls, path)
	return f.unmountErr
}

func buildJailTestBackend(
	t *testing.T, root, runtimeDir string,
) (*buildJailOperations, *fakeBuildJailManager, *buildBackendZFS) {
	t.Helper()
	datasets := newBuildBackendZFS(root)
	jails := &fakeBuildJailManager{}
	operations, err := newBuildJailOperations(datasets, jails, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	return operations, jails, datasets
}

func TestBuildJailOperationsConstructorAndRun(t *testing.T) {
	root := t.TempDir()
	runtimeDir := t.TempDir()
	datasets := newBuildBackendZFS(root)
	jails := &fakeBuildJailManager{}
	if _, err := newBuildJailOperations(nil, jails, runtimeDir); err == nil {
		t.Fatal("nil datasets accepted")
	}
	if _, err := newBuildJailOperations(datasets, nil, runtimeDir); err == nil {
		t.Fatal("nil jails accepted")
	}
	for _, invalid := range []string{"", "relative", runtimeDir + "/../x"} {
		if _, err := newBuildJailOperations(datasets, jails, invalid); err == nil {
			t.Fatalf("invalid runtime dir %q accepted", invalid)
		}
	}
	operations, jails, datasets := buildJailTestBackend(t, root, runtimeDir)
	ctx := context.Background()
	params := helper.BuildRunParams{
		WorkingDataset: "tank/harry/build/a1b2c3d4e5", BuildID: "a1b2c3d4e5",
		DevfsRuleset: "4", Address: "10.0.0.2", NetworkCIDR: "10.50.0.0/24",
		NetworkMode: jail.NetworkModeVNET,
		NetworkEndpoints: []jail.NetworkEndpoint{{
			NetworkID: "abcdef0123", NetworkName: "harry",
			EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b", IPAddress: "10.50.0.2",
		}},
		Command: []string{"/bin/sh", "-c", "true"},
		Env:     map[string]string{"A": "1"}, WorkDir: "/work", UserID: intPtr(1000),
		GroupID: intPtr(1001), ResolverConfig: []byte("nameserver 127.0.0.1\n"),
	}
	jails.runResult = jail.BuildJailResult{ExitCode: 3}
	var stdout, stderr bytes.Buffer
	params.Stdout, params.Stderr = &stdout, &stderr
	jails.onRun = func(spec jail.BuildJailSpec) error {
		if spec.Stdout == nil || spec.Stderr == nil {
			return errors.New("stream writers missing")
		}
		_, _ = spec.Stdout.Write([]byte("out"))
		_, _ = spec.Stderr.Write([]byte("err"))
		return os.WriteFile(spec.ConfigPath, []byte("config"), 0o600)
	}
	result, err := operations.Run(ctx, params)
	if err != nil || result.ExitCode != 3 || stdout.String() != "out" || stderr.String() != "err" {
		t.Fatalf("Run = %+v, %v stdout=%q stderr=%q", result, err, stdout.String(), stderr.String())
	}
	if jails.spec.Name != "hp-build-a1b2c3d4e5" || jails.spec.Path != root ||
		jails.spec.WorkingDataset != params.WorkingDataset ||
		jails.spec.ConfigPath != filepath.Join(runtimeDir, "hp-build-a1b2c3d4e5.conf") ||
		jails.spec.Address != params.Address || jails.spec.DevfsRuleset != "4" ||
		jails.spec.NetworkMode != jail.NetworkModeVNET ||
		jails.spec.NetworkCIDR != "10.50.0.0/24" || len(jails.spec.Networks) != 1 ||
		jails.spec.Networks[0].EpairJail != "hvb1b2c3d4b" ||
		strings.Join(jails.spec.Command, " ") != "/bin/sh -c true" ||
		jails.spec.Env["A"] != "1" || jails.spec.WorkDir != "/work" ||
		jails.spec.UserID == nil || *jails.spec.UserID != 1000 ||
		jails.spec.GroupID == nil || *jails.spec.GroupID != 1001 ||
		string(jails.spec.ResolverConfig) != "nameserver 127.0.0.1\n" {
		t.Fatalf("spec = %+v", jails.spec)
	}
	if _, err := os.Stat(jails.spec.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config remained after run: %v", err)
	}
	if len(jails.removeCalls) != 1 || jails.removeCalls[0] != jails.spec.Name ||
		len(jails.unmountCalls) != 1 || jails.unmountCalls[0] != filepath.Join(root, "dev") {
		t.Fatalf("cleanup calls = %v %v", jails.removeCalls, jails.unmountCalls)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := operations.Run(cancelled, params); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled run = %v", err)
	}
	invalidID := params
	invalidID.BuildID = "bad"
	if _, err := operations.Run(ctx, invalidID); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid build id = %v", err)
	}
	datasets.mounted[params.WorkingDataset] = "no"
	if _, err := operations.Run(ctx, params); errorCodeOf(err) != protocol.CodeUnavailable {
		t.Fatalf("unmounted run = %v", err)
	}
	datasets.mounted[params.WorkingDataset] = "yes"
	jails.runErr = errors.New("run failed")
	jails.removeErr = errors.New("remove failed")
	if _, err := operations.Run(ctx, params); !errors.Is(err, jails.runErr) ||
		!errors.Is(err, jails.removeErr) {
		t.Fatalf("run cleanup join = %v", err)
	}
	jails.runErr = nil
	jails.removeErr = jail.ErrNotFound
	jails.unmountErr = errors.New("unmount failed")
	jails.onRun = func(spec jail.BuildJailSpec) error {
		if err := os.MkdirAll(spec.ConfigPath, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(spec.ConfigPath, "child"), []byte("x"), 0o600)
	}
	if _, err := operations.Run(ctx, params); err == nil ||
		!strings.Contains(err.Error(), "removing build jail config") {
		t.Fatalf("config cleanup error = %v", err)
	}
}

func intPtr(value int) *int { return &value }

func TestBuildJailOperationsPublishAndCleanup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	runtimeDir := t.TempDir()
	operations, jails, datasets := buildJailTestBackend(t, root, runtimeDir)
	work := "tank/harry/build/a1b2c3d4e5"
	layerID := "sha256:" + strings.Repeat("b", 64)
	layerDataset := "tank/harry/layers/" + strings.Repeat("b", 64)
	datasets.datasets[work] = true
	publishParams := helper.BuildPublishParams{
		DatasetRoot: "tank/harry", WorkingDataset: work, LayerIdentity: layerID,
		Parent: "sha256:" + strings.Repeat("a", 64), Mode: "docker",
	}
	published, err := operations.Publish(ctx, publishParams)
	if err != nil || !published.Published || published.LayerDataset != layerDataset {
		t.Fatalf("Publish = %+v, %v", published, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := operations.Publish(cancelled, publishParams); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled publish = %v", err)
	}
	if _, err := operations.Publish(ctx, helper.BuildPublishParams{}); err == nil {
		t.Fatal("invalid publish accepted")
	}

	datasets.datasets[work] = true
	datasets.datasets[layerDataset] = true
	datasets.mountpoints[work] = root
	configPath := filepath.Join(runtimeDir, "hp-build-a1b2c3d4e5.conf")
	if err := os.WriteFile(configPath, []byte("config"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operations.Cleanup(ctx, helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5", WorkingDataset: work, LayerDataset: layerDataset,
	}); err != nil {
		t.Fatalf("Cleanup = %v", err)
	}
	if datasets.datasets[work] || datasets.datasets[layerDataset] {
		t.Fatalf("datasets remained: %+v", datasets.datasets)
	}
	if len(jails.unmountCalls) == 0 ||
		jails.unmountCalls[len(jails.unmountCalls)-1] != filepath.Join(root, "dev") {
		t.Fatalf("unmount calls = %v", jails.unmountCalls)
	}
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config remained: %v", err)
	}
	if err := operations.Cleanup(cancelled, helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled cleanup = %v", err)
	}
	if err := operations.Cleanup(ctx, helper.BuildCleanupParams{
		BuildID: "bad",
	}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("invalid cleanup = %v", err)
	}
	// Missing datasets and config are already clean.
	if err := operations.Cleanup(ctx, helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5", WorkingDataset: work, LayerDataset: layerDataset,
	}); err != nil {
		t.Fatalf("idempotent Cleanup = %v", err)
	}

	failingOperations, failingJails, failing := buildJailTestBackend(t, root, runtimeDir)
	failing.datasets[work] = true
	failing.datasets[layerDataset] = true
	failing.mountpoints[work] = "relative"
	failing.destroyErr = errors.New("destroy failed")
	failingJails.removeErr = errors.New("jail remove failed")
	err = failingOperations.Cleanup(ctx, helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5", WorkingDataset: work, LayerDataset: layerDataset,
	})
	if errorCodeOf(err) != protocol.CodeInternal || !strings.Contains(err.Error(), "destroy failed") ||
		!strings.Contains(err.Error(), "jail remove failed") {
		t.Fatalf("failing cleanup = %v", err)
	}
	failing.destroyErr = nil
	failingJails.removeErr = nil
	failingJails.unmountErr = nil
	failing.getErrors[work+"|mountpoint"] = errors.New("mountpoint failed")
	if err := failingOperations.Cleanup(ctx, helper.BuildCleanupParams{
		BuildID: "a1b2c3d4e5", WorkingDataset: work,
	}); err != nil {
		t.Fatalf("mountpoint cleanup error = %v", err)
	}
}
