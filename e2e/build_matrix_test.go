//go:build freebsd

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestPhase2BuiltImageCommandMatrix(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 11, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	images := []struct {
		name string
		tag  string
	}{
		{name: "none", tag: "phase2-matrix-none:latest"},
		{name: "cmd-exec", tag: "phase2-matrix-cmd-exec:latest"},
		{name: "cmd-shell", tag: "phase2-matrix-cmd-shell:latest"},
		{name: "entry-exec", tag: "phase2-matrix-entry-exec:latest"},
		{name: "entry-exec-cmd-exec", tag: "phase2-matrix-entry-exec-cmd-exec:latest"},
		{name: "entry-exec-cmd-shell", tag: "phase2-matrix-entry-exec-cmd-shell:latest"},
		{name: "entry-shell", tag: "phase2-matrix-entry-shell:latest"},
		{name: "shell-env", tag: "phase2-matrix-shell-env:latest"},
		{name: "parent", tag: "phase2-matrix-parent:latest"},
		{name: "child", tag: "phase2-matrix-child:latest"},
	}
	for _, image := range images {
		result := phase2Build(ctx, t, cli, env.config, image.tag, phase2Fixture(h, "matrix", image.name))
		requireQuickstartExit(t, result, "build "+image.name)
	}
	ps := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
	requireQuickstartExit(t, ps, "ps after builds")
	if strings.Contains(ps.stdout, "hp-build-") {
		t.Fatalf("ephemeral build jail appears in ps:\n%s", ps.stdout)
	}

	noCommand := runQuickstartCLI(ctx, t, cli, env.config, "run", "-i", "--name", "matrix-none",
		"phase2-matrix-none:latest")
	if noCommand.exit == 0 {
		t.Fatal("run succeeded on an image with no command")
	}
	requireQuickstartOutput(t, noCommand.stderr, "no command to run")
	requireNoPhase2Jail(ctx, t, env, "matrix-none")

	cases := []struct {
		name    string
		tag     string
		args    []string
		command string
	}{
		{name: "cmd exec", tag: "phase2-matrix-cmd-exec:latest", command: "cmd-exec"},
		{name: "cmd shell", tag: "phase2-matrix-cmd-shell:latest", command: "cmd-shell"},
		{name: "entry exec", tag: "phase2-matrix-entry-exec:latest", command: "entry"},
		{name: "entry exec cmd exec", tag: "phase2-matrix-entry-exec-cmd-exec:latest", command: "entry cmd"},
		{
			name:    "entry exec cmd shell",
			tag:     "phase2-matrix-entry-exec-cmd-shell:latest",
			command: "entry /bin/sh -c echo cmd-shell",
		},
		{
			name:    "entry shell ignores cmd and args",
			tag:     "phase2-matrix-entry-shell:latest",
			args:    []string{"ignored-argument"},
			command: "entry-shell",
		},
		{
			name:    "runtime args replace cmd",
			tag:     "phase2-matrix-cmd-exec:latest",
			args:    []string{"/bin/echo", "runtime-override"},
			command: "runtime-override",
		},
		{
			name:    "runtime args append to entrypoint",
			tag:     "phase2-matrix-entry-exec-cmd-exec:latest",
			args:    []string{"override"},
			command: "entry override",
		},
		{name: "child entrypoint resets cmd", tag: "phase2-matrix-child:latest", command: "child"},
		{name: "custom shell", tag: "phase2-matrix-shell-env:latest", command: "shell:yes"},
	}
	for index, testCase := range cases {
		name := fmt.Sprintf("matrix-%s-%d", strings.ReplaceAll(testCase.name, " ", "-"), index)
		runArgs := append([]string{"run", "-i", "--name", name, testCase.tag}, testCase.args...)
		result := runQuickstartCLI(ctx, t, cli, env.config, runArgs...)
		if result.exit != 0 {
			t.Fatalf("%s exited %d\nstdout:\n%s\nstderr:\n%s", testCase.name, result.exit, result.stdout, result.stderr)
		}
		if got := strings.TrimSpace(result.stdout); got != testCase.command {
			t.Fatalf("%s output = %q, want %q (stderr=%s)", testCase.name, got, testCase.command, result.stderr)
		}
		requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", name), "rm "+name)
	}
	phase2RequireNoBuildResidue(ctx, t, env)
}

func requireNoPhase2Jail(ctx context.Context, t *testing.T, env *failureEnvironment, name string) {
	t.Helper()
	result := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "ps", "-a")
	requireQuickstartExit(t, result, "ps -a")
	if strings.Contains(result.stdout, name) {
		t.Fatalf("jail %s was created despite the run failure:\n%s", name, result.stdout)
	}
}
