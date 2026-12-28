//go:build freebsd

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestPhase2BuildSelectionAndPolicy(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 9, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	t.Run("init scaffold", func(t *testing.T) {
		dir := t.TempDir()
		first := runPhase2CLIDir(ctx, t, cli, env.config, dir, "init")
		requireQuickstartExit(t, first, "init")
		requireQuickstartOutput(t, first.stdout, "wrote Jailfile", "next: harry build -t <repository>:<tag> .")
		starter, err := os.ReadFile(filepath.Join(dir, "Jailfile"))
		if err != nil {
			t.Fatalf("reading starter Jailfile: %v", err)
		}
		requireQuickstartOutput(t, string(starter), "FROM freebsd:14.5-RELEASE", "COPY --chown=")

		refused := runPhase2CLIDir(ctx, t, cli, env.config, dir, "init")
		if refused.exit == 0 {
			t.Fatal("init overwrote an existing Jailfile")
		}
		requireQuickstartOutput(t, refused.stderr, "Jailfile already exists")
		forced := runPhase2CLIDir(ctx, t, cli, env.config, dir, "init", "--force")
		requireQuickstartExit(t, forced, "init --force")
		requireQuickstartOutput(t, forced.stdout, "wrote Jailfile")

		variantDir := t.TempDir()
		variant := filepath.Join(variantDir, "jailfile")
		if err := os.WriteFile(variant, []byte("sentinel\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		variantRefused := runPhase2CLIDir(ctx, t, cli, env.config, variantDir, "init")
		if variantRefused.exit == 0 {
			t.Fatal("init overwrote a case-insensitive Jailfile variant")
		}
		requireQuickstartOutput(t, variantRefused.stderr, "jailfile already exists")
		if data, _ := os.ReadFile(variant); string(data) != "sentinel\n" {
			t.Fatalf("refused init changed jailfile: %q", data)
		}
		variantForced := runPhase2CLIDir(ctx, t, cli, env.config, variantDir, "init", "--force")
		requireQuickstartExit(t, variantForced, "init --force variant")
		requireQuickstartOutput(t, variantForced.stdout, "wrote jailfile")
		if _, err := os.Stat(filepath.Join(variantDir, "Jailfile")); !os.IsNotExist(err) {
			t.Fatalf("forced init created a second canonical Jailfile (err=%v)", err)
		}
		invalid := runPhase2CLIDir(ctx, t, cli, env.config, dir, "init", "extra")
		if invalid.exit == 0 || strings.TrimSpace(invalid.stderr) == "" {
			t.Fatalf("init accepted an argument: exit=%d stderr=%q", invalid.exit, invalid.stderr)
		}
	})

	t.Run("discovery precedence modes and flags", func(t *testing.T) {
		cases := []struct {
			tag      string
			fixture  string
			extra    []string
			selected string
			mode     string
			label    string
		}{
			{tag: "phase2-select:jail", fixture: "precedence", selected: "Jailfile", mode: "bsd", label: "jailfile"},
			{tag: "phase2-select:pot", fixture: "pot-precedence", selected: "Potfile", mode: "bsd", label: "potfile"},
			{
				tag:      "phase2-select:docker",
				fixture:  "only-docker",
				selected: "Dockerfile",
				mode:     "docker",
				label:    "dockerfile",
			},
			{tag: "phase2-select:variants", fixture: "variants", selected: "Jailfile", mode: "bsd", label: "canonical"},
			{
				tag:      "phase2-select:explicit",
				fixture:  "explicit",
				extra:    []string{"-f", filepath.Join(phase2Fixture(h, "selection", "explicit"), "custom.docker")},
				selected: "custom.docker",
				mode:     "docker",
				label:    "custom",
			},
			{
				tag:      "phase2-select:forced-docker",
				fixture:  "pot-precedence",
				extra:    []string{"--strict-docker-mode"},
				selected: "Potfile",
				mode:     "docker",
				label:    "potfile",
			},
			{
				tag:      "phase2-select:forced-bsd",
				fixture:  "only-docker",
				extra:    []string{"--strict-bsd-mode"},
				selected: "Dockerfile",
				mode:     "bsd",
				label:    "dockerfile",
			},
		}
		variantsDir := t.TempDir()
		variantSource, err := os.ReadFile(phase2Fixture(h, "selection", "variants", "Jailfile"))
		if err != nil {
			t.Fatalf("reading case-variant fixture: %v", err)
		}
		for _, name := range []string{"Jailfile", "jailfile"} {
			if err := os.WriteFile(filepath.Join(variantsDir, name), variantSource, 0o600); err != nil {
				t.Fatalf("writing case variant %s: %v", name, err)
			}
		}
		for _, testCase := range cases {
			dir := phase2Fixture(h, "selection", testCase.fixture)
			if testCase.fixture == "variants" {
				dir = variantsDir
			}
			result := phase2Build(ctx, t, cli, env.config, testCase.tag, dir, testCase.extra...)
			requireQuickstartExit(t, result, "build "+testCase.tag)
			requireQuickstartOutput(t, result.stdout,
				"using "+filepath.Join(dir, testCase.selected)+" ("+testCase.mode+" mode)",
				"built "+testCase.tag+"@sha256:")
			if testCase.fixture == "variants" {
				requireQuickstartOutput(t, result.stdout,
					"warning: multiple case variants found: Jailfile, jailfile; using Jailfile")
			}
			image := phase2LoadImage(ctx, t, env, testCase.tag)
			if image.Config.Labels["origin"] != testCase.label {
				t.Errorf("%s labels = %v, want origin=%s", testCase.tag, image.Config.Labels, testCase.label)
			}
		}

		imagesBefore := phase2Images(ctx, t, env)
		conflict := phase2Build(
			ctx,
			t,
			cli,
			env.config,
			"phase2-select:conflict",
			phase2Fixture(h, "selection", "only-docker"),
			"--strict-docker-mode",
			"--strict-bsd-mode",
		)
		if conflict.exit == 0 {
			t.Fatal("build accepted both strict mode flags")
		}
		requireQuickstartOutput(t, conflict.stderr, "cannot be combined")
		missingFile := phase2Build(
			ctx,
			t,
			cli,
			env.config,
			"phase2-select:missing",
			phase2Fixture(h, "selection", "precedence"),
			"-f",
			filepath.Join(phase2Fixture(h, "selection", "precedence"), "missing"),
		)
		if missingFile.exit == 0 {
			t.Fatal("build accepted a missing explicit build file")
		}
		requireQuickstartOutput(t, missingFile.stderr, "does not exist")
		unsupported := phase2Build(
			ctx,
			t,
			cli,
			env.config,
			"phase2-select:target",
			phase2Fixture(h, "selection", "precedence"),
			"--target",
			"stage",
		)
		if unsupported.exit == 0 {
			t.Fatal("build accepted an unsupported Phase 6 flag")
		}
		requireQuickstartOutput(t, unsupported.stderr, "--target is not supported in Phase 2")
		for _, tag := range []string{"phase2-select:conflict", "phase2-select:missing", "phase2-select:target"} {
			phase2RequireNoImage(ctx, t, env, tag)
		}
		imagesAfter := phase2Images(ctx, t, env)
		if len(imagesAfter.Images) != len(imagesBefore.Images) || len(imagesAfter.Layers) != len(imagesBefore.Layers) {
			t.Errorf("rejected builds changed state: images %d->%d layers %d->%d",
				len(imagesBefore.Images), len(imagesAfter.Images), len(imagesBefore.Layers), len(imagesAfter.Layers))
		}
		phase2RequireNoBuildResidue(ctx, t, env)
	})

	t.Run("runtime directives and phase 6 failures", func(t *testing.T) {
		built := phase2Build(ctx, t, cli, env.config, "phase2-select:deferred", phase2Fixture(h, "deferred"))
		requireQuickstartExit(t, built, "runtime directive build")
		requireQuickstartOutput(t, built.stdout, "built phase2-select:deferred@sha256:")
		if strings.Contains(built.stdout, "deferred to Phase 3") || strings.Contains(built.stderr, "deferred") {
			t.Errorf("runtime directives still deferred: stdout=%q stderr=%q", built.stdout, built.stderr)
		}
		image := phase2LoadImage(ctx, t, env, "phase2-select:deferred")
		if image.Config.Labels["role"] != "web" || strings.Join(image.Config.Volumes, ",") != "/data" ||
			image.Config.StopSignal != "SIGTERM" || image.Config.Healthcheck == nil ||
			image.Config.Healthcheck.Form != jail.CommandShell ||
			image.Config.Healthcheck.Command != "/bin/true" ||
			image.Config.Healthcheck.Interval != "30s" || image.Config.Healthcheck.Retries != 3 ||
			image.Config.HealthcheckCleared {
			t.Errorf("runtime directive metadata = %+v", image.Config)
		}

		before := phase2Images(ctx, t, env)
		phase6 := phase2Build(ctx, t, cli, env.config, "phase2-select:phase6", phase2Fixture(h, "invalid", "phase6"))
		if phase6.exit == 0 {
			t.Fatal("build accepted Phase 6 syntax")
		}
		requireQuickstartOutput(t, phase6.stderr, "line 2: ARG", "Phase 6")
		badSyntax := phase2Build(ctx, t, cli, env.config, "phase2-select:syntax", phase2Fixture(h, "invalid", "syntax"))
		if badSyntax.exit == 0 {
			t.Fatal("build accepted unknown instruction syntax")
		}
		requireQuickstartOutput(t, badSyntax.stderr, "line 2", "unknown instruction")
		phase2RequireNoImage(ctx, t, env, "phase2-select:phase6")
		phase2RequireNoImage(ctx, t, env, "phase2-select:syntax")
		after := phase2Images(ctx, t, env)
		if len(after.Images) != len(before.Images) || len(after.Layers) != len(before.Layers) {
			t.Errorf("rejected builds changed state: images %d->%d layers %d->%d",
				len(before.Images), len(after.Images), len(before.Layers), len(after.Layers))
		}
		phase2RequireNoBuildResidue(ctx, t, env)
	})
}

func TestPhase2BuildDirectivesModifiersAndLifecycle(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 10, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	built := phase2BuildAndLoad(ctx, t, cli, env, "phase2-app:latest", phase2Fixture(h, "context"))
	if built.Kind != jail.ImageBuilt || len(built.Layers) == 0 || built.Dataset == "" {
		t.Fatalf("built image = %+v", built)
	}
	config := built.Config
	if config.Env["APP_HOME"] != "/opt/app" || config.Env["SECRET"] != "do-not-print" ||
		config.WorkDir != "/opt/app" || config.User != "daemon:daemon" ||
		config.Labels["org.example.role"] != "web" ||
		config.Maintainer != "example@example.invalid" ||
		strings.Join(config.Shell, " ") != "/usr/bin/env HP_SHELL=yes /bin/sh -c" ||
		strings.Join(config.Expose, ",") != "8080/tcp" {
		t.Fatalf("built config = %+v", config)
	}
	if config.UserID == nil || config.GroupID == nil {
		t.Fatalf("built user IDs = %v, %v", config.UserID, config.GroupID)
	}
	uid, gid := *config.UserID, *config.GroupID
	if uid == 0 || gid == 0 {
		t.Fatalf("daemon resolved to root: uid=%d gid=%d", uid, gid)
	}

	mountpoint, err := zfs.New(h.host).GetProperty(ctx, built.Dataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading built layer mountpoint: %v", err)
	}
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "app.conf"), "mode=test\nvalue=one\n", 0o640, uid, gid)
	for _, missing := range []string{"opt/app/app.tmp", "opt/app/files/ignored.tmp"} {
		if _, err := os.Lstat(filepath.Join(mountpoint, filepath.FromSlash(missing))); !os.IsNotExist(err) {
			t.Errorf("excluded path %s exists (err=%v)", missing, err)
		}
	}
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "files", "a.txt"), "alpha\n", 0o644, 0, 0)
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "bundle", "hello.txt"), "archive-hello\n", 0o644, 0, 0)
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "bundle", "sub", "nested.txt"), "nested\n", 0o600, 0, 0)
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "env.txt"), "/opt/app\n", 0o644, 0, 0)
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "shell.txt"), "yes\n", 0o644, 0, 0)
	requireLayerFile(t, filepath.Join(mountpoint, "opt", "app", "pwd.txt"), "/opt/app\n", 0o644, 0, 0)
	requireLayerFile(
		t,
		filepath.Join(mountpoint, "opt", "app", "writable", "uid.txt"),
		strconv.Itoa(uid)+"\n",
		0o644,
		uid,
		gid,
	)
	requireLayerFile(
		t,
		filepath.Join(mountpoint, "opt", "app", "writable", "gid.txt"),
		strconv.Itoa(gid)+"\n",
		0o644,
		uid,
		gid,
	)

	if raw, err := os.ReadFile(filepath.Join(env.dataDir, "events.jsonl")); err != nil ||
		strings.Contains(string(raw), "do-not-print") {
		t.Errorf("events log leaked ENV value (err=%v)", err)
	}
	history := runQuickstartCLI(ctx, t, cli, env.config, "history", "phase2-app:latest")
	requireQuickstartExit(t, history, "history")
	requireQuickstartOutput(t, history.stdout,
		"LAYER", "INSTRUCTION", "FROM freebsd:14.5-RELEASE", "ENV <redacted>",
		"WORKDIR /opt/app", "COPY", "ADD", "RUN", "USER daemon:daemon", "CMD",
		"LABEL org.example.role=web", "MAINTAINER example@example.invalid",
	)
	if strings.Contains(history.stdout, "do-not-print") || strings.Contains(history.stdout, "SECRET") {
		t.Errorf("history leaked ENV metadata:\n%s", history.stdout)
	}

	wantAttached := fmt.Sprintf("%d:%d:/opt/app:/opt/app:yes", uid, gid)
	attached := runQuickstartCLI(ctx, t, cli, env.config, "run", "-i", "--name", "app", "phase2-app:latest")
	requireQuickstartExit(t, attached, "run built image")
	if strings.TrimSpace(attached.stdout) != wantAttached {
		t.Fatalf("built run output = %q, want %q (stderr=%s)", attached.stdout, wantAttached, attached.stderr)
	}
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "app"), "rm app")

	tag := runQuickstartCLI(ctx, t, cli, env.config, "tag", "phase2-app:latest", "phase2-alias:v1")
	requireQuickstartExit(t, tag, "tag")
	requireQuickstartOutput(t, tag.stdout, "phase2-alias:v1@"+built.Digest)
	aliased := phase2LoadImage(ctx, t, env, "phase2-alias:v1")
	if aliased.Digest != built.Digest || strings.Join(aliased.Layers, ",") != strings.Join(built.Layers, ",") {
		t.Fatalf("alias record = %+v, want digest/layers of %+v", aliased, built)
	}
	images := runQuickstartCLI(ctx, t, cli, env.config, "images")
	requireQuickstartExit(t, images, "images")
	requireQuickstartOutput(t, images.stdout, "IDENTITY", "DIGEST", "phase2-app:latest", "phase2-alias:v1", "sha256:")
	aliasHistory := runQuickstartCLI(ctx, t, cli, env.config, "history", "phase2-alias:v1")
	requireQuickstartExit(t, aliasHistory, "history alias")

	holder := runQuickstartCLI(ctx, t, cli, env.config, "run", "-d", "--name", "holder",
		"phase2-app:latest", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, holder, "run holder")
	waitForJail(ctx, t, jail.New(h.host), "holder")
	ps := runQuickstartCLI(ctx, t, cli, env.config, "ps")
	requireQuickstartExit(t, ps, "ps holder")
	requireQuickstartOutput(t, ps.stdout, "holder", "phase2-app:latest", "running")

	layersBeforeAliasRemoval := len(phase2Images(ctx, t, env).Layers)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rmi", "phase2-alias:v1"), "rmi alias")
	phase2RequireNoImage(ctx, t, env, "phase2-alias:v1")
	phase2LoadImage(ctx, t, env, "phase2-app:latest")
	if got := len(phase2Images(ctx, t, env).Layers); got != layersBeforeAliasRemoval {
		t.Fatalf("removing alias changed layers: %d -> %d", layersBeforeAliasRemoval, got)
	}
	refused := runQuickstartCLI(ctx, t, cli, env.config, "rmi", "phase2-app:latest")
	if refused.exit == 0 {
		t.Fatal("rmi removed an image used by a running jail")
	}
	requireQuickstartOutput(t, refused.stderr, "used by", "holder")
	phase2LoadImage(ctx, t, env, "phase2-app:latest")

	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "holder"), "stop holder")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "holder"), "rm holder")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rmi", "phase2-app:latest"), "rmi primary")
	phase2RequireNoImage(ctx, t, env, "phase2-app:latest")
	if len(phase2Images(ctx, t, env).Layers) != 0 {
		t.Fatalf("layers remain after removing the last tag: %+v", phase2Images(ctx, t, env).Layers)
	}

	web := phase2BuildAndLoad(ctx, t, cli, env, "phase2-web:latest", phase2Fixture(h, "web"))
	_ = web
	hostPort := 12000 + os.Getpid()%1000
	runWeb := runQuickstartCLI(ctx, t, cli, env.config, "run", "-d", "--name", "web",
		"-p", fmt.Sprintf("%d:80", hostPort), "phase2-web:latest")
	requireQuickstartExit(t, runWeb, "run built web image")
	webID := strings.TrimSpace(runWeb.stdout)
	waitForJail(ctx, t, jail.New(h.host), "web")
	jailsFile, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails state: %v", err)
	}
	webAddress := ""
	for _, record := range jailsFile.Jails {
		if record.Name == "web" {
			webAddress = record.Address
		}
	}
	if webAddress == "" {
		t.Fatal("web jail has no recorded address")
	}
	waitForPublishedPort(ctx, t, h, hostPort, "web", webID, webAddress)
	psWeb := runQuickstartCLI(ctx, t, cli, env.config, "ps")
	requireQuickstartExit(t, psWeb, "ps built web image")
	requireQuickstartOutput(t, psWeb.stdout, "web", "phase2-web:latest", fmt.Sprintf("%d->80/tcp", hostPort), "running")
	execWeb := runQuickstartCLI(ctx, t, cli, env.config, "exec", "web", "/bin/sh", "-c",
		"test -x /usr/local/bin/server.sh && echo ok")
	requireQuickstartExit(t, execWeb, "exec built web image")
	requireQuickstartOutput(t, execWeb.stdout, "ok")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "web"), "stop web")
	assertPublishedPortClosed(ctx, t, h, hostPort)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "web"), "rm web")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rmi", "phase2-web:latest"), "rmi web")
	phase2RequireNoBuildResidue(ctx, t, env)
}

func TestPhase2BuildCacheInvalidationAndNoCache(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 12, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	contextDir := phase2CopyFixture(t, phase2Fixture(h, "cache"))

	first := phase2BuildAndLoad(ctx, t, cli, env, "phase2-cache:latest", contextDir)
	if len(first.Layers) != 2 {
		t.Fatalf("first build layers = %v, want 2", first.Layers)
	}

	if err := os.WriteFile(filepath.Join(contextDir, "payload", "skip.tmp"),
		[]byte("changed ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventsBefore := len(loadFailureEvents(t, env.dataDir))
	excluded := phase2Build(ctx, t, cli, env.config, "phase2-cache:latest", contextDir)
	requireQuickstartExit(t, excluded, "excluded cache rebuild")
	requireQuickstartOutput(t, excluded.stdout, "built "+"phase2-cache:latest@"+first.Digest)
	if got := phase2LoadImage(ctx, t, env, "phase2-cache:latest"); got.Digest != first.Digest {
		t.Fatalf("excluded file changed digest: %s -> %s", first.Digest, got.Digest)
	}
	hits, steps := phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
	if hits != 2 || steps != 0 {
		t.Fatalf("excluded file rebuild events: hits=%d steps=%d, want 2/0", hits, steps)
	}

	if err := os.WriteFile(filepath.Join(contextDir, "files", "data.txt"), []byte("changed data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventsBefore = len(loadFailureEvents(t, env.dataDir))
	second := phase2BuildAndLoad(ctx, t, cli, env, "phase2-cache:latest", contextDir)
	if second.Digest == first.Digest {
		t.Fatal("changing a copied file did not change the image digest")
	}
	if len(second.Layers) != 2 || second.Layers[0] != first.Layers[0] || second.Layers[1] == first.Layers[1] {
		t.Fatalf("positional invalidation layers = %v, old = %v", second.Layers, first.Layers)
	}
	hits, steps = phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
	if hits != 1 || steps != 1 {
		t.Fatalf("invalidated rebuild events: hits=%d steps=%d, want 1/1", hits, steps)
	}

	beforeNoCache := phase2Images(ctx, t, env)
	noCache := phase2Build(ctx, t, cli, env.config, "phase2-cache:latest", contextDir, "--no-cache")
	requireQuickstartExit(t, noCache, "--no-cache rebuild")
	requireQuickstartOutput(t, noCache.stdout, "built phase2-cache:latest@"+second.Digest)
	afterNoCache := phase2Images(ctx, t, env)
	if len(afterNoCache.Layers) != len(beforeNoCache.Layers) {
		t.Fatalf(
			"--no-cache identical rebuild changed layers: %d -> %d",
			len(beforeNoCache.Layers),
			len(afterNoCache.Layers),
		)
	}
	phase2RequireNoBuildResidue(ctx, t, env)
}

func phase2CountEvents(events []state.Event) (hits, steps int) {
	for _, event := range events {
		switch event.Action {
		case state.ActionBuildHit:
			hits++
		case state.ActionBuildStep:
			steps++
		}
	}
	return hits, steps
}

func requireLayerFile(t *testing.T, path, content string, mode uint32, uid, gid int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if info.Mode().Perm() != os.FileMode(mode) {
		t.Errorf("%s mode = %o, want %o", path, info.Mode().Perm(), mode)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s has no syscall stat data", path)
	}
	if int(stat.Uid) != uid || int(stat.Gid) != gid {
		t.Errorf("%s owner = %d:%d, want %d:%d", path, stat.Uid, stat.Gid, uid, gid)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(data) != content {
		t.Errorf("%s content = %q, want %q", path, data, content)
	}
}
