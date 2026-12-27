//go:build freebsd

package e2e

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func phase2Fixture(h *harness, parts ...string) string {
	return filepath.Join(append([]string{h.root, "e2e", "testdata", "phase2"}, parts...)...)
}

func runPhase2CLIDir(ctx context.Context, t *testing.T, cli, config, dir string, args ...string) quickstartResult {
	t.Helper()
	full := append([]string{"--config", config}, args...)
	command := exec.CommandContext(ctx, cli, full...)
	command.Dir = dir
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := quickstartResult{stdout: stdout.String(), stderr: stderr.String()}
	if err == nil {
		return result
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.exit = exitErr.ExitCode()
		return result
	}
	t.Fatalf("running %s %v in %s: %v", cli, full, dir, err)
	return result
}

func phase2Build(
	ctx context.Context,
	t *testing.T,
	cli, config, tag, contextDir string,
	extra ...string,
) quickstartResult {
	t.Helper()
	args := []string{"build", "-t", tag}
	args = append(args, extra...)
	args = append(args, contextDir)
	return runQuickstartCLI(ctx, t, cli, config, args...)
}

func phase2BuildAndLoad(
	ctx context.Context,
	t *testing.T,
	cli string,
	env *failureEnvironment,
	tag, contextDir string,
	extra ...string,
) jail.Image {
	t.Helper()
	result := phase2Build(ctx, t, cli, env.config, tag, contextDir, extra...)
	requireQuickstartExit(t, result, "build "+tag)
	requireQuickstartOutput(t, result.stdout, "built "+tag+"@sha256:")
	return phase2LoadImage(ctx, t, env, tag)
}

func phase2Images(ctx context.Context, t *testing.T, env *failureEnvironment) state.ImagesFile {
	t.Helper()
	images, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images state: %v", err)
	}
	return images
}

func phase2LoadImage(ctx context.Context, t *testing.T, env *failureEnvironment, tag string) jail.Image {
	t.Helper()
	for _, record := range phase2Images(ctx, t, env).Images {
		if record.Repository+":"+record.Tag == tag {
			return record
		}
	}
	t.Fatalf("image %s is not registered", tag)
	return jail.Image{}
}

func phase2RequireNoImage(ctx context.Context, t *testing.T, env *failureEnvironment, tag string) {
	t.Helper()
	for _, record := range phase2Images(ctx, t, env).Images {
		if record.Repository+":"+record.Tag == tag {
			t.Fatalf("image %s was registered unexpectedly: %+v", tag, record)
		}
	}
}

func phase2RequireNoBuildResidue(ctx context.Context, t *testing.T, env *failureEnvironment) {
	t.Helper()
	builds, err := state.New(env.dataDir).LoadBuilds(ctx)
	if err != nil {
		t.Fatalf("loading builds state: %v", err)
	}
	if len(builds.Builds) != 0 {
		t.Fatalf("build transactions remain: %+v", builds.Builds)
	}
	entries, err := os.ReadDir(filepath.Join(env.dataDir, "build"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading build config directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".conf") {
			t.Fatalf("build config %s remains", entry.Name())
		}
	}
	runtimes, err := jail.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing jails: %v", err)
	}
	for _, runtime := range runtimes {
		if strings.HasPrefix(runtime.Name, "hp-build-") {
			t.Fatalf("ephemeral build jail %s remains", runtime.Name)
		}
	}
	if output := runHostCommand(ctx, t, env.h, "/sbin/ifconfig", env.interfaceName); strings.Contains(
		output,
		env.jailAddress,
	) {
		t.Fatalf("ephemeral build address %s remains:\n%s", env.jailAddress, output)
	}
}

type phase2Command struct {
	command  *exec.Cmd
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	finished chan struct{}
	result   quickstartResult
	err      error
}

func startPhase2CLI(ctx context.Context, t *testing.T, cli, config string, args ...string) *phase2Command {
	t.Helper()
	full := append([]string{"--config", config}, args...)
	command := exec.CommandContext(ctx, cli, full...)
	pending := &phase2Command{command: command, finished: make(chan struct{})}
	command.Stdout = &pending.stdout
	command.Stderr = &pending.stderr
	if err := command.Start(); err != nil {
		t.Fatalf("starting %s %v: %v", cli, full, err)
	}
	go func() {
		waitErr := command.Wait()
		pending.result = quickstartResult{stdout: pending.stdout.String(), stderr: pending.stderr.String()}
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				pending.result.exit = exitErr.ExitCode()
			} else {
				pending.err = waitErr
			}
		}
		close(pending.finished)
	}()
	t.Cleanup(func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
	})
	return pending
}

func (c *phase2Command) wait(t *testing.T) quickstartResult {
	t.Helper()
	<-c.finished
	if c.err != nil {
		t.Fatalf("waiting for phase 2 command: %v\nstdout:\n%s\nstderr:\n%s", c.err, c.result.stdout, c.result.stderr)
	}
	return c.result
}

func (c *phase2Command) exited() (quickstartResult, bool) {
	select {
	case <-c.finished:
		return c.result, true
	default:
		return quickstartResult{}, false
	}
}

func phase2WaitForWorkingStep(
	ctx context.Context,
	t *testing.T,
	command *phase2Command,
	env *failureEnvironment,
	step int,
) string {
	t.Helper()
	datasets := zfs.New(env.h.host)
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if result, done := command.exited(); done {
			if command.err != nil {
				t.Fatalf("waiting for phase 2 command: %v\nstdout:\n%s\nstderr:\n%s", command.err, result.stdout, result.stderr)
			}
			t.Fatalf("build exited before step %d working clone was ready (exit=%d)\nstdout:\n%s\nstderr:\n%s",
				step+1, result.exit, result.stdout, result.stderr)
		}
		builds, err := state.New(env.dataDir).LoadBuilds(ctx)
		if err == nil && len(builds.Builds) == 1 && builds.Builds[0].Step == step {
			working := builds.Builds[0].WorkingDataset
			exists, existsErr := datasets.Exists(ctx, working)
			if existsErr == nil && exists {
				mounted, mountErr := datasets.GetProperty(ctx, working, "mounted")
				if mountErr == nil && mounted == "yes" {
					return working
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the step %d working clone", step+1)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func phase2RequireNoOrphanLayers(ctx context.Context, t *testing.T, env *failureEnvironment) {
	t.Helper()
	images := phase2Images(ctx, t, env)
	expected := make(map[string]bool, len(images.Layers))
	for _, layer := range images.Layers {
		expected[layer.Dataset] = true
	}
	names, err := zfs.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets: %v", err)
	}
	prefix := env.datasetRoot + "/layers/"
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && !expected[name] {
			t.Fatalf("orphan layer dataset %s remains", name)
		}
	}
	for name := range expected {
		exists, err := zfs.New(env.h.host).Exists(ctx, name)
		if err != nil || !exists {
			t.Fatalf("recorded layer dataset %s is missing (exists=%v, err=%v)", name, exists, err)
		}
	}
}

func phase2PrepareHostResolver(t *testing.T) []byte {
	t.Helper()
	path := "/etc/resolv.conf"
	original, err := os.ReadFile(path)
	if err == nil && len(strings.TrimSpace(string(original))) > 0 {
		return original
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading %s: %v", path, err)
	}
	sentinel := []byte("nameserver 127.0.0.1\n")
	if err := os.WriteFile(path, sentinel, 0o644); err != nil {
		t.Fatalf("writing test resolver %s: %v", path, err)
	}
	t.Cleanup(func() {
		if errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(path)
			return
		}
		if restoreErr := os.WriteFile(path, original, 0o644); restoreErr != nil {
			t.Errorf("restoring %s: %v", path, restoreErr)
		}
	})
	return sentinel
}

func phase2CopyFixture(t *testing.T, source string) string {
	t.Helper()
	destination := t.TempDir()
	err := filepath.Walk(source, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copying fixture %s: %v", source, err)
	}
	return destination
}
