//go:build freebsd

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const failureTimeout = 5 * time.Minute

var defaultE2EMirror = func() string {
	if mirror := strings.TrimSpace(os.Getenv("HP_E2E_MIRROR")); mirror != "" {
		return mirror
	}
	return "https://download.freebsd.org/releases"
}()

type failureEnvironment struct {
	h             *harness
	config        string
	datasetRoot   string
	dataDir       string
	interfaceName string
	subnet        string
	gateway       string
	jailAddress   string
	imageIdentity string
	imageDataset  string
}

// TestFailureInjection proves that each lifecycle failure leaves no orphaned
// dataset, jail, address or rule, and that teardown is bounded.
func TestFailureInjection(t *testing.T) {
	h := requireHarness(t)
	t.Run("pull", func(t *testing.T) { testPullFailure(t, h) })
	t.Run("clone", func(t *testing.T) { testCloneFailure(t, h) })
	t.Run("start", func(t *testing.T) { testStartFailure(t, h) })
	t.Run("stop", func(t *testing.T) { testStopFailure(t, h) })
	t.Run("destroy", func(t *testing.T) { testDestroyFailure(t, h) })
	t.Run("host-setup rollback", func(t *testing.T) { testHostSetupRollback(t, h) })
}

func TestCrashRecovery(t *testing.T) {
	h := requireHarness(t)
	t.Run("after clone before start", func(t *testing.T) { testCrashAfterClone(t, h) })
	t.Run("after start before state", func(t *testing.T) { testCrashAfterStart(t, h) })
	t.Run("orphaned allocations", func(t *testing.T) { testOrphanedAllocations(t, h) })
}

func testCrashAfterClone(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 5, true, true, defaultE2EMirror)
	id := "aaaaaaaaa1"
	name := "crash-" + id
	clone := env.datasetRoot + "/jails/" + id
	config := filepath.Join(env.dataDir, "jails", id+".conf")
	datasets := zfs.New(h.host)
	if err := datasets.Clone(ctx, env.imageDataset+"@base", clone); err != nil {
		t.Fatalf("cloning the crashed jail: %v", err)
	}
	if err := network.NewLoopback(h.host).AddAddress(ctx, env.interfaceName, env.jailAddress+"/24"); err != nil {
		t.Fatalf("adding the crashed jail address: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatalf("creating the config directory: %v", err)
	}
	if err := os.WriteFile(config, []byte("crashed {}\n"), 0o600); err != nil {
		t.Fatalf("writing the crashed jail config: %v", err)
	}
	store := state.New(env.dataDir)
	now := time.Now().UTC()
	if err := store.SavePorts(ctx, state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: env.jailAddress, JailID: id, AllocatedAt: now}},
	}); err != nil {
		t.Fatalf("saving the crashed allocation: %v", err)
	}
	if err := store.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.SchemaVersion,
		Jails: []jail.Jail{{
			ID: id, Name: name, Hostname: name, State: jail.StateCreating,
			RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
			Address: env.jailAddress, Dataset: clone, ConfigPath: config, CreatedAt: now,
		}},
	}); err != nil {
		t.Fatalf("saving the crashed record: %v", err)
	}

	ps := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "ps", "-a")
	requireQuickstartExit(t, ps, "ps after a clone crash")
	requireQuickstartOutput(t, ps.stdout, name, "partial")

	rm := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rm", id)
	requireQuickstartExit(t, rm, "rm after a clone crash")

	env.assertNoJail(t, ctx, name)
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)
}

func testCrashAfterStart(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 6, true, true, defaultE2EMirror)
	id := "bbbbbbbbb2"
	name := "crash-" + id
	clone := env.datasetRoot + "/jails/" + id
	config := filepath.Join(env.dataDir, "jails", id+".conf")
	datasets := zfs.New(h.host)
	if err := datasets.Clone(ctx, env.imageDataset+"@base", clone); err != nil {
		t.Fatalf("cloning the crashed jail: %v", err)
	}
	mountpoint, err := datasets.GetProperty(ctx, clone, "mountpoint")
	if err != nil {
		t.Fatalf("reading the crashed clone mountpoint: %v", err)
	}
	if err := network.NewLoopback(h.host).AddAddress(ctx, env.interfaceName, env.jailAddress+"/24"); err != nil {
		t.Fatalf("adding the crashed jail address: %v", err)
	}
	store := state.New(env.dataDir)
	now := time.Now().UTC()
	if err := store.SavePorts(ctx, state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: env.jailAddress, JailID: id, AllocatedAt: now}},
	}); err != nil {
		t.Fatalf("saving the crashed allocation: %v", err)
	}
	if err := store.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.SchemaVersion,
		Jails: []jail.Jail{{
			ID: id, Name: name, Hostname: name, State: jail.StateCreating,
			RuntimeMode: jail.RuntimeRunControl, NetworkMode: jail.NetworkLoopbackAlias,
			Address: env.jailAddress, Dataset: clone, ConfigPath: config, CreatedAt: now,
		}},
	}); err != nil {
		t.Fatalf("saving the crashed record: %v", err)
	}
	params := jail.Params{
		ID: id, Name: name, Path: mountpoint, Hostname: name,
		IP4Addr: env.jailAddress, DevfsRuleset: "10",
		RuntimeMode: jail.RuntimeRunControl, ConfigPath: config,
	}
	if _, err := jail.New(h.host).Start(ctx, params); err != nil {
		t.Fatalf("starting the crashed jail: %v", err)
	}

	ps := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "ps", "-a")
	requireQuickstartExit(t, ps, "ps after a start crash")
	requireQuickstartOutput(t, ps.stdout, name, "partial")

	rm := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rm", id)
	requireQuickstartExit(t, rm, "rm after a start crash")

	env.assertNoJail(t, ctx, name)
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)
}

func testOrphanedAllocations(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 7, true, false, defaultE2EMirror)
	id := "ffffffffff"
	now := time.Now().UTC()
	if err := state.New(env.dataDir).SavePorts(ctx, state.PortsFile{
		SchemaVersion: state.SchemaVersion,
		Addresses:     []state.AddressAllocation{{Address: env.jailAddress, JailID: id, AllocatedAt: now}},
		Ports: []state.PortAllocation{{
			HostIP: "0.0.0.0", HostPort: 9999, JailPort: 80,
			Protocol: "tcp", JailID: id, AllocatedAt: now,
		}},
	}); err != nil {
		t.Fatalf("saving the orphaned allocations: %v", err)
	}

	ps := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "ps")
	requireQuickstartExit(t, ps, "ps after orphaned allocations")
	env.assertNoAllocations(t, ctx)

	found := false
	for _, event := range loadFailureEvents(t, env.dataDir) {
		if event.Action == "state.reconcile" && event.Subject == "ports.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("reconciliation did not record the orphaned allocations")
	}
}

func testPullFailure(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 0, false, false, "http://127.0.0.1:1/releases")
	result := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "pull", "freebsd:14.5-RELEASE")
	if result.exit == 0 {
		t.Fatal("pull succeeded with an unreachable mirror")
	}
	if strings.TrimSpace(result.stderr) == "" {
		t.Fatalf("pull failed without an error message:\nstdout:\n%s", result.stdout)
	}

	if exists, err := zfs.New(h.host).Exists(ctx, env.datasetRoot); err != nil || exists {
		t.Fatalf("failed pull created dataset %s (exists=%v, err=%v)", env.datasetRoot, exists, err)
	}
	images, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after a failed pull: %v", err)
	}
	if len(images.Images) != 0 {
		t.Fatalf("failed pull registered images: %+v", images.Images)
	}
	entries, err := os.ReadDir(env.dataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading the data directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "base-") && strings.HasSuffix(entry.Name(), ".txz") {
			t.Fatalf("failed pull left temporary archive %s", entry.Name())
		}
	}
}

func testCloneFailure(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 1, true, true, defaultE2EMirror)
	datasets := zfs.New(h.host)
	if err := datasets.Destroy(ctx, env.imageDataset, true); err != nil {
		t.Fatalf("destroying the image dataset behind the CLI: %v", err)
	}

	result := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config,
		"run", "-d", "--name", "clone-fail", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	if result.exit == 0 {
		t.Fatal("run succeeded with a missing image dataset")
	}
	requireQuickstartOutput(t, result.stderr, "cloning")

	env.assertNoJail(t, ctx, "clone-fail")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, "")

	images, err := state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after the clone failure: %v", err)
	}
	if len(images.Images) != 1 || !strings.HasPrefix(images.Images[0].Identity, env.imageIdentity) {
		t.Fatalf("image record changed after the clone failure: %+v", images.Images)
	}

	rmi := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rmi", "freebsd:14.5-RELEASE")
	requireQuickstartExit(t, rmi, "rmi after a missing image dataset")
	images, err = state.New(env.dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images after rmi: %v", err)
	}
	if len(images.Images) != 0 {
		t.Fatalf("rmi did not purge the image record: %+v", images.Images)
	}
}

func testStartFailure(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 2, true, true, defaultE2EMirror)
	datasets := zfs.New(h.host)
	mountpoint, err := datasets.GetProperty(ctx, env.imageDataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading the image mountpoint: %v", err)
	}
	shell := filepath.Join(mountpoint, "bin", "sh")
	if err := os.Rename(shell, shell+".hidden"); err != nil {
		t.Fatalf("removing the jail shell: %v", err)
	}
	if err := datasets.Destroy(ctx, env.imageDataset+"@base", false); err != nil {
		t.Fatalf("destroying the old base snapshot: %v", err)
	}
	if err := datasets.Snapshot(ctx, env.imageDataset, "base"); err != nil {
		t.Fatalf("snapshotting the broken image: %v", err)
	}

	result := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config,
		"run", "-d", "--name", "start-fail", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	if result.exit == 0 {
		t.Fatal("run succeeded without a jail shell")
	}
	requireQuickstartOutput(t, result.stderr, "starting jail")

	env.assertNoJail(t, ctx, "start-fail")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, "")
}

func testStopFailure(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 3, true, true, defaultE2EMirror)
	run := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config,
		"run", "-d", "--name", "stop-fail", "freebsd:14.5-RELEASE", "/bin/sh", "-c",
		`trap "" TERM; while :; do sleep 1; done`)
	requireQuickstartExit(t, run, "run")
	id := strings.TrimSpace(run.stdout)
	waitForJail(ctx, t, jail.New(h.host), "stop-fail")

	stop := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "stop", "stop-fail")
	requireQuickstartExit(t, stop, "stop")
	env.assertNoJail(t, ctx, "stop-fail")
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)

	execStopped := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "exec", "stop-fail", "/bin/true")
	if execStopped.exit == 0 {
		t.Fatal("exec succeeded on a stopped jail")
	}
	requireQuickstartOutput(t, execStopped.stderr, "jail is not running")

	events := loadFailureEvents(t, env.dataDir)
	found := false
	for _, event := range events {
		if event.Action != "jail.stop" || event.Subject != id {
			continue
		}
		found = true
		if event.Outcome != state.OutcomeWarning {
			t.Errorf("jail.stop outcome = %q, want %q", event.Outcome, state.OutcomeWarning)
		}
		if forced, _ := event.Detail["forced"].(bool); !forced {
			t.Errorf("jail.stop detail forced = %v, want true", event.Detail["forced"])
		}
	}
	if !found {
		t.Fatalf("no jail.stop event for %s", id)
	}

	remove := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rm", "stop-fail")
	requireQuickstartExit(t, remove, "rm")
	env.assertNoJail(t, ctx, "stop-fail")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)
}

func testDestroyFailure(t *testing.T, h *harness) {
	ctx, cancel := testContext(t)
	defer cancel()

	env := newFailureEnvironment(t, ctx, h, 4, true, true, defaultE2EMirror)
	run := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config,
		"run", "-d", "--name", "destroy-fail", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, run, "run")
	id := strings.TrimSpace(run.stdout)
	waitForJail(ctx, t, jail.New(h.host), "destroy-fail")

	stop := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "stop", "destroy-fail")
	requireQuickstartExit(t, stop, "stop")
	env.assertNoJail(t, ctx, "destroy-fail")
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)

	datasets := zfs.New(h.host)
	clone := env.datasetRoot + "/jails/" + id
	mountpoint, err := datasets.GetProperty(ctx, clone, "mountpoint")
	if err != nil {
		t.Fatalf("reading the clone mountpoint: %v", err)
	}
	hold := filepath.Join(mountpoint, "hold")
	if err := os.MkdirAll(hold, 0o755); err != nil {
		t.Fatalf("creating the hold directory: %v", err)
	}
	holdMounted := false
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), failureTimeout)
		defer cleanupCancel()
		if holdMounted {
			_, _ = h.host.Run(cleanupCtx, "/sbin/umount", hold)
		}
		_ = os.RemoveAll(hold)
	})
	runHostCommand(ctx, t, h, "/sbin/mount", "-t", "nullfs", "/tmp", hold)
	holdMounted = true

	remove := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rm", "destroy-fail")
	if remove.exit == 0 {
		t.Fatal("rm succeeded while the clone was busy")
	}
	requireQuickstartOutput(t, remove.stderr, "busy")

	if exists, err := datasets.Exists(ctx, clone); err != nil || !exists {
		t.Fatalf("clone %s should remain after the failed rm (exists=%v, err=%v)", clone, exists, err)
	}
	jailsFile, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails after the failed rm: %v", err)
	}
	if len(jailsFile.Jails) != 1 || jailsFile.Jails[0].Name != "destroy-fail" {
		t.Fatalf("jail record should remain after the failed rm: %+v", jailsFile.Jails)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "jails", id+".conf")); err != nil {
		t.Fatalf("jail config should remain after the failed rm: %v", err)
	}
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)

	if output, err := h.host.Run(ctx, "/sbin/umount", hold); err != nil || output.ExitCode != 0 {
		t.Fatalf("unmounting the hold: %v: %s", err, output.Stderr)
	}
	holdMounted = false

	retry := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "rm", "destroy-fail")
	requireQuickstartExit(t, retry, "rm retry")
	env.assertNoJail(t, ctx, "destroy-fail")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, id)
}

func newFailureEnvironment(
	t *testing.T,
	ctx context.Context,
	h *harness,
	index int,
	hostSetup, pull bool,
	mirror string,
) *failureEnvironment {
	t.Helper()
	env := &failureEnvironment{
		h:             h,
		datasetRoot:   fmt.Sprintf("%s/failure-%d", h.dataset, index),
		dataDir:       filepath.Join(t.TempDir(), "state"),
		interfaceName: loopbackName(100 + index),
		subnet:        fmt.Sprintf("10.97.%d.0/24", index+1),
	}
	env.gateway, env.jailAddress = quickstartAddresses(t, env.subnet)
	env.config = writeE2EConfig(t, h, env.datasetRoot, env.dataDir, env.interfaceName, env.subnet, mirror)
	t.Cleanup(func() { env.cleanup(t) })

	if !hostSetup {
		if err := os.MkdirAll(env.dataDir, 0o700); err != nil {
			t.Fatalf("creating the data directory: %v", err)
		}
	}
	if hostSetup {
		result := runQuickstartCLI(ctx, t, quickstartCLIPath(t), env.config, "host-setup", "-y")
		requireQuickstartExit(t, result, "host-setup")
	}
	if pull {
		env.pull(t, ctx)
	}
	return env
}

func (e *failureEnvironment) pull(t *testing.T, ctx context.Context) {
	t.Helper()
	if e.h.seed == nil {
		t.Fatal("the E2E image seed is not prepared")
	}
	record := e.h.seed.image
	target := e.datasetRoot + "/images/" + path.Base(record.Dataset)
	datasets := zfs.New(e.h.host)
	if err := datasets.Clone(ctx, record.Dataset+"@"+record.Snapshot, target); err != nil {
		t.Fatalf("cloning the seed image to %s: %v", target, err)
	}
	if err := datasets.SetProperty(ctx, target, "harry:identity", record.Identity); err != nil {
		t.Fatalf("recording the identity on %s: %v", target, err)
	}
	if err := datasets.SetProperty(ctx, target, "harry:encoding", strconv.Itoa(record.EncodingVersion)); err != nil {
		t.Fatalf("recording the encoding version on %s: %v", target, err)
	}
	if err := datasets.SetProperty(ctx, target, "mountpoint", "/"+target); err != nil {
		t.Fatalf("setting the mountpoint of %s: %v", target, err)
	}
	mounted, err := datasets.GetProperty(ctx, target, "mounted")
	if err != nil {
		t.Fatalf("checking whether %s is mounted: %v", target, err)
	}
	if mounted != "yes" {
		if err := datasets.Mount(ctx, target); err != nil {
			t.Fatalf("mounting %s: %v", target, err)
		}
	}
	if err := datasets.Snapshot(ctx, target, record.Snapshot); err != nil {
		t.Fatalf("snapshotting %s@%s: %v", target, record.Snapshot, err)
	}
	record.Dataset = target
	if err := state.New(e.dataDir).SaveImages(ctx, state.ImagesFile{
		SchemaVersion: state.SchemaVersion,
		Images:        []jail.Image{record},
	}); err != nil {
		t.Fatalf("saving the seed image record: %v", err)
	}
	e.imageIdentity = record.Identity
	e.imageDataset = target
}

func (e *failureEnvironment) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), failureTimeout)
	defer cancel()

	if cli, err := e2eCLIPath(); err == nil {
		if file, err := state.New(e.dataDir).LoadJails(ctx); err == nil {
			for _, record := range file.Jails {
				_ = runQuickstartCLI(ctx, t, cli, e.config, "stop", record.Name)
				_ = runQuickstartCLI(ctx, t, cli, e.config, "rm", record.Name)
			}
		}
	}
	manager := jail.New(e.h.host)
	if runtimes, err := manager.List(ctx); err == nil {
		for _, runtime := range runtimes {
			if pathWithinDataset(runtime.Path, e.datasetRoot) {
				_ = manager.Remove(ctx, runtime.Name)
			}
		}
	}
	_ = zfs.New(e.h.host).Destroy(ctx, e.datasetRoot, true)
	_, _ = e.h.host.Run(ctx, "/sbin/ifconfig", e.interfaceName, "destroy")
}

func (e *failureEnvironment) assertNoJail(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	runtimes, err := jail.New(e.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing jails: %v", err)
	}
	for _, runtime := range runtimes {
		if runtime.Name == name || pathWithinDataset(runtime.Path, e.datasetRoot) {
			t.Fatalf("jail %s still exists at %s", runtime.Name, runtime.Path)
		}
	}
}

func (e *failureEnvironment) assertNoClone(t *testing.T, ctx context.Context) {
	t.Helper()
	names, err := zfs.New(e.h.host).List(ctx)
	if err != nil {
		t.Fatalf("listing datasets: %v", err)
	}
	prefix := e.datasetRoot + "/jails/"
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			t.Fatalf("clone %s still exists", name)
		}
	}
}

func (e *failureEnvironment) assertNoConfig(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dataDir, "jails"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("reading jail configs: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".conf") {
			t.Fatalf("jail config %s still exists", entry.Name())
		}
	}
}

func (e *failureEnvironment) assertNoAllocations(t *testing.T, ctx context.Context) {
	t.Helper()
	ports, err := state.New(e.dataDir).LoadPorts(ctx)
	if err != nil {
		t.Fatalf("loading ports: %v", err)
	}
	if len(ports.Addresses) != 0 || len(ports.Ports) != 0 {
		t.Fatalf("allocations still exist: %+v", ports)
	}
}

func (e *failureEnvironment) assertNoAddress(t *testing.T, ctx context.Context) {
	t.Helper()
	output := runHostCommand(ctx, t, e.h, "/sbin/ifconfig", e.interfaceName)
	if strings.Contains(output, e.jailAddress) {
		t.Fatalf("jail address %s still exists:\n%s", e.jailAddress, output)
	}
	requireQuickstartOutput(t, output, e.gateway)
}

func (e *failureEnvironment) assertNoJailAnchor(t *testing.T, ctx context.Context, id string) {
	t.Helper()
	if id == "" {
		output := runHostCommand(ctx, t, e.h, "/sbin/pfctl", "-sA")
		if regexp.MustCompile(`harry/[0-9a-f]{10}`).MatchString(output) {
			t.Fatalf("unexpected jail anchor:\n%s", output)
		}
		return
	}
	result, err := e.h.host.Run(ctx, "/sbin/pfctl", "-a", "harry/"+id, "-sr")
	if err != nil {
		t.Fatalf("reading the jail anchor: %v", err)
	}
	if strings.TrimSpace(string(result.Stdout)) != "" {
		t.Fatalf("jail anchor still has rules:\n%s", result.Stdout)
	}
}

func loadFailureEvents(t *testing.T, dataDir string) []state.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, "events.jsonl"))
	if err != nil {
		t.Fatalf("reading events: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	events := make([]state.Event, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event state.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("decoding event %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func parsePullOutput(t *testing.T, output string) (string, string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		t.Fatalf("pull output has %d lines, want identity and dataset:\n%s", len(lines), output)
	}
	return lines[0], lines[1]
}
