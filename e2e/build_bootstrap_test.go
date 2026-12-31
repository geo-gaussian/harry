//go:build freebsd

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/state"
)

// TestBuildBootstrapEnvironment covers the transient BuildBootstrapContext
// contract from data-model.md: image_env/runtime_env isolation, default_applied
// for shell and exec forms, explicit image/command override sources, no
// persisted bootstrap state and cache hits without build jail starts.
func TestBuildBootstrapEnvironment(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 39, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	defaultDir := phase2CopyFixture(t, filepath.Join(h.root, "e2e", "testdata", "bootstrap", "default"))
	first := phase2BuildAndLoad(ctx, t, cli, env, "bootstrap-default:latest", defaultDir)
	if value, exists := first.Config.Env["ASSUME_ALWAYS_YES"]; exists {
		t.Fatalf("default bootstrap leaked into image metadata: %q", value)
	}
	for _, name := range []string{state.ImagesName, state.EventsName, state.BuildsName} {
		data, err := os.ReadFile(filepath.Join(env.dataDir, name))
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("reading %s: %v", name, err)
		}
		if strings.Contains(string(data), "ASSUME_ALWAYS_YES") {
			t.Fatalf("bootstrap leaked into %s: %s", name, data)
		}
	}
	if got := bootstrapRunOutput(ctx, t, cli, env, "bootstrap-default-check",
		"bootstrap-default:latest", "/bootstrap-shell-default", "/bootstrap-exec-default"); got != "yes\nyes\n" {
		t.Fatalf("default bootstrap output = %q, want shell and exec yes values", got)
	}
	phase2RequireNoBuildResidue(ctx, t, env)

	eventsBefore := len(loadFailureEvents(t, env.dataDir))
	second := phase2Build(ctx, t, cli, env.config, "bootstrap-default:latest", defaultDir)
	requireQuickstartExit(t, second, "cache-hit bootstrap build")
	requireQuickstartOutput(t, second.stdout, "built "+first.Identity)
	hits, steps := phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
	if hits < 3 || steps != 0 {
		t.Fatalf("cache-hit events: hits=%d steps=%d, want at least 3 hits and no steps", hits, steps)
	}
	phase2RequireNoBuildResidue(ctx, t, env)

	imageDir := phase2CopyFixture(t, filepath.Join(h.root, "e2e", "testdata", "bootstrap", "image-override"))
	imageOverride := phase2BuildAndLoad(ctx, t, cli, env, "bootstrap-image:latest", imageDir)
	if imageOverride.Config.Env["ASSUME_ALWAYS_YES"] != "no" {
		t.Fatalf("image override metadata = %+v", imageOverride.Config.Env)
	}
	if got := bootstrapRunOutput(ctx, t, cli, env, "bootstrap-image-check",
		"bootstrap-image:latest", "/bootstrap-image-shell", "/bootstrap-image-exec"); got != "no\nno\n" {
		t.Fatalf("image override output = %q, want two no values", got)
	}

	commandDir := phase2CopyFixture(t, filepath.Join(h.root, "e2e", "testdata", "bootstrap", "command-override"))
	commandOverride := phase2BuildAndLoad(ctx, t, cli, env, "bootstrap-command:latest", commandDir)
	if _, exists := commandOverride.Config.Env["ASSUME_ALWAYS_YES"]; exists {
		t.Fatalf("command override persisted into metadata: %+v", commandOverride.Config.Env)
	}
	if got := bootstrapRunOutput(ctx, t, cli, env, "bootstrap-command-check",
		"bootstrap-command:latest", "/bootstrap-command-shell", "/bootstrap-command-exec"); got != "no\nno\n" {
		t.Fatalf("command override output = %q, want two no values", got)
	}
	phase2RequireNoBuildResidue(ctx, t, env)
}

func bootstrapRunOutput(
	ctx context.Context, t *testing.T, cli string, env *failureEnvironment,
	name, tag string, files ...string,
) string {
	t.Helper()
	run := runQuickstartCLI(ctx, t, cli, env.config, "run", "-i", "--name", name,
		tag, "/bin/sh", "-c", "cat "+strings.Join(files, " "))
	requireQuickstartExit(t, run, "run "+name)
	remove := runQuickstartCLI(ctx, t, cli, env.config, "rm", name)
	requireQuickstartExit(t, remove, "rm "+name)
	return run.stdout
}
