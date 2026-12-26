//go:build freebsd

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func pruneFixture(h *harness, parts ...string) string {
	return filepath.Join(append([]string{h.root, "e2e", "testdata", "prune"}, parts...)...)
}

func pruneImageRecords(ctx context.Context, t *testing.T, env *failureEnvironment) []jail.Image {
	t.Helper()
	return append([]jail.Image(nil), phase2Images(ctx, t, env).Images...)
}

func TestPruneImageSystemAndProtectionFailureCoverage(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 37, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}

	parent := phase2BuildAndLoad(ctx, t, cli, env, "prune-parent:latest", pruneFixture(h))
	child := phase2BuildAndLoad(ctx, t, cli, env, "prune-child:latest", pruneFixture(h, "child"))
	runtimeImage := phase2BuildAndLoad(ctx, t, cli, env, "phase3-prune:runtime", pruneFixture(h, "runtime"))
	otherImage := phase2BuildAndLoad(ctx, t, cli, env, "phase3-prune:other",
		filepath.Join(h.root, "e2e", "testdata", "lifecycle"))

	requireQuickstartExit(t, run("volume", "create", "prune-named"), "volume create prune-named")
	requireQuickstartExit(t, run("volume", "create", "prune-named-unused"), "volume create prune-named-unused")
	runningResult := run("run", "-d", "--name", "prune-running", "-v", "prune-named:/named",
		"phase3-prune:runtime", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, runningResult, "run prune-running")
	runningID := strings.TrimSpace(runningResult.stdout)
	waitForJail(ctx, t, jail.New(h.host), "prune-running")
	runningRecord := lifecycleRecord(t, ctx, env, runningID)
	var runningAnonymous string
	for _, mount := range runningRecord.Mounts {
		if mount.Destination == "/var/lib/app" {
			runningAnonymous = mount.VolumeName
		}
	}
	if runningAnonymous == "" {
		t.Fatalf("running jail has no image anonymous volume: %+v", runningRecord.Mounts)
	}

	stopped := lifecycleCreate(ctx, t, cli, env.config, env, "freebsd:14.5-RELEASE",
		"prune-stopped", "/bin/sleep", "300")
	busy := lifecycleCreate(ctx, t, cli, env.config, env, "freebsd:14.5-RELEASE",
		"prune-busy", "/bin/sleep", "300")

	anonRun := run("run", "-d", "--name", "prune-anon-source", "phase3-prune:runtime",
		"/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, anonRun, "run prune-anon-source")
	waitForJail(ctx, t, jail.New(h.host), "prune-anon-source")
	anonRecord := lifecycleRecord(t, ctx, env, strings.TrimSpace(anonRun.stdout))
	var unreferencedAnonymous string
	for _, mount := range anonRecord.Mounts {
		if mount.Destination == "/var/lib/app" {
			unreferencedAnonymous = mount.VolumeName
		}
	}
	if unreferencedAnonymous == "" || unreferencedAnonymous == runningAnonymous {
		t.Fatalf("unreferenced anonymous volume = %q, running = %q", unreferencedAnonymous, runningAnonymous)
	}
	requireQuickstartExit(t, run("stop", "prune-anon-source"), "stop prune-anon-source")
	requireQuickstartExit(t, run("rm", "prune-anon-source"), "rm prune-anon-source")
	requireJailRemoved(t, ctx, env, anonRecord)
	unreferencedVolume := findTestVolume(t, loadTestVolumes(t, env), unreferencedAnonymous)

	datasets := zfs.New(h.host)
	mountpoint, err := datasets.GetProperty(ctx, busy.Dataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading busy clone mountpoint: %v", err)
	}
	hold := filepath.Join(mountpoint, "prune-hold")
	if err := os.MkdirAll(hold, 0o755); err != nil {
		t.Fatalf("creating busy hold directory: %v", err)
	}
	holdMounted := false
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cleanupCancel()
		if holdMounted {
			_, _ = h.host.Run(cleanupCtx, "/sbin/umount", hold)
		}
		_ = os.RemoveAll(hold)
	})
	runHostCommand(ctx, t, h, "/sbin/mount", "-t", "nullfs", "/tmp", hold)
	holdMounted = true

	imagesBefore := len(pruneImageRecords(ctx, t, env))
	noForce := run("image", "prune", "--all")
	if noForce.exit == 0 || !strings.Contains(noForce.stderr, "confirmation") {
		t.Fatalf("image prune without force = exit %d stderr %q", noForce.exit, noForce.stderr)
	}
	invalidFilter := run("image", "prune", "--all", "--force", "--filter", "dangling=maybe")
	if invalidFilter.exit == 0 || !strings.Contains(invalidFilter.stderr, "invalid dangling filter") {
		t.Fatalf("image prune invalid filter = exit %d stderr %q", invalidFilter.exit, invalidFilter.stderr)
	}
	if got := len(pruneImageRecords(ctx, t, env)); got != imagesBefore {
		t.Fatalf("rejected image prunes changed image count: %d -> %d", imagesBefore, got)
	}

	dependentProtected := run("image", "prune", "--all", "--force", "--filter", "label=org.example.prune=yes")
	requireQuickstartExit(t, dependentProtected, "image prune protected parent")
	requireQuickstartOutput(t, dependentProtected.stdout, "image prune-child:latest@sha256:", "Reclaimed ")
	if strings.Contains(dependentProtected.stdout, "prune-parent") {
		t.Fatalf("image prune removed dependent parent:\n%s", dependentProtected.stdout)
	}
	phase2LoadImage(ctx, t, env, "prune-parent:latest")
	phase2RequireNoImage(ctx, t, env, "prune-child:latest")
	if exists, err := datasets.Exists(ctx, child.Dataset); err != nil || exists {
		t.Fatalf("child image dataset %s exists=%v err=%v", child.Dataset, exists, err)
	}
	requireLifecycleEvent(t, env, "image.prune", child.Identity, state.OutcomeSuccess, nil)
	untilFilter := run("image", "prune", "--all", "--force", "--filter", "until=1h")
	requireQuickstartExit(t, untilFilter, "image prune until filter")
	if strings.TrimSpace(untilFilter.stdout) != "" {
		t.Fatalf("image prune until filter selected recent images:\n%s", untilFilter.stdout)
	}

	removeParent := run("image", "prune", "--all", "--force", "--filter", "label=org.example.prune=yes")
	requireQuickstartExit(t, removeParent, "image prune parent filter")
	requireQuickstartOutput(t, removeParent.stdout, "image prune-parent:latest@sha256:", "Reclaimed ")
	phase2RequireNoImage(ctx, t, env, "prune-parent:latest")
	if exists, err := datasets.Exists(ctx, parent.Dataset); err != nil || exists {
		t.Fatalf("parent image dataset %s exists=%v err=%v", parent.Dataset, exists, err)
	}

	removeOther := run("image", "prune", "--all", "--force")
	requireQuickstartExit(t, removeOther, "image prune all")
	requireQuickstartOutput(t, removeOther.stdout, "image phase3-prune:other@sha256:", "Reclaimed ")
	phase2RequireNoImage(ctx, t, env, "phase3-prune:other")
	if exists, err := datasets.Exists(ctx, otherImage.Dataset); err != nil || exists {
		t.Fatalf("other image dataset %s exists=%v err=%v", otherImage.Dataset, exists, err)
	}
	phase2LoadImage(ctx, t, env, "phase3-prune:runtime")
	phase2LoadImage(ctx, t, env, "freebsd:14.5-RELEASE")
	if runtimeImage.Dataset == "" || runningAnonymous == "" {
		t.Fatal("runtime image or anonymous mount metadata is missing")
	}

	stateBeforeSystem := phase2Images(ctx, t, env)
	stoppedNoForce := run("system", "prune", "--all", "--volumes")
	if stoppedNoForce.exit == 0 || !strings.Contains(stoppedNoForce.stderr, "confirmation") {
		t.Fatalf("system prune without force = exit %d stderr %q", stoppedNoForce.exit, stoppedNoForce.stderr)
	}
	invalidSystemFilter := run("system", "prune", "--force", "--filter", "name=bad")
	if invalidSystemFilter.exit == 0 || !strings.Contains(invalidSystemFilter.stderr, "unsupported system prune filter") {
		t.Fatalf("system prune invalid filter = exit %d stderr %q", invalidSystemFilter.exit, invalidSystemFilter.stderr)
	}
	if after := phase2Images(ctx, t, env); len(after.Images) != len(stateBeforeSystem.Images) ||
		len(after.Layers) != len(stateBeforeSystem.Layers) {
		t.Fatalf("rejected system prune changed images: %+v -> %+v", stateBeforeSystem, after)
	}
	if current := lifecycleRecord(t, ctx, env, stopped.ID); current.State != jail.StateStopped {
		t.Fatalf("rejected system prune changed stopped jail: %+v", current)
	}
	findTestVolume(t, loadTestVolumes(t, env), unreferencedAnonymous)

	failedSystem := run("system", "prune", "--all", "--volumes", "--force")
	if failedSystem.exit == 0 || !strings.Contains(failedSystem.stderr, "busy") ||
		!strings.Contains(failedSystem.stderr, "prune-busy") {
		t.Fatalf("failed system prune = exit %d stdout=%q stderr=%q",
			failedSystem.exit, failedSystem.stdout, failedSystem.stderr)
	}
	requireQuickstartOutput(t, failedSystem.stdout,
		"jail "+stopped.ID+" prune-stopped", "volume "+unreferencedAnonymous, "Reclaimed ")
	if strings.Contains(failedSystem.stdout, "phase3-prune:runtime") {
		t.Fatalf("system prune removed used runtime image:\n%s", failedSystem.stdout)
	}
	phase2RequireNoImage(ctx, t, env, "phase3-prune:other")
	requireLifecycleEvent(t, env, "image.prune", otherImage.Identity, state.OutcomeSuccess, nil)
	phase2LoadImage(ctx, t, env, "phase3-prune:runtime")
	phase2LoadImage(ctx, t, env, "freebsd:14.5-RELEASE")
	requireJailRemoved(t, ctx, env, stopped)
	requireTestNoJail(t, ctx, env, "prune-stopped")
	if exists, err := datasets.Exists(ctx, unreferencedVolume.Dataset); err != nil || exists {
		t.Fatalf("unreferenced anonymous dataset %s exists=%v err=%v", unreferencedVolume.Dataset, exists, err)
	}
	requireNoTestVolume(t, loadTestVolumes(t, env), unreferencedAnonymous)
	volumes := loadTestVolumes(t, env)
	findTestVolume(t, volumes, "prune-named")
	findTestVolume(t, volumes, "prune-named-unused")
	findTestVolume(t, volumes, runningAnonymous)
	if current := lifecycleRecord(t, ctx, env, busy.ID); current.State != jail.StateStopped {
		t.Fatalf("busy jail changed after failed prune: %+v", current)
	}
	if exists, err := datasets.Exists(ctx, busy.Dataset); err != nil || !exists {
		t.Fatalf("busy clone %s should remain (exists=%v err=%v)", busy.Dataset, exists, err)
	}
	requirePSStatus(ctx, t, cli, env.config, runningID, "prune-running", "running")
	requireLifecycleEvent(t, env, "jail.prune", stopped.ID, state.OutcomeSuccess, nil)
	requireLifecycleEvent(t, env, "volume.prune", unreferencedVolume.ID, state.OutcomeSuccess, nil)

	if result, err := h.host.Run(ctx, "/sbin/umount", hold); err != nil || result.ExitCode != 0 {
		t.Fatalf("unmounting prune hold: %v: %s", err, result.Stderr)
	}
	holdMounted = false
	retry := run("system", "prune", "--all", "--volumes", "--force")
	requireQuickstartExit(t, retry, "system prune retry")
	requireQuickstartOutput(t, retry.stdout, "jail "+busy.ID+" prune-busy", "Reclaimed ")
	requireJailRemoved(t, ctx, env, busy)
	requireLifecycleEvent(t, env, "jail.prune", busy.ID, state.OutcomeSuccess, nil)

	requireQuickstartExit(t, run("stop", "prune-running"), "stop prune-running")
	requireQuickstartExit(t, run("rm", "-v", "prune-running"), "rm prune-running")
	requireJailRemoved(t, ctx, env, runningRecord)
	requireNoTestVolume(t, loadTestVolumes(t, env), runningAnonymous)
	cleanupImages := run("image", "prune", "--all", "--force")
	requireQuickstartExit(t, cleanupImages, "cleanup runtime image")
	requireQuickstartOutput(t, cleanupImages.stdout, "image phase3-prune:runtime@sha256:")
	phase2RequireNoImage(ctx, t, env, "phase3-prune:runtime")
	cleanupBase := run("image", "prune", "--all", "--force")
	requireQuickstartExit(t, cleanupBase, "cleanup base image")
	requireQuickstartOutput(t, cleanupBase.stdout, "image freebsd:14.5-RELEASE@sha256:")
	phase2RequireNoImage(ctx, t, env, "freebsd:14.5-RELEASE")
	if records := phase2Images(ctx, t, env); len(records.Images) != 0 || len(records.Layers) != 0 {
		t.Fatalf("unexpected images or layers after cleanup: %+v", records)
	}
	requireQuickstartExit(t, run("volume", "rm", "prune-named", "prune-named-unused"), "remove named volumes")
	if volumes := loadTestVolumes(t, env); len(volumes) != 0 {
		t.Fatalf("volumes remain after cleanup: %+v", volumes)
	}
	if datasets := volumeDatasets(t, ctx, env); len(datasets) != 0 {
		t.Fatalf("volume datasets remain after cleanup: %v", datasets)
	}
	phase2RequireNoBuildResidue(ctx, t, env)
	requireNoLifecycleResidue(t, ctx, env)
}
