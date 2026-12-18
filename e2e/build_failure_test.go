//go:build freebsd

package e2e

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/host"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/network"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
)

func TestPhase2BuildFailureInjection(t *testing.T) {
	h := requireHarness(t)

	t.Run("apply failure retains completed layer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 13, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:apply", phase2Fixture(h, "failure", "apply"))
		if failed.exit == 0 {
			t.Fatal("build succeeded with an unknown --chown user")
		}
		requireQuickstartOutput(t, failed.stderr, "--chown", "missinguser")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:apply")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("layers after failed build = %d, want 1 completed layer", len(images.Layers))
		}
		retained := images.Layers[0]
		phase2RequireLayerUsable(ctx, t, h, retained)

		eventsBefore := len(loadFailureEvents(t, env.dataDir))
		fixed := phase2BuildAndLoad(ctx, t, cli, env, "phase2-fail:fixed", phase2Fixture(h, "failure", "apply-fixed"))
		if len(fixed.Layers) != 2 || fixed.Layers[0] != retained.Identity {
			t.Fatalf("fixed build layers = %v, want retained first layer %s", fixed.Layers, retained.Identity)
		}
		hits, steps := phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
		if hits != 1 || steps != 1 {
			t.Fatalf("fixed build events: hits=%d steps=%d, want 1/1", hits, steps)
		}
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
	})

	t.Run("build jail network failure cleans resources", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 14, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		resolverBefore, resolverErr := os.ReadFile("/etc/resolv.conf")
		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:run", phase2Fixture(h, "failure", "run"))
		if failed.exit == 0 {
			t.Fatal("build succeeded with a failing RUN instruction")
		}
		requireQuickstartOutput(t, failed.stderr, "RUN /usr/bin/fetch", "status 1")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:run")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("layers after failed RUN = %d, want 1 completed layer", len(images.Layers))
		}
		phase2RequireLayerUsable(ctx, t, h, images.Layers[0])
		if resolverErr == nil {
			resolverAfter, err := os.ReadFile("/etc/resolv.conf")
			if err != nil || string(resolverAfter) != string(resolverBefore) {
				t.Fatalf("host resolver changed after failed build (err=%v)", err)
			}
		}
		ps := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
		requireQuickstartExit(t, ps, "ps after failed build")
		if strings.Contains(ps.stdout, "hp-build-") {
			t.Fatalf("ephemeral build jail appears in ps:\n%s", ps.stdout)
		}
	})

	t.Run("working clone failure cleans transaction", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 15, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		if err := zfs.New(h.host).Destroy(ctx, env.imageDataset, true); err != nil {
			t.Fatalf("destroying the base image dataset: %v", err)
		}
		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:clone", phase2Fixture(h, "failure", "completed"))
		if failed.exit == 0 {
			t.Fatal("build succeeded without a base image dataset")
		}
		requireQuickstartOutput(t, failed.stderr, "cloning")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:clone")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		if layers := len(phase2Images(ctx, t, env).Layers); layers != 0 {
			t.Fatalf("layers after clone failure = %d, want 0", layers)
		}
	})

	t.Run("build jail start failure cleans resources", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 18, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:jail-start", phase2Fixture(h, "failure", "jail-start"))
		if failed.exit == 0 {
			t.Fatal("build succeeded when the image could not start a build jail")
		}
		requireQuickstartOutput(t, failed.stderr, "starting build jail")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:jail-start")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		phase2RequireNoOrphanLayers(ctx, t, env)
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("layers after build jail start failure = %d, want 1 completed layer", len(images.Layers))
		}
		phase2RequireLayerUsable(ctx, t, h, images.Layers[0])
	})

	t.Run("build resolver injection failure cleans resources", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 19, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)
		resolverBefore := phase2PrepareHostResolver(t)

		contextDir := phase2CopyFixture(t, phase2Fixture(h, "failure", "resolver"))
		if err := os.Symlink("payload.txt", filepath.Join(contextDir, "resolv-link")); err != nil {
			t.Fatalf("creating the resolver symlink fixture: %v", err)
		}
		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:resolver", contextDir)
		if failed.exit == 0 {
			t.Fatal("build succeeded with a symbolic-link resolver in the working clone")
		}
		requireQuickstartOutput(t, failed.stderr, "injecting build resolver", "must not be a symbolic link")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:resolver")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		phase2RequireNoOrphanLayers(ctx, t, env)
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("layers after resolver failure = %d, want 1 completed layer", len(images.Layers))
		}
		phase2RequireLayerUsable(ctx, t, h, images.Layers[0])
		resolverAfter, err := os.ReadFile("/etc/resolv.conf")
		if err != nil || string(resolverAfter) != string(resolverBefore) {
			t.Fatalf("host resolver changed after failed build (err=%v)", err)
		}
	})

	t.Run("snapshot failure retains completed layer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 20, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		phase2BuildAndLoad(ctx, t, cli, env, "phase2-fail:snapshot-seed", phase2Fixture(h, "failure", "completed"))
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("seed build layers = %d, want 1", len(images.Layers))
		}
		retained := images.Layers[0]
		phase2RequireLayerUsable(ctx, t, h, retained)

		pending := startPhase2CLI(ctx, t, cli, env.config, "build", "-t", "phase2-fail:snapshot",
			phase2Fixture(h, "failure", "snapshot"))
		working := phase2WaitForWorkingStep(ctx, t, pending, env, 1)
		datasets := zfs.New(h.host)
		if err := datasets.Snapshot(ctx, working, "layer"); err != nil {
			t.Fatalf("injecting the conflicting working snapshot: %v", err)
		}
		mountpoint, err := datasets.GetProperty(ctx, working, "mountpoint")
		if err != nil {
			t.Fatalf("reading the working clone mountpoint: %v", err)
		}
		if err := os.WriteFile(filepath.Join(mountpoint, "hp-snapshot-ready"), []byte("ready\n"), 0o644); err != nil {
			t.Fatalf("signalling the waiting RUN step: %v", err)
		}
		failed := pending.wait(t)
		if failed.exit == 0 {
			t.Fatal("build succeeded despite an existing staging snapshot")
		}
		requireQuickstartOutput(t, failed.stderr, "snapshotting working layer", "already exists")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:snapshot")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		phase2RequireNoOrphanLayers(ctx, t, env)
		images = phase2Images(ctx, t, env)
		if len(images.Layers) != 1 || images.Layers[0].Identity != retained.Identity {
			t.Fatalf("layers after snapshot failure = %+v, want retained %s", images.Layers, retained.Identity)
		}
		phase2RequireLayerUsable(ctx, t, h, retained)
	})

	t.Run("rename failure preserves existing target and cleans working clone", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 21, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		phase2BuildAndLoad(ctx, t, cli, env, "phase2-fail:rename-seed", phase2Fixture(h, "failure", "two-layers"))
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 2 {
			t.Fatalf("seed build layers = %d, want 2", len(images.Layers))
		}
		retained := images.Layers[0]
		conflict := images.Layers[1]
		phase2RequireLayerUsable(ctx, t, h, retained)
		phase2RequireLayerUsable(ctx, t, h, conflict)

		filtered := state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion}
		for _, image := range images.Images {
			if image.Kind == jail.ImagePulled {
				filtered.Images = append(filtered.Images, image)
			}
		}
		filtered.Layers = []jail.Layer{retained}
		if err := state.New(env.dataDir).SaveImages(ctx, filtered); err != nil {
			t.Fatalf("removing the conflicting layer record: %v", err)
		}

		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:rename", phase2Fixture(h, "failure", "two-layers"))
		if failed.exit == 0 {
			t.Fatal("build succeeded when the layer rename target already existed")
		}
		requireQuickstartOutput(t, failed.stderr, "publishing layer", "renaming", "already exists")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:rename-seed")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:rename")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		images = phase2Images(ctx, t, env)
		if len(images.Layers) != 1 || images.Layers[0].Identity != retained.Identity {
			t.Fatalf("layers after rename failure = %+v, want retained %s", images.Layers, retained.Identity)
		}
		phase2RequireLayerUsable(ctx, t, h, retained)
		phase2RequireLayerUsable(ctx, t, h, conflict)
	})

	t.Run("publish failure cleans published layer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 22, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		phase2BuildAndLoad(ctx, t, cli, env, "phase2-fail:publish-seed", phase2Fixture(h, "failure", "completed"))
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("seed build layers = %d, want 1", len(images.Layers))
		}
		retained := images.Layers[0]
		phase2RequireLayerUsable(ctx, t, h, retained)

		blocker := filepath.Join(env.dataDir, "images.json.tmp")
		if err := os.Mkdir(blocker, 0o700); err != nil {
			t.Fatalf("blocking the layer state write: %v", err)
		}
		failed := phase2Build(ctx, t, cli, env.config, "phase2-fail:publish", phase2Fixture(h, "failure", "two-layers"))
		if err := os.Remove(blocker); err != nil {
			t.Fatalf("removing the layer state write blocker: %v", err)
		}
		if failed.exit == 0 {
			t.Fatal("build succeeded when recording the published layer failed")
		}
		requireQuickstartOutput(t, failed.stderr, "recording layer", "images.json.tmp")
		phase2RequireNoImage(ctx, t, env, "phase2-fail:publish")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		phase2RequireNoOrphanLayers(ctx, t, env)
		images = phase2Images(ctx, t, env)
		if len(images.Layers) != 1 || images.Layers[0].Identity != retained.Identity {
			t.Fatalf("layers after publish failure = %+v, want retained %s", images.Layers, retained.Identity)
		}
		phase2RequireLayerUsable(ctx, t, h, retained)
	})

	t.Run("interrupted build and orphan recovery", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
		defer cancel()
		env := newFailureEnvironment(t, ctx, h, 16, true, true, defaultE2EMirror)
		cli := quickstartCLIPath(t)

		built := phase2BuildAndLoad(ctx, t, cli, env, "phase2-recover:latest", phase2Fixture(h, "failure", "completed"))
		images := phase2Images(ctx, t, env)
		if len(images.Layers) != 1 {
			t.Fatalf("completed build layers = %d, want 1", len(images.Layers))
		}
		retained := images.Layers[0]
		phase2RequireLayerUsable(ctx, t, h, retained)

		id := "d00dface01"
		working := env.datasetRoot + "/build/" + id
		configPath := filepath.Join(env.dataDir, "build", id+".conf")
		jailName := "hp-build-" + id
		datasets := zfs.New(h.host)
		if err := datasets.Clone(ctx, built.Dataset+"@"+built.Snapshot, working); err != nil {
			t.Fatalf("cloning stale working dataset: %v", err)
		}
		if err := datasets.Snapshot(ctx, working, "layer"); err != nil {
			t.Fatalf("creating stale staging snapshot: %v", err)
		}
		mounted, err := datasets.GetProperty(ctx, working, "mounted")
		if err != nil {
			t.Fatalf("checking stale working clone mount: %v", err)
		}
		if mounted != "yes" {
			if err := datasets.Mount(ctx, working); err != nil {
				t.Fatalf("mounting stale working clone: %v", err)
			}
		}
		mountpoint, err := datasets.GetProperty(ctx, working, "mountpoint")
		if err != nil {
			t.Fatalf("reading stale working mountpoint: %v", err)
		}
		ruleset, err := host.DevfsRulesetNumber(host.DevfsRulesPath)
		if err != nil {
			t.Fatalf("reading the devfs ruleset number: %v", err)
		}
		config, err := jail.RenderBuildConfig(jail.BuildJailSpec{
			ID: id, Name: jailName, Path: mountpoint, DevfsRuleset: ruleset,
			ConfigPath: configPath, Address: env.jailAddress,
		})
		if err != nil {
			t.Fatalf("rendering stale build jail config: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(configPath, config, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := network.NewLoopback(h.host).AddAddress(ctx, env.interfaceName, env.jailAddress+"/24"); err != nil {
			t.Fatalf("adding stale build address: %v", err)
		}
		runHostCommand(ctx, t, h, jail.DefaultJailBinary, "-f", configPath, "-c")
		now := time.Now().UTC()
		if err := state.New(env.dataDir).SaveBuilds(ctx, state.BuildsFile{
			SchemaVersion: state.BuildsSchemaVersion,
			Builds: []jail.BuildRecord{{
				ID: id, SourcePath: phase2Fixture(h, "failure", "completed", "Jailfile"),
				Mode: "bsd", Step: 1, Parent: built.Digest, WorkingDataset: working,
				StagingSnapshot: "layer", JailName: jailName, JailConfigPath: configPath,
				Address: env.jailAddress, StartedAt: now, UpdatedAt: now,
			}},
		}); err != nil {
			t.Fatalf("saving stale build transaction: %v", err)
		}

		ps := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
		requireQuickstartExit(t, ps, "reconciling command after interrupted build")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
		if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale build config still exists (err=%v)", err)
		}
		phase2RequireLayerUsable(ctx, t, h, retained)
		phase2LoadImage(ctx, t, env, "phase2-recover:latest")
		reconcileEvents := loadFailureEvents(t, env.dataDir)
		if !phase2HasReconcileEvent(reconcileEvents, id) {
			t.Fatalf("no build.reconcile event for interrupted build %s", id)
		}

		orphanID := "0badc0de01"
		orphanDataset := env.datasetRoot + "/build/" + orphanID
		if err := datasets.Clone(ctx, built.Dataset+"@"+built.Snapshot, orphanDataset); err != nil {
			t.Fatalf("cloning orphan working dataset: %v", err)
		}
		orphanConfig := filepath.Join(env.dataDir, "build", orphanID+".conf")
		if err := os.WriteFile(orphanConfig, []byte("orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
		orphanPS := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
		requireQuickstartExit(t, orphanPS, "reconciling command after orphan build resources")
		if exists, err := datasets.Exists(ctx, orphanDataset); err != nil || exists {
			t.Fatalf("orphan working dataset %s still exists (exists=%v, err=%v)", orphanDataset, exists, err)
		}
		if _, err := os.Stat(orphanConfig); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("orphan build config still exists (err=%v)", err)
		}
		phase2RequireLayerUsable(ctx, t, h, retained)

		run := runQuickstartCLI(ctx, t, cli, env.config, "run", "-i", "--name", "recovered",
			"phase2-recover:latest", "/bin/echo", "recovered")
		requireQuickstartExit(t, run, "run preserved built image")
		if strings.TrimSpace(run.stdout) != "recovered" {
			t.Fatalf("preserved built image output = %q, want recovered", run.stdout)
		}
		requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "recovered"), "rm recovered")
		phase2RequireNoBuildResidue(ctx, t, env)
	})
}

func phase2RequireNoWorkingDatasets(ctx context.Context, t *testing.T, env *failureEnvironment) {
	t.Helper()
	names, err := zfs.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets: %v", err)
	}
	prefix := env.datasetRoot + "/build/"
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && name != strings.TrimSuffix(prefix, "/") {
			t.Fatalf("working build dataset %s remains", name)
		}
	}
}

func phase2RequireLayerUsable(ctx context.Context, t *testing.T, h *harness, layer jail.Layer) {
	t.Helper()
	datasets := zfs.New(h.host)
	exists, err := datasets.Exists(ctx, layer.Dataset)
	if err != nil || !exists {
		t.Fatalf("layer dataset %s is missing (exists=%v, err=%v)", layer.Dataset, exists, err)
	}
	snapshot, err := datasets.SnapshotExists(ctx, layer.Dataset, layer.Snapshot)
	if err != nil || !snapshot {
		t.Fatalf("layer snapshot %s@%s is missing (exists=%v, err=%v)", layer.Dataset, layer.Snapshot, snapshot, err)
	}
}

func phase2HasReconcileEvent(events []state.Event, subject string) bool {
	for _, event := range events {
		if event.Action == state.ActionBuildReconcile && event.Subject == subject {
			return true
		}
	}
	return false
}

func testHostSetupRollback(t *testing.T, h *harness) {
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 17, false, false, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	pfPath := host.DefaultPFConfPath
	backupPath := pfPath + host.BackupSuffix
	originalPF, originalPFErr := os.ReadFile(pfPath)
	originalBackup, originalBackupErr := os.ReadFile(backupPath)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), failureTimeout)
		defer cleanupCancel()
		if originalPFErr == nil {
			if err := os.WriteFile(pfPath, originalPF, 0o644); err != nil {
				t.Errorf("restoring %s: %v", pfPath, err)
			}
			result, err := h.host.Run(cleanupCtx, "/sbin/pfctl", "-f", pfPath)
			if err != nil || result.ExitCode != 0 {
				t.Errorf("reloading restored pf.conf: err=%v stderr=%s", err, result.Stderr)
			}
		} else if errors.Is(originalPFErr, os.ErrNotExist) {
			_ = os.Remove(pfPath)
		} else {
			t.Errorf("reading original pf.conf: %v", originalPFErr)
		}
		if originalBackupErr == nil {
			if err := os.WriteFile(backupPath, originalBackup, 0o644); err != nil {
				t.Errorf("restoring pf backup: %v", err)
			}
		} else if errors.Is(originalBackupErr, os.ErrNotExist) {
			_ = os.Remove(backupPath)
		} else {
			t.Errorf("reading original pf backup: %v", originalBackupErr)
		}
		_ = os.Remove(pfPath + host.TempSuffix)
	})

	invalid := "pass all\nthis-is-not-a-pf-rule\n"
	if err := os.WriteFile(pfPath, []byte(invalid), 0o644); err != nil {
		t.Fatalf("writing invalid pf.conf fixture: %v", err)
	}
	if err := os.Remove(backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clearing pf backup: %v", err)
	}
	failed := runQuickstartCLI(ctx, t, cli, env.config, "host-setup", "-y")
	if failed.exit == 0 {
		t.Fatal("host-setup succeeded with an invalid pf.conf candidate")
	}
	requireQuickstartOutput(t, failed.stderr, "pf rejected the rules", "syntax error")
	current, err := os.ReadFile(pfPath)
	if err != nil || string(current) != invalid {
		t.Fatalf("failed host-setup changed pf.conf (err=%v):\n%s", err, current)
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed host-setup created a backup (err=%v)", err)
	}
	if matches, _ := filepath.Glob("/etc/.*" + filepath.Base(pfPath) + host.TempSuffix + "*"); len(matches) != 0 {
		t.Fatalf("failed host-setup left temporary files: %v", matches)
	}
	if _, err := os.Stat(pfPath + host.TempSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed host-setup left candidate file (err=%v)", err)
	}

	validBaseline := "pass all\n"
	if err := os.WriteFile(pfPath, []byte(validBaseline), 0o644); err != nil {
		t.Fatalf("writing valid pf.conf baseline: %v", err)
	}
	recovered := runQuickstartCLI(ctx, t, cli, env.config, "host-setup", "-y")
	requireQuickstartExit(t, recovered, "host-setup after validation failure")
	requireQuickstartOutput(t, recovered.stdout, "change: update "+pfPath, "backup "+backupPath)
	contents, err := os.ReadFile(pfPath)
	if err != nil {
		t.Fatalf("reading updated pf.conf: %v", err)
	}
	requireQuickstartOutput(t, string(contents),
		host.ManagedBegin, `rdr-anchor "harry-potter/*"`, `anchor "harry-potter/*"`, "pass all")
	backup, err := os.ReadFile(backupPath)
	if err != nil || string(backup) != validBaseline {
		t.Fatalf("pf backup = %q, %v; want the pre-change baseline", backup, err)
	}
	if matches, _ := filepath.Glob("/etc/.*" + filepath.Base(pfPath) + host.TempSuffix + "*"); len(matches) != 0 {
		t.Fatalf("host-setup left temporary files: %v", matches)
	}
	anchors := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sA")
	requireQuickstartOutput(t, anchors, "harry-potter")
	second := runQuickstartCLI(ctx, t, cli, env.config, "host-setup", "-y")
	requireQuickstartExit(t, second, "idempotent host-setup")
	requireQuickstartOutput(t, second.stdout, "check: pf anchor: harry-potter")
	if strings.Contains(second.stdout, "change:") {
		t.Fatalf("second host-setup reported changes:\n%s", second.stdout)
	}
}
