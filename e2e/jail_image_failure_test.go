//go:build freebsd

package e2e

import (
	"archive/tar"
	"bytes"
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

// TestJailImageFailureAndArchiveSafety injects commit, export and import
// failures on real ZFS datasets and verifies failure events, duplicate-tag
// rules, unsafe archive rejection and zero dataset/tag residue.
func TestJailImageFailureAndArchiveSafety(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 35, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}
	manager := zfs.New(h.host)

	// Invalid commit metadata fails before pausing or mutating state.
	pauseRun := run(
		"run",
		"-d",
		"--name",
		"commit-fail",
		"freebsd:14.5-RELEASE",
		"/bin/sh",
		"-c",
		"while :; do sleep 1; done",
	)
	requireQuickstartExit(t, pauseRun, "run commit-fail")
	waitForJail(ctx, t, jail.New(h.host), "commit-fail")
	source := lifecycleRecord(t, ctx, env, "commit-fail")
	before := phase2Images(ctx, t, env)
	invalidChange := run("commit", "-c", "COPY x /y", "commit-fail", "invalid-commit:latest")
	if invalidChange.exit == 0 || !strings.Contains(invalidChange.stderr, "not a metadata instruction") {
		t.Fatalf("invalid commit change exit=%d stderr=%q", invalidChange.exit, invalidChange.stderr)
	}
	phase2RequireNoImage(ctx, t, env, "invalid-commit:latest")
	requirePSStatus(ctx, t, cli, env.config, source.ID, "commit-fail", "running")

	// A conflicting temporary snapshot makes commit fail; pause is resumed,
	// no tag/layer is published and a failure event is recorded.
	if err := manager.Snapshot(ctx, source.Dataset, "layer"); err != nil {
		t.Fatalf("injecting commit snapshot conflict: %v", err)
	}
	failedCommit := run("commit", "-p", "-m", "conflict", "commit-fail", "failed-commit:latest")
	if failedCommit.exit == 0 || !strings.Contains(failedCommit.stderr, "already exists") {
		t.Fatalf("failed commit exit=%d stderr=%q", failedCommit.exit, failedCommit.stderr)
	}
	phase2RequireNoImage(ctx, t, env, "failed-commit:latest")
	afterCommit := phase2Images(ctx, t, env)
	if len(afterCommit.Images) != len(before.Images) || len(afterCommit.Layers) != len(before.Layers) {
		t.Fatalf("failed commit changed images: %+v -> %+v", before, afterCommit)
	}
	requirePSStatus(ctx, t, cli, env.config, source.ID, "commit-fail", "running")
	requireQuickstartExit(t, run("exec", "commit-fail", "/bin/sh", "-c", "exit 0"), "exec commit-fail after resume")
	requireLifecycleEvent(t, env, "image.commit", source.ID, state.OutcomeFailure,
		map[string]any{"jail": source.ID})
	phase2RequireNoOrphanLayers(ctx, t, env)
	if exists, err := manager.SnapshotExists(ctx, source.Dataset, "layer"); err != nil || !exists {
		t.Fatalf("injected conflict snapshot was removed by commit cleanup (exists=%v err=%v)", exists, err)
	}
	requireQuickstartExit(t, run("stop", "commit-fail"), "stop commit-fail")
	requireQuickstartExit(t, run("rm", "commit-fail"), "rm commit-fail")

	// Export fails on a special file before publishing -o and preserves an
	// existing destination and host state.
	create := run("create", "--name", "export-fail", "--runtime", "rc", "freebsd:14.5-RELEASE")
	requireQuickstartExit(t, create, "create export-fail")
	exportSource := lifecycleRecord(t, ctx, env, "export-fail")
	mountpoint, err := manager.GetProperty(ctx, exportSource.Dataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading export-fail mountpoint: %v", err)
	}
	runHostCommand(ctx, t, h, "mkfifo", filepath.Join(mountpoint, "special.fifo"))
	exportDir := t.TempDir()
	exportTarget := filepath.Join(exportDir, "target.tar")
	if err := os.WriteFile(exportTarget, []byte("sentinel\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	failedExport := run("export", "-o", exportTarget, "export-fail")
	if failedExport.exit == 0 || !strings.Contains(failedExport.stderr, "special file") {
		t.Fatalf("failed export exit=%d stderr=%q", failedExport.exit, failedExport.stderr)
	}
	requireFileContent(t, exportTarget, "sentinel\n")
	if listing, err := os.ReadDir(exportDir); err != nil || len(listing) != 1 || listing[0].Name() != "target.tar" {
		t.Errorf("failed export left files: %+v, %v", listing, err)
	}
	jailImageRequireNoTransferResidue(t, ctx, env, exportSource.Dataset)
	requireLifecycleEvent(t, env, "image.export", exportSource.ID, state.OutcomeFailure,
		map[string]any{"jail": exportSource.ID})
	if err := os.Remove(filepath.Join(mountpoint, "special.fifo")); err != nil {
		t.Fatal(err)
	}
	requireQuickstartExit(t, run("rm", "export-fail"), "rm export-fail")

	// Archive validation, duplicate tags, layer reuse, stdin/gzip and
	// publication cleanup using small deterministic archives.
	archiveDir := t.TempDir()
	tarA := jailImageMakeTar(t, jailImageTarSpec{name: "a.txt", body: "alpha\n"})
	tarB := jailImageMakeTar(t, jailImageTarSpec{name: "b.txt", body: "beta\n"})
	tarC := jailImageMakeTar(t, jailImageTarSpec{name: "c.txt", body: "gamma\n"})
	pathA := jailImageWriteFile(t, archiveDir, "a.tar", tarA)
	pathB := jailImageWriteFile(t, archiveDir, "b.tar", tarB)
	pathC := jailImageWriteFile(t, archiveDir, "c.tar", tarC)
	firstA := run("import", "-m", "first", "-c", "ENV A=1", pathA, "dup:latest")
	requireQuickstartExit(t, firstA, "import dup A")
	recordA := phase2LoadImage(ctx, t, env, "dup:latest")
	layersA := len(phase2Images(ctx, t, env).Layers)
	imagesA := len(phase2Images(ctx, t, env).Images)
	copyResult := run("import", "-c", "ENV A=1", pathA, "copy:latest")
	requireQuickstartExit(t, copyResult, "import copy A")
	recordCopy := phase2LoadImage(ctx, t, env, "copy:latest")
	if recordCopy.Digest != recordA.Digest || recordCopy.Identity == recordA.Identity {
		t.Fatalf("reused copy record = %+v, want digest of %+v", recordCopy, recordA)
	}
	if layers := len(phase2Images(ctx, t, env).Layers); layers != layersA {
		t.Fatalf("layer reuse changed layer count %d -> %d", layersA, layers)
	}
	if images := len(phase2Images(ctx, t, env).Images); images != imagesA+1 {
		t.Fatalf("copy tag image count = %d, want %d", images, imagesA+1)
	}
	secondB := run("import", pathB, "dup:latest")
	requireQuickstartExit(t, secondB, "import dup B")
	recordB := phase2LoadImage(ctx, t, env, "dup:latest")
	if recordB.Digest == recordA.Digest {
		t.Fatalf("duplicate tag did not move to new digest: %+v", recordB)
	}
	afterB := phase2Images(ctx, t, env)
	if len(afterB.Layers) != layersA+1 {
		t.Fatalf("new import layer count = %d, want %d", len(afterB.Layers), layersA+1)
	}
	dupCount := 0
	for _, image := range afterB.Images {
		if image.Repository == "dup" && image.Tag == "latest" {
			dupCount++
		}
	}
	if dupCount != 1 {
		t.Fatalf("duplicate tag records = %d, want 1: %+v", dupCount, afterB.Images)
	}

	gzipData := jailImageGzip(t, tarA)
	gzipResult := runQuickstartCLIInput(ctx, t, cli, env.config, bytes.NewReader(gzipData), "import", "-", "gzip:latest")
	requireQuickstartExit(t, gzipResult, "import gzip stdin")
	gzipRecord := phase2LoadImage(ctx, t, env, "gzip:latest")
	gzipRoot, cleanupGzip := jailImageMountLayer(t, ctx, h, gzipRecord.Dataset)
	jailImageRequireLayerFile(t, filepath.Join(gzipRoot, "a.txt"), "alpha\n", 0o644)
	cleanupGzip()
	beforeInvalid := phase2Images(ctx, t, env)
	beforeDatasets, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("listing datasets before invalid imports: %v", err)
	}
	truncated := jailImageMakeTar(t, jailImageTarSpec{name: "large", body: strings.Repeat("x", 600)})
	invalidArchives := map[string][]byte{
		"traversal.tar": jailImageMakeTar(t, jailImageTarSpec{name: "../escape", body: "x"}),
		"symlink.tar": jailImageMakeTar(
			t,
			jailImageTarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "../../escape"},
		),
		"fifo.tar":      jailImageMakeTar(t, jailImageTarSpec{name: "fifo", typeflag: tar.TypeFifo}),
		"truncated.tar": truncated[:515],
		"xz.tar":        {0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00},
	}
	for name, data := range invalidArchives {
		path := jailImageWriteFile(t, archiveDir, name, data)
		result := run("import", path, "invalid:latest")
		if result.exit == 0 || !strings.Contains(result.stderr, "archive") {
			t.Fatalf("invalid %s import exit=%d stderr=%q", name, result.exit, result.stderr)
		}
		phase2RequireNoImage(ctx, t, env, "invalid:latest")
	}
	traversalPath := filepath.Join(archiveDir, "traversal.tar")
	targeted := run("import", traversalPath, "dup:latest")
	if targeted.exit == 0 {
		t.Fatal("invalid archive replaced existing duplicate tag")
	}
	unchanged := phase2LoadImage(ctx, t, env, "dup:latest")
	if unchanged.Identity != recordB.Identity {
		t.Fatalf("failed import changed existing tag: %+v -> %+v", recordB, unchanged)
	}
	for _, args := range [][]string{
		{"import", "-c", "RUN echo bad", pathC, "bad-change:latest"},
		{"import", "--platform", "linux/amd64", pathC, "bad-platform:latest"},
		{"import", "https://example.invalid/a.tar", "bad-url:latest"},
	} {
		result := run(args...)
		if result.exit == 0 {
			t.Fatalf("invalid import %v succeeded", args)
		}
	}
	afterInvalid := phase2Images(ctx, t, env)
	if len(afterInvalid.Images) != len(beforeInvalid.Images) || len(afterInvalid.Layers) != len(beforeInvalid.Layers) {
		t.Fatalf("invalid imports changed state: %+v -> %+v", beforeInvalid, afterInvalid)
	}
	afterDatasets, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("listing datasets after invalid imports: %v", err)
	}
	if strings.Join(afterDatasets, ",") != strings.Join(beforeDatasets, ",") {
		t.Fatalf("invalid imports changed datasets: %v -> %v", beforeDatasets, afterDatasets)
	}
	phase2RequireNoOrphanLayers(ctx, t, env)

	blocker := filepath.Join(env.dataDir, "images.json.tmp")
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	failedPublish := run("import", pathC, "publish:latest")
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if failedPublish.exit == 0 || !strings.Contains(failedPublish.stderr, "images.json.tmp") {
		t.Fatalf("publication failure exit=%d stderr=%q", failedPublish.exit, failedPublish.stderr)
	}
	phase2RequireNoImage(ctx, t, env, "publish:latest")
	phase2RequireNoOrphanLayers(ctx, t, env)
	failureEvents := loadFailureEvents(t, env.dataDir)
	foundImportFailure := false
	for _, event := range failureEvents {
		if event.Action == "image.import" && event.Outcome == state.OutcomeFailure {
			foundImportFailure = true
		}
	}
	if !foundImportFailure {
		t.Fatalf("no image.import failure event recorded: %+v", failureEvents)
	}
	retry := run("import", pathC, "publish:latest")
	requireQuickstartExit(t, retry, "retry import after publication failure")
	published := phase2LoadImage(ctx, t, env, "publish:latest")
	if published.Identity != strings.TrimSpace(retry.stdout) {
		t.Fatalf("retry import identity = %q, state = %s", retry.stdout, published.Identity)
	}
	phase2RequireNoOrphanLayers(ctx, t, env)
}
