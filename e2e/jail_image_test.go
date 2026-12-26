//go:build freebsd

package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type jailImageTarRecord struct {
	typeflag byte
	mode     int64
	linkname string
	body     string
}

type jailImageTarSpec struct {
	name     string
	typeflag byte
	mode     int64
	body     string
	linkname string
}

func jailImageMakeTar(t *testing.T, specs ...jailImageTarSpec) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, spec := range specs {
		typeflag := spec.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := spec.mode
		if mode == 0 {
			switch typeflag {
			case tar.TypeDir:
				mode = 0o755
			case tar.TypeSymlink:
				mode = 0o777
			default:
				mode = 0o644
			}
		}
		size := int64(len(spec.body))
		if typeflag != tar.TypeReg {
			size = 0
		}
		header := &tar.Header{
			Name: spec.name, Typeflag: typeflag, Mode: mode, Size: size, Linkname: spec.linkname,
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatalf("writing tar header %q: %v", spec.name, err)
		}
		if typeflag == tar.TypeReg {
			if _, err := writer.Write([]byte(spec.body)); err != nil {
				t.Fatalf("writing tar body %q: %v", spec.name, err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing tar: %v", err)
	}
	return buffer.Bytes()
}

func jailImageGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func jailImageWriteFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func jailImageReadTar(t *testing.T, archive string, capture map[string]bool) map[string]jailImageTarRecord {
	t.Helper()
	file, err := os.Open(archive)
	if err != nil {
		t.Fatalf("opening exported tar %s: %v", archive, err)
	}
	defer func() { _ = file.Close() }()
	reader := tar.NewReader(file)
	records := make(map[string]jailImageTarRecord)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading exported tar %s: %v", archive, err)
		}
		if header.Name == "" || strings.HasPrefix(header.Name, "/") ||
			path.Clean(header.Name) == ".." || strings.HasPrefix(path.Clean(header.Name), "../") {
			t.Fatalf("exported tar has unsafe name %q", header.Name)
		}
		record := jailImageTarRecord{
			typeflag: header.Typeflag, mode: header.Mode, linkname: header.Linkname,
		}
		switch header.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
			if capture[header.Name] {
				data, err := io.ReadAll(reader)
				if err != nil {
					t.Fatalf("reading exported entry %s: %v", header.Name, err)
				}
				record.body = string(data)
			} else if _, err := io.Copy(io.Discard, reader); err != nil {
				t.Fatalf("discarding exported entry %s: %v", header.Name, err)
			}
		case tar.TypeDir, tar.TypeSymlink, tar.TypeLink:
		default:
			t.Fatalf("exported tar entry %s has unsupported type %q", header.Name, header.Typeflag)
		}
		if _, exists := records[header.Name]; exists {
			t.Fatalf("exported tar repeats entry %s", header.Name)
		}
		records[header.Name] = record
	}
	return records
}

func jailImageRequireSafeLinks(t *testing.T, records map[string]jailImageTarRecord) {
	t.Helper()
	for name, record := range records {
		if record.typeflag != tar.TypeSymlink {
			continue
		}
		if record.linkname == "" || strings.HasPrefix(record.linkname, "/") {
			t.Fatalf("exported symlink %s has unsafe target %q", name, record.linkname)
		}
		resolved := path.Clean(path.Join(path.Dir(name), record.linkname))
		if resolved == ".." || strings.HasPrefix(resolved, "../") {
			t.Fatalf("exported symlink %s target %q escapes the archive", name, record.linkname)
		}
	}
}

func jailImageRequireNoTransferResidue(t *testing.T, ctx context.Context, env *failureEnvironment, datasets ...string) {
	t.Helper()
	manager := zfs.New(env.h.host)
	names, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("listing datasets for transfer residue: %v", err)
	}
	for _, name := range names {
		if strings.Contains(name, "-export-") {
			t.Fatalf("temporary export dataset %s remains", name)
		}
	}
	for _, dataset := range datasets {
		snapshots, err := manager.ListSnapshots(ctx, dataset)
		if err != nil {
			t.Fatalf("listing snapshots of %s: %v", dataset, err)
		}
		for _, snapshot := range snapshots {
			if snapshot == "layer" || strings.HasPrefix(snapshot, "harry-export-") {
				t.Fatalf("temporary transfer snapshot %s@%s remains", dataset, snapshot)
			}
		}
	}
}

func jailImageMountLayer(t *testing.T, ctx context.Context, h *harness, dataset string) (string, func()) {
	t.Helper()
	manager := zfs.New(h.host)
	exists, err := manager.Exists(ctx, dataset)
	if err != nil || !exists {
		t.Fatalf("layer dataset %s exists=%v err=%v", dataset, exists, err)
	}
	mounted, err := manager.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		t.Fatalf("checking mount of %s: %v", dataset, err)
	}
	cleanup := func() {}
	if mounted != "yes" {
		if err := manager.Mount(ctx, dataset); err != nil {
			t.Fatalf("mounting %s: %v", dataset, err)
		}
		cleanup = func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = manager.Unmount(cleanupCtx, dataset, true)
		}
	}
	mountpoint, err := manager.GetProperty(ctx, dataset, "mountpoint")
	if err != nil {
		cleanup()
		t.Fatalf("reading mountpoint of %s: %v", dataset, err)
	}
	return mountpoint, cleanup
}

func jailImageRequireLayerFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != body {
		t.Fatalf("%s = %q, %v; want %q", path, data, err, body)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != mode.Perm() {
		t.Fatalf("%s mode = %v, %v; want %v", path, info, err, mode)
	}
}

func jailImageRequireMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists unexpectedly (err=%v)", path, err)
	}
}

func jailImageRequireDirectory(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("%s = %v, %v; want directory", path, info, err)
	}
}

func jailImageDiffEntries(t *testing.T, result quickstartResult) []map[string]any {
	t.Helper()
	requireQuickstartExit(t, result, "diff --format json")
	return decodeFormatJSON[[]map[string]any](t, result.stdout)
}

func jailImageHasDiff(entries []map[string]any, name, kind string) bool {
	for _, entry := range entries {
		if entry["path"] == name && entry["kind"] == kind {
			return true
		}
	}
	return false
}

func jailImageNoExcludedDiff(t *testing.T, entries []map[string]any) {
	t.Helper()
	for _, entry := range entries {
		name := fmt.Sprint(entry["path"])
		for _, prefix := range []string{"/data", "/bind", "/dev", "/proc"} {
			if name == prefix || strings.HasPrefix(name, prefix+"/") {
				t.Fatalf("diff reported excluded path %s: %+v", name, entries)
			}
		}
	}
}

func jailImageLayerProperties(t *testing.T, ctx context.Context, h *harness, layer jail.Layer) {
	t.Helper()
	manager := zfs.New(h.host)
	for key, want := range map[string]string{
		"harry:layer": layer.Identity, "harry:parent": layer.Parent, "harry:mode": layer.Mode,
	} {
		got, err := manager.GetProperty(ctx, layer.Dataset, key)
		if err != nil || got != want {
			t.Errorf("%s %s = %q, %v; want %q", layer.Dataset, key, got, err, want)
		}
	}
}

// TestJailImageCommitDiffExportImport covers the complete jail-to-image
// operator workflow on a real FreeBSD jail: mutate, diff, commit with metadata
// and redaction, run the committed image, export a normalized safe tar,
// import it into a single-layer scratch image and run that image too.
func TestJailImageCommitDiffExportImport(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 34, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}
	baseImage := phase2LoadImage(ctx, t, env, "freebsd:14.5-RELEASE")

	requireQuickstartExit(t, run("volume", "create", "image-vol"), "volume create image-vol")
	bindRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(bindRoot, "host.txt"), []byte("host-bind\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sourceRun := run("run", "-d", "--name", "image-source",
		"-v", "image-vol:/data", "-v", bindRoot+":/bind",
		"freebsd:14.5-RELEASE", "/bin/sh", "-c", "while :; do sleep 1; done")
	requireQuickstartExit(t, sourceRun, "run image-source")
	waitForJail(ctx, t, jail.New(h.host), "image-source")
	source := lifecycleRecord(t, ctx, env, "image-source")

	modifyScript, err := os.ReadFile(filepath.Join(h.root, "e2e", "testdata", "jail_image", "modify.sh"))
	if err != nil {
		t.Fatalf("reading modify fixture: %v", err)
	}
	requireQuickstartExit(t, run("exec", "image-source", "/bin/sh", "-c", string(modifyScript)), "modify source jail")
	payload := filepath.Join(h.root, "e2e", "testdata", "jail_image", "payload.txt")
	requireQuickstartExit(t, run("cp", payload, "image-source:/opt/app/fixture.txt"), "copy payload fixture")

	diffEntries := jailImageDiffEntries(t, run("diff", "--format", "json", "image-source"))
	for name, kind := range map[string]string{
		"/opt/app/added.txt":      "added",
		"/opt/app/sub/nested.txt": "added",
		"/opt/app/fixture.txt":    "added",
		"/opt/app/link":           "added",
		"/etc/passwd":             "changed",
		"/bin/echo":               "deleted",
	} {
		if !jailImageHasDiff(diffEntries, name, kind) {
			t.Errorf("diff lacks %s %s: %+v", kind, name, diffEntries)
		}
	}
	jailImageNoExcludedDiff(t, diffEntries)
	diffTable := run("diff", "image-source")
	requireQuickstartExit(t, diffTable, "diff table")
	requireQuickstartOutput(t, diffTable.stdout, "PATH", "KIND", "/opt/app/added.txt", "added", "/bin/echo", "deleted")

	commitArgs := []string{
		"commit", "-a", "E2E Author",
		"-m", "demo release SECRET=do-not-print https://user:pass@example.invalid/x",
		"-c", "ENV APP_MODE=e2e", "-c", "LABEL org.example.role=web",
		"-c", "WORKDIR /opt/app", "-c", "USER app", "-c", "STOPSIGNAL SIGTERM",
		"-c", "HEALTHCHECK --interval=30s --timeout=5s CMD /bin/true",
		"-c", "CMD cat /opt/app/added.txt", "image-source", "jailed:latest",
	}
	firstCommit := run(commitArgs...)
	requireQuickstartExit(t, firstCommit, "commit jailed:latest")
	committedIdentity := strings.TrimSpace(firstCommit.stdout)
	if !strings.HasPrefix(committedIdentity, "jailed:latest@sha256:") {
		t.Fatalf("commit output = %q", firstCommit.stdout)
	}
	committed := phase2LoadImage(ctx, t, env, "jailed:latest")
	if committed.Identity != committedIdentity || committed.Kind != jail.ImageBuilt ||
		committed.BaseImage != baseImage.Digest || len(committed.Layers) != 1 ||
		committed.Digest != committed.Layers[0] || committed.Dataset == "" ||
		committed.Snapshot != "layer" {
		t.Fatalf("committed image = %+v", committed)
	}
	config := committed.Config
	if config.User != "app" || config.UserID == nil || config.GroupID == nil ||
		*config.UserID != 1000 || *config.GroupID != 1001 ||
		config.Env["APP_MODE"] != "e2e" || config.Labels["org.example.role"] != "web" ||
		config.WorkDir != "/opt/app" || config.StopSignal != "SIGTERM" ||
		config.Healthcheck == nil || config.Healthcheck.Interval != "30s" ||
		config.Healthcheck.Timeout != "5s" || config.Cmd == nil ||
		config.Cmd.Form != jail.CommandShell || config.Cmd.Command != "cat /opt/app/added.txt" {
		t.Fatalf("committed config = %+v", config)
	}
	images := phase2Images(ctx, t, env)
	if len(images.Layers) != 1 {
		t.Fatalf("committed layers = %+v", images.Layers)
	}
	layer := images.Layers[0]
	if layer.Identity != committed.Digest || layer.Parent != baseImage.Digest ||
		layer.Mode != "docker" || layer.Dataset != committed.Dataset ||
		layer.Instruction == "" || strings.Contains(layer.Instruction, "do-not-print") ||
		strings.Contains(layer.Instruction, "user:pass") ||
		!strings.Contains(layer.Instruction, "E2E Author") ||
		!strings.Contains(layer.Instruction, "SECRET=***") {
		t.Fatalf("committed layer = %+v", layer)
	}
	jailImageLayerProperties(t, ctx, h, layer)
	layerRoot, unmountLayer := jailImageMountLayer(t, ctx, h, layer.Dataset)
	jailImageRequireLayerFile(t, filepath.Join(layerRoot, "opt/app/added.txt"), "added\n", 0o644)
	jailImageRequireLayerFile(t, filepath.Join(layerRoot, "opt/app/sub/nested.txt"), "nested\n", 0o600)
	if link, err := os.Readlink(filepath.Join(layerRoot, "opt/app/link")); err != nil || link != "added.txt" {
		t.Errorf("committed symlink = %q, %v", link, err)
	}
	jailImageRequireMissing(t, filepath.Join(layerRoot, "bin/echo"))
	jailImageRequireMissing(t, filepath.Join(layerRoot, "data/volume.txt"))
	jailImageRequireMissing(t, filepath.Join(layerRoot, "bind/bind.txt"))
	unmountLayer()

	requirePSStatus(ctx, t, cli, env.config, source.ID, "image-source", "running")
	sourceAfter := lifecycleRecord(t, ctx, env, source.ID)
	if sourceAfter.State != jail.StateRunning || sourceAfter.Dataset != source.Dataset ||
		sourceAfter.Image != source.Image {
		t.Fatalf("commit changed source jail: %+v -> %+v", source, sourceAfter)
	}
	requireLifecycleEvent(t, env, "image.commit", committed.Identity, state.OutcomeSuccess,
		map[string]any{"jail": source.ID})
	jailImageRequireNoTransferResidue(t, ctx, env, source.Dataset)

	secondCommit := run(commitArgs...)
	requireQuickstartExit(t, secondCommit, "second commit jailed:latest")
	if strings.TrimSpace(secondCommit.stdout) != committedIdentity {
		t.Fatalf("repeat commit identity = %q, want %q", strings.TrimSpace(secondCommit.stdout), committedIdentity)
	}
	imagesAfterSecond := phase2Images(ctx, t, env)
	if len(imagesAfterSecond.Images) != len(images.Images) || len(imagesAfterSecond.Layers) != 1 ||
		imagesAfterSecond.Layers[0].Identity != layer.Identity {
		t.Fatalf("repeat commit changed state: images=%+v layers=%+v", imagesAfterSecond.Images, imagesAfterSecond.Layers)
	}
	history := run("history", "jailed:latest")
	requireQuickstartExit(t, history, "history jailed:latest")
	requireQuickstartOutput(t, history.stdout, "LAYER", "INSTRUCTION", "FROM freebsd:14.5-RELEASE",
		"COMMIT demo release", "E2E Author", "SECRET=***", "https://***@")
	if strings.Contains(history.stdout, "do-not-print") || strings.Contains(history.stdout, "user:pass") {
		t.Fatalf("history leaked secrets:\n%s", history.stdout)
	}

	committedRun := run("run", "-i", "--name", "committed-run", "jailed:latest")
	requireQuickstartExit(t, committedRun, "run committed image")
	if committedRun.stdout != "added\n" {
		t.Fatalf("committed image output = %q", committedRun.stdout)
	}
	requireQuickstartExit(t, run("rm", "committed-run"), "rm committed-run")
	requireQuickstartExit(t, run("rmi", "jailed:latest"), "rmi jailed:latest")
	phase2RequireNoImage(ctx, t, env, "jailed:latest")
	if remaining := phase2Images(ctx, t, env); len(remaining.Layers) != 0 {
		t.Fatalf("removing committed image left layers: %+v", remaining.Layers)
	}
	phase2RequireNoOrphanLayers(ctx, t, env)
	requireQuickstartExit(t, run("exec", "image-source", "/bin/sh", "-c",
		"ln -s /opt/app/added.txt /opt/app/abs-link"), "create absolute symlink")

	exportDir := t.TempDir()
	exportPath := filepath.Join(exportDir, "source.tar")
	exportResult := run("export", "-o", exportPath, "image-source")
	requireQuickstartExit(t, exportResult, "export image-source")
	if exportResult.stdout != "" {
		t.Errorf("export -o wrote stdout: %q", exportResult.stdout)
	}
	entries := jailImageReadTar(t, exportPath, map[string]bool{
		"opt/app/added.txt": true, "opt/app/sub/nested.txt": true,
		"opt/app/fixture.txt": true, "etc/passwd": true,
	})
	for name, record := range map[string]jailImageTarRecord{
		"opt/app/added.txt":      {typeflag: tar.TypeReg, mode: 0o644, body: "added\n"},
		"opt/app/sub/nested.txt": {typeflag: tar.TypeReg, mode: 0o600, body: "nested\n"},
		"opt/app/fixture.txt":    {typeflag: tar.TypeReg, mode: 0o644, body: "fixture-payload\n"},
	} {
		got, ok := entries[name]
		if !ok || got.typeflag != record.typeflag || got.mode&0o777 != record.mode || got.body != record.body {
			t.Errorf("exported %s = %+v (present=%v), want %+v", name, got, ok, record)
		}
	}
	if link := entries["opt/app/link"]; link.typeflag != tar.TypeSymlink || link.linkname != "added.txt" {
		t.Errorf("exported /opt/app/link = %+v", link)
	}
	if link := entries["opt/app/abs-link"]; link.typeflag != tar.TypeSymlink || link.linkname != "added.txt" {
		t.Errorf("exported /opt/app/abs-link = %+v", link)
	}
	if entries["etc/passwd"].body == "" || !strings.Contains(entries["etc/passwd"].body, "app:x:1000:1001") {
		t.Errorf("exported /etc/passwd missing app user")
	}
	for _, directory := range []string{"data", "bind", "dev", "proc"} {
		if entry, ok := entries[directory]; !ok || entry.typeflag != tar.TypeDir {
			t.Errorf("exported excluded mountpoint %s = %+v (present=%v)", directory, entry, ok)
		}
	}
	for name := range entries {
		for _, excluded := range []string{"data", "bind", "dev", "proc"} {
			if name != excluded && strings.HasPrefix(name, excluded+"/") {
				t.Errorf("exported excluded entry %s", name)
			}
		}
	}
	jailImageRequireSafeLinks(t, entries)
	if listing, err := os.ReadDir(exportDir); err != nil || len(listing) != 1 || listing[0].Name() != "source.tar" {
		t.Errorf("export directory residue = %+v, %v", listing, err)
	}
	requireFileContent(t, filepath.Join(bindRoot, "bind.txt"), "bind-only\n")
	volume := findTestVolume(t, loadTestVolumes(t, env), "image-vol")
	requireFileContent(t, filepath.Join(volume.Mountpoint, "volume.txt"), "volume-only\n")
	jailImageRequireNoTransferResidue(t, ctx, env, source.Dataset)
	requireLifecycleEvent(t, env, "image.export", source.ID, state.OutcomeSuccess,
		map[string]any{"jail": source.ID})

	importResult := run("import",
		"-m", "roundtrip SECRET=import-secret",
		"-c", "ENV IMPORTED=yes", "-c", "USER app", "-c", "WORKDIR /opt/app",
		"-c", "CMD cat /opt/app/added.txt", exportPath, "imported:latest")
	requireQuickstartExit(t, importResult, "import exported tar")
	importedIdentity := strings.TrimSpace(importResult.stdout)
	if !strings.HasPrefix(importedIdentity, "imported:latest@sha256:") {
		t.Fatalf("import output = %q", importResult.stdout)
	}
	imported := phase2LoadImage(ctx, t, env, "imported:latest")
	if imported.Identity != importedIdentity || imported.Kind != jail.ImageBuilt ||
		imported.BaseImage != jail.ScratchParent || len(imported.Layers) != 1 ||
		imported.Digest != imported.Layers[0] || imported.Snapshot != "layer" ||
		imported.Config.Env["IMPORTED"] != "yes" || imported.Config.User != "app" ||
		imported.Config.UserID == nil || imported.Config.GroupID == nil ||
		*imported.Config.UserID != 1000 || *imported.Config.GroupID != 1001 ||
		imported.Config.WorkDir != "/opt/app" || imported.Config.Cmd == nil ||
		imported.Config.Cmd.Form != jail.CommandShell ||
		imported.Config.Cmd.Command != "cat /opt/app/added.txt" {
		t.Fatalf("imported image = %+v", imported)
	}
	images = phase2Images(ctx, t, env)
	var importLayer jail.Layer
	for _, candidate := range images.Layers {
		if candidate.Identity == imported.Digest {
			importLayer = candidate
		}
	}
	if importLayer.Identity == "" || importLayer.Parent != jail.ScratchParent ||
		importLayer.Mode != "docker" || importLayer.Dataset != imported.Dataset ||
		importLayer.Snapshot != "layer" || strings.Contains(importLayer.Instruction, "import-secret") ||
		!strings.Contains(importLayer.Instruction, "IMPORT roundtrip") ||
		!strings.Contains(importLayer.Instruction, "SECRET=***") {
		t.Fatalf("imported layer = %+v", importLayer)
	}
	jailImageLayerProperties(t, ctx, h, importLayer)
	importRoot, cleanupImport := jailImageMountLayer(t, ctx, h, importLayer.Dataset)
	jailImageRequireLayerFile(t, filepath.Join(importRoot, "opt/app/added.txt"), "added\n", 0o644)
	jailImageRequireLayerFile(t, filepath.Join(importRoot, "opt/app/sub/nested.txt"), "nested\n", 0o600)
	jailImageRequireLayerFile(t, filepath.Join(importRoot, "opt/app/fixture.txt"), "fixture-payload\n", 0o644)
	if link, err := os.Readlink(filepath.Join(importRoot, "opt/app/link")); err != nil || link != "added.txt" {
		t.Errorf("imported symlink /opt/app/link = %q, %v", link, err)
	}
	if link, err := os.Readlink(filepath.Join(importRoot, "opt/app/abs-link")); err != nil || link != "added.txt" {
		t.Errorf("imported symlink /opt/app/abs-link = %q, %v", link, err)
	}
	for _, directory := range []string{"data", "bind", "dev", "proc"} {
		jailImageRequireDirectory(t, filepath.Join(importRoot, directory))
		listing, err := os.ReadDir(filepath.Join(importRoot, directory))
		if err != nil || len(listing) != 0 {
			t.Errorf("imported excluded mountpoint %s = %+v, %v", directory, listing, err)
		}
	}
	cleanupImport()
	importHistory := run("history", "imported:latest")
	requireQuickstartExit(t, importHistory, "history imported:latest")
	requireQuickstartOutput(t, importHistory.stdout, "FROM scratch", "IMPORT roundtrip", "SECRET=***")
	if strings.Contains(importHistory.stdout, "import-secret") {
		t.Fatalf("import history leaked secret:\n%s", importHistory.stdout)
	}
	requireLifecycleEvent(t, env, "image.import", imported.Identity, state.OutcomeSuccess,
		map[string]any{"layer": imported.Digest, "tag": "imported:latest"})
	phase2RequireNoOrphanLayers(ctx, t, env)

	importedRun := run("run", "-i", "--name", "imported-run", "imported:latest")
	requireQuickstartExit(t, importedRun, "run imported image")
	if importedRun.stdout != "added\n" {
		t.Fatalf("imported image output = %q", importedRun.stdout)
	}
	requireQuickstartExit(t, run("rm", "imported-run"), "rm imported-run")
	requireQuickstartExit(t, run("stop", "image-source"), "stop image-source")
	requireQuickstartExit(t, run("rm", "image-source"), "rm image-source")
	requireQuickstartExit(t, run("volume", "rm", "image-vol"), "rm image-vol")
}
