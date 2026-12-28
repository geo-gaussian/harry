//go:build freebsd

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func loadTestVolumes(t *testing.T, env *failureEnvironment) []jail.Volume {
	t.Helper()
	file, err := state.New(env.dataDir).LoadVolumes(context.Background())
	if err != nil {
		t.Fatalf("loading volumes: %v", err)
	}
	return file.Volumes
}

func findTestVolume(t *testing.T, volumes []jail.Volume, name string) jail.Volume {
	t.Helper()
	for _, record := range volumes {
		if record.Name == name || record.ID == name {
			return record
		}
	}
	t.Fatalf("volume %q not found in %+v", name, volumes)
	return jail.Volume{}
}

func requireNoTestVolume(t *testing.T, volumes []jail.Volume, name string) {
	t.Helper()
	for _, record := range volumes {
		if record.Name == name || record.ID == name {
			t.Fatalf("volume %q remains: %+v", name, record)
		}
	}
}

func waitForTestFile(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil && string(data) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %q, %v; want %q", path, data, err, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitForExecOutput(ctx context.Context, t *testing.T, cli, config, ref, want string, command ...string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		args := append([]string{"exec", ref}, command...)
		result := runQuickstartCLI(ctx, t, cli, config, args...)
		if result.exit == 0 && strings.TrimSpace(result.stdout) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%v = %q/%q exit=%d, want %q", command, result.stdout, result.stderr, result.exit, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func requireTestNoJail(t *testing.T, ctx context.Context, env *failureEnvironment, name string) {
	t.Helper()
	ps := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "ps", "-a")
	requireQuickstartExit(t, ps, "ps -a")
	if strings.Contains(ps.stdout, " "+name+" ") {
		t.Fatalf("failed target %q is listed:\n%s", name, ps.stdout)
	}
	file, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails: %v", err)
	}
	for _, record := range file.Jails {
		if record.Name == name {
			t.Fatalf("failed target %q remains in state: %+v", name, record)
		}
	}
}

func hostOwnerMode(t *testing.T, path string) (uint32, uint32, os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %s has unexpected type %T", path, info.Sys())
	}
	return stat.Uid, stat.Gid, info.Mode().Perm()
}

func volumeDatasets(t *testing.T, ctx context.Context, env *failureEnvironment) []string {
	t.Helper()
	names, err := zfs.New(env.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets: %v", err)
	}
	prefix := env.datasetRoot + "/volumes/"
	found := make([]string, 0)
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			found = append(found, name)
		}
	}
	return found
}

// TestVolumesMountsAndCleanup exercises volume CRUD, named/bind/image VOLUME
// mounts, --volumes-from inheritance, precedence, reference protection,
// read-only bind semantics, pruning and failure rollback/residue cleanup.
func TestVolumesMountsAndCleanup(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 32, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}
	built := phase2BuildAndLoad(
		ctx,
		t,
		cli,
		env,
		"phase3-volumes:latest",
		filepath.Join(h.root, "e2e", "testdata", "volumes"),
	)
	if built.Kind != jail.ImageBuilt || strings.Join(built.Config.Volumes, ",") != "/var/lib/app" {
		t.Fatalf("volume fixture image = %+v", built)
	}

	created := run("volume", "create", "data")
	requireQuickstartExit(t, created, "volume create data")
	if created.stdout != "data\n" {
		t.Fatalf("volume create output = %q", created.stdout)
	}
	duplicate := run("volume", "create", "data")
	if duplicate.exit == 0 || !strings.Contains(duplicate.stderr, "already exists") {
		t.Fatalf("duplicate volume create = exit %d stderr %q", duplicate.exit, duplicate.stderr)
	}
	labeled := run("volume", "create", "--label", "env=e2e", "keep-data")
	requireQuickstartExit(t, labeled, "volume create keep-data")
	volume := findTestVolume(t, loadTestVolumes(t, env), "data")
	if volume.Mountpoint != "/"+env.datasetRoot+"/volumes/data" || len(volume.ID) != 10 {
		t.Fatalf("created volume = %+v", volume)
	}
	datasets := zfs.New(h.host)
	if exists, err := datasets.Exists(ctx, volume.Dataset); err != nil || !exists {
		t.Fatalf("volume dataset %s exists=%v err=%v", volume.Dataset, exists, err)
	}
	if info, err := os.Stat(volume.Mountpoint); err != nil || !info.IsDir() {
		t.Fatalf("volume mountpoint %s = %v, %v", volume.Mountpoint, info, err)
	}
	listed := run("volume", "ls", "--filter", "label=env=e2e", "--format", "json")
	requireQuickstartExit(t, listed, "volume ls filter")
	listedVolumes := decodeFormatJSON[[]map[string]any](t, listed.stdout)
	if len(listedVolumes) != 1 || listedVolumes[0]["name"] != "keep-data" || listedVolumes[0]["in_use"] != false {
		t.Fatalf("filtered volume ls = %s", listed.stdout)
	}
	inspected := run("volume", "inspect", "--format", "json", "data")
	requireQuickstartExit(t, inspected, "volume inspect data")
	inspectRecords := decodeFormatJSON[[]map[string]any](t, inspected.stdout)
	if len(inspectRecords) != 1 || inspectRecords[0]["name"] != "data" ||
		inspectRecords[0]["driver"] != "local" || inspectRecords[0]["dataset"] != volume.Dataset ||
		inspectRecords[0]["anonymous"] != false || inspectRecords[0]["in_use"] != false {
		t.Fatalf("volume inspect data = %s", inspected.stdout)
	}

	bindRoot := t.TempDir()
	hostFile := filepath.Join(bindRoot, "host.txt")
	if err := os.WriteFile(hostFile, []byte("host-content\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bindRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(bindRoot, 1234, 1234); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(hostFile, 1234, 1234); err != nil {
		t.Fatal(err)
	}
	beforeDirUID, beforeDirGID, beforeDirMode := hostOwnerMode(t, bindRoot)
	beforeFileUID, beforeFileGID, beforeFileMode := hostOwnerMode(t, hostFile)

	runResult := run("run", "-d", "--name", "mount-jail", "-v", "data:/var/lib/app",
		"-v", bindRoot+":/host-ro:ro", "phase3-volumes:latest",
		"/bin/sh", "-c", "echo volume-data > /var/lib/app/marker; sleep 300")
	requireQuickstartExit(t, runResult, "run mount-jail")
	mountID := strings.TrimSpace(runResult.stdout)
	waitForJail(ctx, t, jail.New(h.host), "mount-jail")
	waitForExecOutput(ctx, t, cli, env.config, "mount-jail", "volume-data", "/bin/sh", "-c", "cat /var/lib/app/marker")
	bindRead := run("exec", "mount-jail", "/bin/sh", "-c", "cat /host-ro/host.txt")
	requireQuickstartExit(t, bindRead, "read bind mount")
	if bindRead.stdout != "host-content\n" {
		t.Fatalf("bind read = %q", bindRead.stdout)
	}
	bindWrite := run("exec", "mount-jail", "/bin/sh", "-c", "echo nope > /host-ro/new.txt")
	if bindWrite.exit == 0 {
		t.Fatal("write succeeded on read-only bind mount")
	}
	if _, err := os.Stat(filepath.Join(bindRoot, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("read-only bind mount created a host file (err=%v)", err)
	}
	mountRecord := lifecycleRecord(t, ctx, env, mountID)
	inspectJail := run("jail", "inspect", "--format", "json", "mount-jail")
	requireQuickstartExit(t, inspectJail, "jail inspect mount-jail")
	records := decodeFormatJSON[[]map[string]any](t, inspectJail.stdout)
	mounts := formatSlice(t, records[0]["mounts"])
	if len(mounts) != 2 {
		t.Fatalf("mount-jail mounts = %+v", mounts)
	}
	firstMount, secondMount := formatMap(t, mounts[0]), formatMap(t, mounts[1])
	if firstMount["destination"] != "/var/lib/app" || firstMount["type"] != "volume" ||
		firstMount["volume_name"] != "data" || firstMount["source"] != volume.Mountpoint ||
		firstMount["origin"] != "explicit" || firstMount["anonymous"] == true || firstMount["read_only"] != false {
		t.Fatalf("named mount = %+v", firstMount)
	}
	if secondMount["destination"] != "/host-ro" || secondMount["type"] != "bind" ||
		secondMount["source"] != bindRoot || secondMount["origin"] != "explicit" ||
		secondMount["anonymous"] == true || secondMount["read_only"] != true {
		t.Fatalf("bind mount = %+v", secondMount)
	}
	if ownerUID, ownerGID, mode := hostOwnerMode(t, bindRoot); ownerUID != beforeDirUID ||
		ownerGID != beforeDirGID || mode != beforeDirMode {
		t.Fatalf("bind directory ownership/mode changed: %d:%d %o -> %d:%d %o",
			beforeDirUID, beforeDirGID, beforeDirMode, ownerUID, ownerGID, mode)
	}
	if ownerUID, ownerGID, mode := hostOwnerMode(t, hostFile); ownerUID != beforeFileUID ||
		ownerGID != beforeFileGID || mode != beforeFileMode {
		t.Fatalf("bind file ownership/mode changed: %d:%d %o -> %d:%d %o",
			beforeFileUID, beforeFileGID, beforeFileMode, ownerUID, ownerGID, mode)
	}
	inUse := run("volume", "ls", "--format", "json")
	requireQuickstartExit(t, inUse, "volume ls in use")
	inUseVolumes := decodeFormatJSON[[]map[string]any](t, inUse.stdout)
	volumeInUse := formatFindName(t, inUseVolumes, "name", "data")
	if volumeInUse["in_use"] != true || !strings.Contains(fmt.Sprint(volumeInUse["references"]), mountID) {
		t.Fatalf("in-use volume = %+v", volumeInUse)
	}
	refused := run("volume", "rm", "data")
	if refused.exit == 0 || !strings.Contains(refused.stderr, "in use") {
		t.Fatalf("in-use volume rm = exit %d stderr %q", refused.exit, refused.stderr)
	}
	requireQuickstartExit(t, run("stop", "mount-jail"), "stop mount-jail")
	requireQuickstartExit(t, run("rm", "mount-jail"), "rm mount-jail")
	requireJailRemoved(t, ctx, env, mountRecord)
	requireTestNoJail(t, ctx, env, "mount-jail")
	waitForTestFile(t, filepath.Join(volume.Mountpoint, "marker"), "volume-data\n")

	reuse := run("create", "--name", "mount-reuse", "-v", "data:/var/lib/app",
		"freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, reuse, "create mount-reuse")
	reuseID := strings.Fields(reuse.stdout)[0]
	reuseRecord := lifecycleRecord(t, ctx, env, reuseID)
	requireQuickstartExit(t, run("start", "mount-reuse"), "start mount-reuse")
	waitForJail(ctx, t, jail.New(h.host), "mount-reuse")
	waitForExecOutput(ctx, t, cli, env.config, "mount-reuse", "volume-data", "/bin/sh", "-c", "cat /var/lib/app/marker")
	requireQuickstartExit(t, run("stop", "mount-reuse"), "stop mount-reuse")
	requireQuickstartExit(t, run("rm", "mount-reuse"), "rm mount-reuse")
	requireJailRemoved(t, ctx, env, reuseRecord)

	imageRun := run("run", "-d", "--name", "vol-image-jail", "phase3-volumes:latest",
		"/bin/sh", "-c", "echo anon-data > /var/lib/app/anon; sleep 300")
	requireQuickstartExit(t, imageRun, "run image volume jail")
	imageID := strings.TrimSpace(imageRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), "vol-image-jail")
	waitForExecOutput(ctx, t, cli, env.config, "vol-image-jail", "anon-data", "/bin/sh", "-c", "cat /var/lib/app/anon")
	imageRecord := lifecycleRecord(t, ctx, env, imageID)
	if len(imageRecord.Mounts) != 1 || imageRecord.Mounts[0].Destination != "/var/lib/app" ||
		imageRecord.Mounts[0].Origin != jail.MountOriginImageVolume || !imageRecord.Mounts[0].Anonymous ||
		!strings.HasPrefix(imageRecord.Mounts[0].VolumeName, "volume-") {
		t.Fatalf("image volume mount = %+v", imageRecord.Mounts)
	}
	anonymous := findTestVolume(t, loadTestVolumes(t, env), imageRecord.Mounts[0].VolumeName)
	if !anonymous.Anonymous || !strings.HasPrefix(anonymous.Name, "volume-") {
		t.Fatalf("anonymous volume = %+v", anonymous)
	}
	waitForTestFile(t, filepath.Join(anonymous.Mountpoint, "anon"), "anon-data\n")
	protected := run("volume", "prune", "--force")
	requireQuickstartExit(t, protected, "prune with in-use anonymous volume")
	if strings.Contains(protected.stdout, anonymous.Name) {
		t.Fatalf("prune removed in-use anonymous volume: %q", protected.stdout)
	}
	findTestVolume(t, loadTestVolumes(t, env), anonymous.Name)
	requireQuickstartExit(t, run("stop", "vol-image-jail"), "stop vol-image-jail")
	requireQuickstartExit(t, run("rm", "-v", "vol-image-jail"), "rm -v vol-image-jail")
	requireJailRemoved(t, ctx, env, imageRecord)
	requireNoTestVolume(t, loadTestVolumes(t, env), anonymous.Name)
	if exists, err := datasets.Exists(ctx, anonymous.Dataset); err != nil || exists {
		t.Fatalf("anonymous dataset %s exists=%v err=%v", anonymous.Dataset, exists, err)
	}

	keepRun := run("run", "-d", "--name", "keep-image-jail", "phase3-volumes:latest",
		"/bin/sh", "-c", "echo keep > /var/lib/app/keep; sleep 300")
	requireQuickstartExit(t, keepRun, "run keep-image-jail")
	keepID := strings.TrimSpace(keepRun.stdout)
	waitForJail(ctx, t, jail.New(h.host), "keep-image-jail")
	waitForExecOutput(ctx, t, cli, env.config, "keep-image-jail", "keep", "/bin/sh", "-c", "cat /var/lib/app/keep")
	keepRecord := lifecycleRecord(t, ctx, env, keepID)
	keepVolume := findTestVolume(t, loadTestVolumes(t, env), keepRecord.Mounts[0].VolumeName)
	requireQuickstartExit(t, run("stop", "keep-image-jail"), "stop keep-image-jail")
	requireQuickstartExit(t, run("rm", "keep-image-jail"), "rm keep-image-jail")
	requireJailRemoved(t, ctx, env, keepRecord)
	findTestVolume(t, loadTestVolumes(t, env), keepVolume.Name)
	if exists, err := datasets.Exists(ctx, keepVolume.Dataset); err != nil || !exists {
		t.Fatalf("rm without -v removed anonymous dataset (exists=%v err=%v)", exists, err)
	}
	noForce := run("volume", "prune")
	if noForce.exit == 0 || !strings.Contains(noForce.stderr, "requires confirmation") {
		t.Fatalf("non-TTY prune without force = exit %d stderr %q", noForce.exit, noForce.stderr)
	}
	pruned := run("volume", "prune", "--force")
	requireQuickstartExit(t, pruned, "volume prune")
	if strings.TrimSpace(pruned.stdout) != keepVolume.Name {
		t.Fatalf("volume prune output = %q, want %q", pruned.stdout, keepVolume.Name)
	}
	requireNoTestVolume(t, loadTestVolumes(t, env), keepVolume.Name)
	if exists, err := datasets.Exists(ctx, keepVolume.Dataset); err != nil || exists {
		t.Fatalf("pruned dataset %s exists=%v err=%v", keepVolume.Dataset, exists, err)
	}

	sourceCreate := run("create", "--name", "vol-source", "-v", "data:/data",
		"-v", bindRoot+":/bind", "phase3-volumes:latest", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, sourceCreate, "create vol-source")
	sourceID := strings.Fields(sourceCreate.stdout)[0]
	sourceRecord := lifecycleRecord(t, ctx, env, sourceID)
	if len(sourceRecord.Mounts) != 3 {
		t.Fatalf("source mounts = %+v", sourceRecord.Mounts)
	}
	var sharedAnonymous string
	for _, mount := range sourceRecord.Mounts {
		if mount.Destination == "/var/lib/app" {
			sharedAnonymous = mount.VolumeName
		}
	}
	if sharedAnonymous == "" {
		t.Fatalf("source has no image volume mount: %+v", sourceRecord.Mounts)
	}
	targetCreate := run("create", "--name", "vol-target", "--volumes-from", "vol-source",
		"-v", "keep-data:/data", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, targetCreate, "create vol-target")
	targetID := strings.Fields(targetCreate.stdout)[0]
	targetRecord := lifecycleRecord(t, ctx, env, targetID)
	if len(targetRecord.Mounts) != 3 {
		t.Fatalf("target mounts = %+v", targetRecord.Mounts)
	}
	byDestination := make(map[string]jail.Mount)
	for _, mount := range targetRecord.Mounts {
		byDestination[mount.Destination] = mount
	}
	if byDestination["/data"].VolumeName != "keep-data" || byDestination["/data"].Origin != jail.MountOriginExplicit {
		t.Fatalf("explicit override mount = %+v", byDestination["/data"])
	}
	if byDestination["/bind"].Origin != jail.MountOriginVolumesFrom || byDestination["/bind"].Type != jail.MountTypeBind {
		t.Fatalf("inherited bind mount = %+v", byDestination["/bind"])
	}
	if byDestination["/var/lib/app"].Origin != jail.MountOriginVolumesFrom ||
		byDestination["/var/lib/app"].VolumeName != sharedAnonymous || !byDestination["/var/lib/app"].Anonymous {
		t.Fatalf("inherited anonymous mount = %+v", byDestination["/var/lib/app"])
	}
	sharedInspect := run("volume", "inspect", "--format", "json", sharedAnonymous)
	requireQuickstartExit(t, sharedInspect, "inspect shared anonymous volume")
	sharedRecords := decodeFormatJSON[[]map[string]any](t, sharedInspect.stdout)
	if sharedRecords[0]["in_use"] != true ||
		!formatListContains(sharedRecords[0]["references"], sourceID) ||
		!formatListContains(sharedRecords[0]["references"], targetID) {
		t.Fatalf("shared anonymous references = %s", sharedInspect.stdout)
	}
	requireQuickstartExit(t, run("rm", "-v", "vol-source"), "rm -v vol-source")
	requireJailRemoved(t, ctx, env, sourceRecord)
	findTestVolume(t, loadTestVolumes(t, env), sharedAnonymous)
	if exists, err := datasets.Exists(ctx,
		findTestVolume(t, loadTestVolumes(t, env), sharedAnonymous).Dataset); err != nil ||
		!exists {
		t.Fatalf("shared anonymous volume removed while target remains (exists=%v err=%v)", exists, err)
	}
	findTestVolume(t, loadTestVolumes(t, env), "data")
	requireQuickstartExit(t, run("rm", "-v", "vol-target"), "rm -v vol-target")
	requireJailRemoved(t, ctx, env, targetRecord)
	requireNoTestVolume(t, loadTestVolumes(t, env), sharedAnonymous)
	findTestVolume(t, loadTestVolumes(t, env), "data")
	findTestVolume(t, loadTestVolumes(t, env), "keep-data")

	conflictA, conflictB := t.TempDir(), t.TempDir()
	createConflict := func(name, source string) {
		t.Helper()
		result := run("create", "--name", name, "-v", source+":/same",
			"freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
		requireQuickstartExit(t, result, "create "+name)
	}
	createConflict("vol-conflict-a", conflictA)
	createConflict("vol-conflict-b", conflictB)
	conflict := run("create", "--name", "vol-conflict-target", "--volumes-from", "vol-conflict-a",
		"--volumes-from", "vol-conflict-b", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	if conflict.exit == 0 || !strings.Contains(conflict.stderr, "conflicts") {
		t.Fatalf("conflicting inheritance = exit %d stderr %q", conflict.exit, conflict.stderr)
	}
	requireTestNoJail(t, ctx, env, "vol-conflict-target")
	requireQuickstartExit(t, run("rm", "vol-conflict-a", "vol-conflict-b"), "rm conflict sources")

	beforeVolumeDatasets := len(volumeDatasets(t, ctx, env))
	failures := []struct {
		name string
		args []string
		want string
	}{
		{
			"bad-volume",
			[]string{"create", "--name", "bad-volume", "-v", "missing:/data", "freebsd:14.5-RELEASE", "true"},
			"missing",
		},
		{
			"bad-propagation",
			[]string{"create", "--name", "bad-propagation", "-v", bindRoot + ":/data:shared", "freebsd:14.5-RELEASE", "true"},
			"propagation",
		},
		{
			"bad-relative",
			[]string{"create", "--name", "bad-relative", "-v", "relative/path:/data", "freebsd:14.5-RELEASE", "true"},
			"relative host path",
		},
		{
			"bad-bind",
			[]string{
				"create",
				"--name",
				"bad-bind",
				"-v",
				filepath.Join(t.TempDir(), "missing") + ":/data",
				"freebsd:14.5-RELEASE",
				"true",
			},
			"mount source",
		},
		{
			"bad-mount",
			[]string{
				"create",
				"--name",
				"bad-mount",
				"-v",
				bindRoot + ":/first",
				"-v",
				bindRoot + ":/etc/passwd",
				"freebsd:14.5-RELEASE",
				"true",
			},
			"creating mount target",
		},
	}
	for _, testCase := range failures {
		result := run(testCase.args...)
		if result.exit == 0 || !strings.Contains(result.stderr, testCase.want) {
			t.Fatalf("%s = exit %d stdout %q stderr %q, want %q",
				testCase.name, result.exit, result.stdout, result.stderr, testCase.want)
		}
		requireTestNoJail(t, ctx, env, testCase.name)
	}
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	if got := len(volumeDatasets(t, ctx, env)); got != beforeVolumeDatasets {
		t.Fatalf("failed mounts changed volume datasets: %d -> %d", beforeVolumeDatasets, got)
	}

	rmNamed := run("volume", "rm", "data")
	requireQuickstartExit(t, rmNamed, "volume rm data")
	if rmNamed.stdout != "data\n" {
		t.Fatalf("volume rm output = %q", rmNamed.stdout)
	}
	requireNoTestVolume(t, loadTestVolumes(t, env), "data")
	if exists, err := datasets.Exists(ctx, volume.Dataset); err != nil || exists {
		t.Fatalf("removed volume dataset exists=%v err=%v", exists, err)
	}
	pruneAll := run("volume", "prune", "--all", "--filter", "label=env=e2e", "--force")
	requireQuickstartExit(t, pruneAll, "volume prune --all --filter")
	if strings.TrimSpace(pruneAll.stdout) != "keep-data" {
		t.Fatalf("volume prune --all output = %q", pruneAll.stdout)
	}
	if volumes := loadTestVolumes(t, env); len(volumes) != 0 {
		t.Fatalf("volumes remain after prune --all: %+v", volumes)
	}
	if got := volumeDatasets(t, ctx, env); len(got) != 0 {
		t.Fatalf("volume datasets remain: %v", got)
	}
	requireNoLifecycleResidue(t, ctx, env)
	if ownerUID, ownerGID, mode := hostOwnerMode(t, bindRoot); ownerUID != beforeDirUID ||
		ownerGID != beforeDirGID || mode != beforeDirMode {
		t.Fatalf("final bind directory ownership/mode changed: %d:%d %o", ownerUID, ownerGID, mode)
	}
	if ownerUID, ownerGID, mode := hostOwnerMode(t, hostFile); ownerUID != beforeFileUID ||
		ownerGID != beforeFileGID || mode != beforeFileMode {
		t.Fatalf("final bind file ownership/mode changed: %d:%d %o", ownerUID, ownerGID, mode)
	}
}
