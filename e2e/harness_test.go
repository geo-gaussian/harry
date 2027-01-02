//go:build freebsd

package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const (
	harnessTimeout = 10 * time.Minute
	testTimeout    = 5 * time.Minute
)

type harness struct {
	root          string
	pool          string
	dataset       string
	image         string
	stateFile     string
	anchor        string
	jailName      string
	env           []string
	host          runner.CommandRunner
	seed          *imageSeed
	helperCmd     *exec.Cmd
	helperDone    chan struct{}
	helperErr     error
	helperDirMade bool
}

var testHarness *harness

// TestMain owns the test environment so a failing test still tears it down.
func TestMain(m *testing.M) {
	if handled, code := runHelperSocketClientChild(); handled {
		os.Exit(code)
	}
	if os.Getenv("HP_E2E") != "1" {
		fmt.Println("e2e: skipping; set HP_E2E=1 and run as root on FreeBSD")
		os.Exit(0)
	}
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) (code int) {
	h, err := newHarness()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	testHarness = h

	ctx, cancel := context.WithTimeout(context.Background(), harnessTimeout)
	defer cancel()

	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), harnessTimeout)
		defer cleanupCancel()
		if err := h.cleanupImageSeed(cleanupCtx); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: cleaning the image seed:", err)
			if code == 0 {
				code = 1
			}
		}
		if err := h.removeJails(cleanupCtx); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: removing leftover jails:", err)
			if code == 0 {
				code = 1
			}
		}
		if err := h.teardown(cleanupCtx); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: teardown:", err)
			if code == 0 {
				code = 1
			}
		}
		if err := h.verifyTeardown(cleanupCtx); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: teardown verification:", err)
			if code == 0 {
				code = 1
			}
		}
	}()

	if err := h.reportVersion(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: reporting the FreeBSD version:", err)
		return 1
	}
	if err := prepareQuickstartEnvironment(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: preparing the quickstart environment:", err)
		return 1
	}
	if err := h.setup(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: setup:", err)
		return 1
	}
	if err := h.startHelper(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: starting helper:", err)
		return 1
	}
	defer func() {
		if err := h.stopHelper(); err != nil {
			fmt.Fprintln(os.Stderr, "e2e: stopping helper:", err)
			if code == 0 {
				code = 1
			}
		}
	}()
	if err := h.prepareImageSeed(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: preparing the image seed:", err)
		return 1
	}
	return m.Run()
}

func newHarness() (*harness, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("the E2E harness must run as root")
	}
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}

	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	h := &harness{
		root:      root,
		pool:      "hp-test-e2e-" + suffix,
		dataset:   "hp-test-e2e-" + suffix + "/harry",
		image:     filepath.Join(os.TempDir(), "harry-e2e-"+suffix+".img"),
		stateFile: filepath.Join("/var/run", "harry-e2e-"+suffix+".env"),
		anchor:    "harry/test/e2e-" + suffix,
		jailName:  "hpe2e-" + suffix,
		host:      runner.New(),
	}
	h.env = []string{
		"HP_TEST_POOL=" + h.pool,
		"HP_TEST_DATASET=" + h.dataset,
		"HP_TEST_IMAGE=" + h.image,
		"HP_TEST_STATE=" + h.stateFile,
		"HP_TEST_ANCHOR=" + h.anchor,
		"HP_TEST_MANAGE_PF=1",
	}
	return h, nil
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the working directory")
		}
		dir = parent
	}
}

func (h *harness) reportVersion(ctx context.Context) error {
	version, err := h.host.Run(ctx, "freebsd-version", "-kru")
	if err != nil {
		return err
	}
	if version.ExitCode != 0 {
		return fmt.Errorf("freebsd-version -kru: %s", strings.TrimSpace(string(version.Stderr)))
	}
	fmt.Printf("e2e: freebsd-version -kru:\n%s", version.Stdout)

	uname, err := h.host.Run(ctx, "uname", "-K", "-U", "-m")
	if err != nil {
		return err
	}
	if uname.ExitCode != 0 {
		return fmt.Errorf("uname -K -U -m: %s", strings.TrimSpace(string(uname.Stderr)))
	}
	fmt.Printf("e2e: uname -K -U -m: %s", uname.Stdout)
	h.reportDiagnostics(ctx)
	return nil
}

const diagnosticValueLimit = 160

func (h *harness) reportDiagnostics(ctx context.Context) {
	fields := []struct {
		name   string
		binary string
		args   []string
	}{
		{name: "cpu_model", binary: "sysctl", args: []string{"-n", "hw.model"}},
		{name: "cpu_count", binary: "sysctl", args: []string{"-n", "hw.ncpu"}},
		{name: "memory_bytes", binary: "sysctl", args: []string{"-n", "hw.physmem"}},
		{name: "vm_guest", binary: "sysctl", args: []string{"-n", "kern.vm_guest"}},
	}
	for _, field := range fields {
		value := "unavailable"
		if result, err := h.host.Run(ctx, field.binary, field.args...); err == nil && result.ExitCode == 0 {
			if bounded := boundedDiagnostic(string(result.Stdout)); bounded != "" {
				value = bounded
			}
		}
		fmt.Printf("e2e: guest %s=%s\n", field.name, value)
	}
}

func boundedDiagnostic(raw string) string {
	var out strings.Builder
	for _, char := range strings.TrimSpace(raw) {
		size := utf8.RuneLen(char)
		if out.Len()+size > diagnosticValueLimit {
			break
		}
		if char < 0x20 || char == 0x7f {
			out.WriteByte(' ')
			continue
		}
		out.WriteRune(char)
	}
	return strings.TrimSpace(out.String())
}

func (h *harness) setup(ctx context.Context) error {
	output, err := h.script(ctx, "setup")
	fmt.Print(output)
	if err != nil {
		return fmt.Errorf("scripts/test-env.sh setup: %w", err)
	}
	return nil
}

func (h *harness) teardown(ctx context.Context) error {
	output, err := h.script(ctx, "teardown")
	fmt.Print(output)
	if err != nil {
		return fmt.Errorf("scripts/test-env.sh teardown: %w", err)
	}
	return nil
}

func (h *harness) script(ctx context.Context, action string) (string, error) {
	command := exec.CommandContext(ctx, "sh", filepath.Join(h.root, "scripts", "test-env.sh"), action)
	command.Dir = h.root
	command.Env = append(os.Environ(), h.env...)
	output, err := command.CombinedOutput()
	return string(output), err
}

// prepareQuickstartEnvironment enables pf and resets the disposable guest's
// /etc/pf.conf to a permissive operator baseline with no harry anchors.
// host-setup owns the managed pf.conf and devfs.rules blocks from here on.
func prepareQuickstartEnvironment(ctx context.Context) error {
	const pfConf = "/etc/pf.conf"

	_ = exec.CommandContext(ctx, "/sbin/kldload", "pf").Run()
	_ = exec.CommandContext(ctx, "/sbin/pfctl", "-e").Run()

	if err := os.WriteFile(pfConf, []byte("pass all\n"), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", pfConf, err)
	}
	return nil
}

func (h *harness) removeJails(ctx context.Context) error {
	manager := jail.New(h.host)
	runtimes, err := manager.List(ctx)
	if err != nil {
		return fmt.Errorf("listing jails: %w", err)
	}

	failures := make([]error, 0)
	for _, runtime := range runtimes {
		if runtime.Name != h.jailName && !pathWithinDataset(runtime.Path, h.dataset) {
			continue
		}
		if err := manager.Remove(ctx, runtime.Name); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", runtime.Name, err))
		}
	}
	return errors.Join(failures...)
}

func (h *harness) verifyTeardown(ctx context.Context) error {
	if err := h.expectCommandFailure(ctx, "/sbin/zpool", "list", "-H", "-o", "name", h.pool); err != nil {
		return fmt.Errorf("pool %s still exists: %w", h.pool, err)
	}
	if err := h.expectCommandFailure(ctx, "/sbin/zfs", "list", "-H", "-o", "name", h.dataset); err != nil {
		return fmt.Errorf("dataset %s still exists: %w", h.dataset, err)
	}
	for _, path := range []string{h.image, h.stateFile} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s still exists", path)
		}
	}

	rules, err := h.host.Run(ctx, "/sbin/pfctl", "-a", h.anchor, "-sr")
	if err != nil {
		return fmt.Errorf("reading anchor %s: %w", h.anchor, err)
	}
	if strings.TrimSpace(string(rules.Stdout)) != "" {
		return fmt.Errorf("anchor %s still has rules: %s", h.anchor, rules.Stdout)
	}

	if err := h.expectNoJail(ctx); err != nil {
		return err
	}
	if err := h.expectNoTestLoopbackAddresses(ctx); err != nil {
		return err
	}
	return h.expectNoMD(ctx)
}

func (h *harness) expectNoTestLoopbackAddresses(ctx context.Context) error {
	result, err := h.host.Run(ctx, "/sbin/ifconfig")
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("reading interfaces after teardown: %s", result.Stderr)
	}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "inet" {
			continue
		}
		address := strings.Split(fields[1], "/")[0]
		if strings.HasPrefix(address, "10.96.") || strings.HasPrefix(address, "10.97.") ||
			strings.HasPrefix(address, "10.99.") {
			return fmt.Errorf("test loopback address %s remains after teardown", address)
		}
	}
	return nil
}

func (h *harness) expectCommandFailure(ctx context.Context, name string, args ...string) error {
	result, err := h.host.Run(ctx, name, args...)
	if err != nil {
		return err
	}
	if result.ExitCode == 0 {
		return errors.New("command unexpectedly succeeded")
	}
	return nil
}

func (h *harness) expectNoJail(ctx context.Context) error {
	runtimes, err := jail.New(h.host).List(ctx)
	if err != nil {
		return fmt.Errorf("listing jails after teardown: %w", err)
	}
	for _, runtime := range runtimes {
		if runtime.Name == h.jailName || pathWithinDataset(runtime.Path, h.dataset) {
			return fmt.Errorf("jail %s still exists at %s", runtime.Name, runtime.Path)
		}
	}
	return nil
}

func (h *harness) expectNoMD(ctx context.Context) error {
	result, err := h.host.Run(ctx, "/sbin/mdconfig", "-l", "-t", "vnode")
	if err != nil {
		return err
	}
	for _, md := range strings.Fields(string(result.Stdout)) {
		info, err := h.host.Run(ctx, "/sbin/mdconfig", "-lv", "-u", md)
		if err != nil {
			return err
		}
		if strings.Contains(string(info.Stdout), h.image) {
			return fmt.Errorf("md device %s still backs %s", md, h.image)
		}
	}
	return nil
}

func requireHarness(t *testing.T) *harness {
	t.Helper()
	if testHarness == nil {
		t.Fatal("the E2E harness is not initialised")
	}
	return testHarness
}

func pathWithinDataset(path, dataset string) bool {
	return strings.HasPrefix(strings.TrimPrefix(path, "/"), strings.Trim(dataset, "/")+"/")
}

func (h *harness) requireOnlyGatewayAddress(ctx context.Context, t *testing.T, interfaceName, gateway string) {
	t.Helper()
	result, err := h.host.Run(ctx, "/sbin/ifconfig", interfaceName)
	if err != nil {
		t.Fatalf("reading %s after cleanup: %v", interfaceName, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("reading %s after cleanup: %s", interfaceName, result.Stderr)
	}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "inet" {
			continue
		}
		address := strings.Split(fields[1], "/")[0]
		if address != gateway {
			t.Fatalf("jail address %s remains on %s:\n%s", fields[1], interfaceName, result.Stdout)
		}
	}
}

func testContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	return ctx, cancel
}

func TestHarnessCreatesFileBackedPoolAndAnchor(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := testContext(t)
	defer cancel()

	exists, err := zfs.New(h.host).Exists(ctx, h.dataset)
	if err != nil {
		t.Fatalf("checking dataset %s: %v", h.dataset, err)
	}
	if !exists {
		t.Fatalf("dataset %s is missing", h.dataset)
	}
	if _, err := os.Stat(h.image); err != nil {
		t.Fatalf("backing image %s: %v", h.image, err)
	}

	status, err := h.host.Run(ctx, "/sbin/zpool", "status", "-P", h.pool)
	if err != nil {
		t.Fatalf("reading zpool status: %v", err)
	}
	if status.ExitCode != 0 {
		t.Fatalf("zpool status: %s", status.Stderr)
	}
	if !strings.Contains(string(status.Stdout), "/dev/md") {
		t.Errorf("zpool status does not show a file-backed md device:\n%s", status.Stdout)
	}

	rules, err := h.host.Run(ctx, "/sbin/pfctl", "-a", h.anchor, "-sr")
	if err != nil {
		t.Fatalf("reading anchor %s: %v", h.anchor, err)
	}
	if rules.ExitCode != 0 {
		t.Fatalf("pfctl -a %s -sr: %s", h.anchor, rules.Stderr)
	}
	if strings.TrimSpace(string(rules.Stdout)) == "" {
		t.Errorf("anchor %s has no rules", h.anchor)
	}
}

func TestHarnessRunsZFSOperations(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := testContext(t)
	defer cancel()

	manager := zfs.New(h.host)
	source := h.dataset + "/harness/source"
	clone := h.dataset + "/harness/clone"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), testTimeout)
		defer cleanupCancel()
		_ = manager.Destroy(cleanupCtx, clone, true)
		_ = manager.Destroy(cleanupCtx, source, true)
	})

	created, err := manager.EnsureDataset(ctx, source)
	if err != nil {
		t.Fatalf("creating %s: %v", source, err)
	}
	if !created {
		t.Fatalf("dataset %s already existed", source)
	}

	mountpoint, err := manager.GetProperty(ctx, source, "mountpoint")
	if err != nil {
		t.Fatalf("reading the mountpoint of %s: %v", source, err)
	}
	if mountpoint == "" || mountpoint == "none" || !filepath.IsAbs(mountpoint) {
		t.Fatalf("dataset %s has an unusable mountpoint %q", source, mountpoint)
	}

	marker := filepath.Join(mountpoint, "marker")
	if err := os.WriteFile(marker, []byte("harry-e2e"), 0o644); err != nil {
		t.Fatalf("writing %s: %v", marker, err)
	}
	if err := manager.Snapshot(ctx, source, "base"); err != nil {
		t.Fatalf("snapshotting %s: %v", source, err)
	}
	if err := manager.Clone(ctx, source+"@base", clone); err != nil {
		t.Fatalf("cloning %s: %v", clone, err)
	}

	exists, err := manager.Exists(ctx, clone)
	if err != nil {
		t.Fatalf("checking clone %s: %v", clone, err)
	}
	if !exists {
		t.Fatalf("clone %s does not exist", clone)
	}

	cloneMount := filepath.Join(filepath.Dir(mountpoint), "clone-mount")
	if err := manager.SetProperty(ctx, clone, "mountpoint", cloneMount); err != nil {
		t.Fatalf("setting the clone mountpoint: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(cloneMount, "marker"))
	if err != nil {
		t.Fatalf("reading the marker through the clone: %v", err)
	}
	if string(data) != "harry-e2e" {
		t.Errorf("clone marker = %q, want harry-e2e", data)
	}

	if err := manager.Destroy(ctx, clone, true); err != nil {
		t.Fatalf("destroying %s: %v", clone, err)
	}
	exists, err = manager.Exists(ctx, clone)
	if err != nil {
		t.Fatalf("checking clone %s after destroy: %v", clone, err)
	}
	if exists {
		t.Fatalf("clone %s still exists", clone)
	}

	if err := manager.Destroy(ctx, source, true); err != nil {
		t.Fatalf("destroying %s: %v", source, err)
	}
	exists, err = manager.Exists(ctx, source)
	if err != nil {
		t.Fatalf("checking source %s after destroy: %v", source, err)
	}
	if exists {
		t.Fatalf("source %s still exists", source)
	}
}

func TestHarnessRunsJailOperations(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := testContext(t)
	defer cancel()

	datasets := zfs.New(h.host)
	rootDataset := h.dataset + "/harness/jail"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), testTimeout)
		defer cleanupCancel()
		_ = datasets.Destroy(cleanupCtx, rootDataset, true)
	})

	created, err := datasets.EnsureDataset(ctx, rootDataset)
	if err != nil {
		t.Fatalf("creating %s: %v", rootDataset, err)
	}
	if !created {
		t.Fatalf("dataset %s already existed", rootDataset)
	}

	mountpoint, err := datasets.GetProperty(ctx, rootDataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading the mountpoint of %s: %v", rootDataset, err)
	}
	bin := filepath.Join(mountpoint, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("creating %s: %v", bin, err)
	}
	if err := copyFile("/rescue/sh", filepath.Join(bin, "sh")); err != nil {
		t.Fatalf("installing a static shell: %v", err)
	}

	manager := jail.New(h.host)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), testTimeout)
		defer cleanupCancel()
		_ = manager.Remove(cleanupCtx, h.jailName)
	})

	result, err := h.host.Run(ctx, jail.DefaultJailBinary, "-c",
		"name="+h.jailName,
		"path="+mountpoint,
		"host.hostname="+h.jailName,
		"ip4=disable",
		"exec.start=/bin/sh -c 'exit 0'",
		"persist",
	)
	if err != nil {
		t.Fatalf("starting jail %s: %v", h.jailName, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("starting jail %s: %s", h.jailName, result.Stderr)
	}
	waitForJail(ctx, t, manager, h.jailName)

	execResult, err := manager.Exec(ctx, h.jailName, []string{"/bin/sh", "-c", "printf hp-e2e-jail"}, false)
	if err != nil {
		t.Fatalf("executing in jail %s: %v", h.jailName, err)
	}
	if execResult.ExitCode != 0 {
		t.Fatalf("executing in jail %s: %s", h.jailName, execResult.Stderr)
	}
	if got := strings.TrimSpace(string(execResult.Stdout)); got != "hp-e2e-jail" {
		t.Errorf("jail output = %q, want hp-e2e-jail", got)
	}

	if err := manager.Remove(ctx, h.jailName); err != nil {
		t.Fatalf("removing jail %s: %v", h.jailName, err)
	}
	runtimes, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("listing jails: %v", err)
	}
	for _, runtime := range runtimes {
		if runtime.Name == h.jailName {
			t.Fatalf("jail %s still exists", h.jailName)
		}
	}
}

func TestHarnessReportsFreeBSDVersion(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := testContext(t)
	defer cancel()

	result, err := h.host.Run(ctx, "freebsd-version", "-kru")
	if err != nil {
		t.Fatalf("freebsd-version: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("freebsd-version -kru: %s", result.Stderr)
	}
	lines := strings.Fields(string(result.Stdout))
	if len(lines) < 3 {
		t.Fatalf("freebsd-version -kru returned %q", result.Stdout)
	}
	for _, line := range lines {
		if !strings.Contains(line, "RELEASE") {
			t.Errorf("freebsd-version line %q does not name a RELEASE", line)
		}
	}

	uname, err := h.host.Run(ctx, "uname", "-K", "-U", "-m")
	if err != nil {
		t.Fatalf("uname: %v", err)
	}
	if uname.ExitCode != 0 {
		t.Fatalf("uname -K -U -m: %s", uname.Stderr)
	}
	t.Logf("freebsd-version -kru: %s", strings.Join(lines, " "))
	t.Logf("uname -K -U -m: %s", strings.TrimSpace(string(uname.Stdout)))
}

func waitForJail(ctx context.Context, t *testing.T, manager *jail.Adapter, name string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runtimes, err := manager.List(ctx)
		if err == nil {
			for _, runtime := range runtimes {
				if runtime.Name == name {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("jail %s did not appear: %v", name, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func copyFile(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o755)
}
