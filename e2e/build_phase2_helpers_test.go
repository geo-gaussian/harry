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

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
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

func phase2Build(ctx context.Context, t *testing.T, cli, config, tag, contextDir string, extra ...string) quickstartResult {
	t.Helper()
	args := []string{"build", "-t", tag}
	args = append(args, extra...)
	args = append(args, contextDir)
	return runQuickstartCLI(ctx, t, cli, config, args...)
}

func phase2BuildAndLoad(ctx context.Context, t *testing.T, cli string, env *failureEnvironment, tag, contextDir string, extra ...string) jail.Image {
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
	if output := runHostCommand(ctx, t, env.h, "/sbin/ifconfig", env.interfaceName); strings.Contains(output, env.jailAddress) {
		t.Fatalf("ephemeral build address %s remains:\n%s", env.jailAddress, output)
	}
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
