//go:build freebsd

package e2e

// cspell:ignore pfilctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const quickstartTimeout = 15 * time.Minute

var quickstartJailID = regexp.MustCompile(`^[0-9a-f]{10}$`)

type quickstartResult struct {
	stdout string
	stderr string
	exit   int
}

// TestQuickstartDocumentedFlow runs the Phase 1 operator flow from the
// quickstart against the real CLI and asserts both output and host state.
func TestQuickstartDocumentedFlow(t *testing.T) {
	h := requireHarness(t)
	cli := quickstartCLIPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()

	datasetRoot := h.dataset + "/quickstart"
	dataDir := filepath.Join(t.TempDir(), "state")
	interfaceName := loopbackName(0)
	subnet := fmt.Sprintf("10.99.%d.0/24", os.Getpid()%250+1)
	gateway, jailAddress := quickstartAddresses(t, subnet)
	configPath := writeQuickstartConfig(t, h, datasetRoot, dataDir, interfaceName, subnet)

	// A failed attempt can leave a jail behind in the shared guest. Remove the
	// names this test owns before starting and after finishing.
	removeQuickstartJails(ctx, h)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cleanupCancel()
		removeQuickstartJails(cleanupCtx, h)
		_ = zfs.New(h.host).Destroy(cleanupCtx, datasetRoot, true)
		_, _ = h.host.Run(cleanupCtx, "/sbin/ifconfig", interfaceName, "destroy")
	})

	// 1. Prepare the host.
	dry := runQuickstartCLI(ctx, t, cli, configPath, "host-setup", "--dry-run", "-y")
	requireQuickstartExit(t, dry, "host-setup --dry-run")
	requireQuickstartOutput(t, dry.stdout,
		"would change: create dataset "+datasetRoot,
		"would change: create data directory "+dataDir,
	)
	if exists, err := zfs.New(h.host).Exists(ctx, datasetRoot); err != nil || exists {
		t.Fatalf("dry run created dataset %s (exists=%v, err=%v)", datasetRoot, exists, err)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run created data directory %s (err=%v)", dataDir, err)
	}

	first := runQuickstartCLI(ctx, t, cli, configPath, "host-setup", "-y")
	requireQuickstartExit(t, first, "host-setup")
	requireQuickstartOutput(t, first.stdout,
		"change: create dataset "+datasetRoot,
		"change: create dataset "+datasetRoot+"/images",
		"change: create dataset "+datasetRoot+"/jails",
		"change: create dataset "+datasetRoot+"/layers",
		"change: create dataset "+datasetRoot+"/build",
		"change: create data directory "+dataDir,
		"check: pf anchor: harry",
		"check: devfs ruleset: harry",
	)
	pfContents, err := os.ReadFile("/etc/pf.conf")
	if err != nil {
		t.Fatalf("reading /etc/pf.conf: %v", err)
	}
	requireQuickstartOutput(t, string(pfContents),
		"# BEGIN harry",
		"rdr-anchor \"harry/*\"",
		"anchor \"harry/*\"",
		"pass all",
	)
	pfBackup, err := os.ReadFile("/etc/pf.conf.pre-harry")
	if err != nil {
		t.Fatalf("reading the retained pf.conf backup: %v", err)
	}
	requireQuickstartOutput(t, string(pfBackup), "pass all")
	devfsContents, err := os.ReadFile("/etc/devfs.rules")
	if err != nil {
		t.Fatalf("reading /etc/devfs.rules: %v", err)
	}
	requireQuickstartOutput(t, string(devfsContents),
		"# BEGIN harry",
		"[harry=",
		"add include $devfsrules_unhide_basic",
	)

	datasets := zfs.New(h.host)
	for _, name := range []string{
		datasetRoot,
		datasetRoot + "/images",
		datasetRoot + "/jails",
		datasetRoot + "/layers",
		datasetRoot + "/build",
	} {
		exists, err := datasets.Exists(ctx, name)
		if err != nil {
			t.Fatalf("checking dataset %s: %v", name, err)
		}
		if !exists {
			t.Fatalf("host-setup did not create %s", name)
		}
	}
	ifconfig := runHostCommand(ctx, t, h, "/sbin/ifconfig", interfaceName)
	requireQuickstartOutput(t, ifconfig, gateway)
	netif, err := os.ReadFile("/etc/rc.conf.d/netif")
	if err != nil {
		t.Fatalf("reading /etc/rc.conf.d/netif: %v", err)
	}
	requireQuickstartOutput(t, string(netif),
		`cloned_interfaces="`+interfaceName+`"`,
		`ifconfig_`+interfaceName+`_alias0="inet `+gateway+`/24"`,
	)

	second := runQuickstartCLI(ctx, t, cli, configPath, "host-setup", "-y")
	requireQuickstartExit(t, second, "host-setup second run")
	if strings.Contains(second.stdout, "change:") {
		t.Fatalf("second host-setup reported changes:\n%s", second.stdout)
	}
	requireQuickstartOutput(t, second.stdout, "check: datasets: "+datasetRoot+" is initialised")

	// 2. Pull a base image and list it.
	pull := runQuickstartCLI(ctx, t, cli, configPath, "pull", "freebsd:14.5-RELEASE")
	requireQuickstartExit(t, pull, "pull")
	lines := strings.Split(strings.TrimSpace(pull.stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("pull output has %d lines, want identity and dataset:\n%s", len(lines), pull.stdout)
	}
	identity := lines[0]
	imageDataset := lines[1]
	if !strings.HasPrefix(identity, "freebsd:14.5-RELEASE@sha256:") {
		t.Fatalf("pull identity = %q", identity)
	}
	if !strings.HasPrefix(imageDataset, datasetRoot+"/images/") {
		t.Fatalf("image dataset = %q, want a child of %s/images", imageDataset, datasetRoot)
	}
	fullIdentity, err := datasets.GetProperty(ctx, imageDataset, "harry:identity")
	if err != nil {
		t.Fatalf("reading harry:identity: %v", err)
	}
	shortPrefix := identity[:strings.Index(identity, "@sha256:")+len("@sha256:")+12]
	if !strings.HasPrefix(fullIdentity, shortPrefix) {
		t.Fatalf("stored identity %q does not match printed identity %q", fullIdentity, identity)
	}
	encoding, err := datasets.GetProperty(ctx, imageDataset, "harry:encoding")
	if err != nil {
		t.Fatalf("reading harry:encoding: %v", err)
	}
	if encoding != "1" {
		t.Errorf("harry:encoding = %q, want 1", encoding)
	}
	snapshots := runHostCommand(ctx, t, h, "/sbin/zfs", "list", "-H", "-o", "name", "-t", "snapshot", imageDataset)
	requireQuickstartOutput(t, snapshots, imageDataset+"@base")

	images := runQuickstartCLI(ctx, t, cli, configPath, "images")
	requireQuickstartExit(t, images, "images")
	requireQuickstartOutput(t, images.stdout, "IDENTITY", "DIGEST", "SIZE", "AGE", "freebsd:14.5-RELEASE", "sha256:")

	repeat := runQuickstartCLI(ctx, t, cli, configPath, "pull", "freebsd:14.5-RELEASE")
	requireQuickstartExit(t, repeat, "pull repeat")
	if repeat.stdout != pull.stdout {
		t.Fatalf("repeated pull changed output:\nfirst:\n%s\nsecond:\n%s", pull.stdout, repeat.stdout)
	}

	// 3. Run a detached jail.
	run := runQuickstartCLI(
		ctx,
		t,
		cli,
		configPath,
		"run",
		"-d",
		"--name",
		"demo",
		"freebsd:14.5-RELEASE",
		"/bin/sh",
		"-c",
		"sleep 300",
	)
	requireQuickstartExit(t, run, "run")
	id := strings.TrimSpace(run.stdout)
	if !quickstartJailID.MatchString(id) {
		t.Fatalf("run printed %q, want a 10-character lowercase hexadecimal id", id)
	}
	manager := jail.New(h.host)
	waitForJail(ctx, t, manager, "demo")
	clone := datasetRoot + "/jails/" + id
	if exists, err := datasets.Exists(ctx, clone); err != nil || !exists {
		t.Fatalf("run did not create clone %s (exists=%v, err=%v)", clone, exists, err)
	}
	ps := runQuickstartCLI(ctx, t, cli, configPath, "ps")
	requireQuickstartExit(t, ps, "ps")
	requireQuickstartOutput(t, ps.stdout, id, "demo", "freebsd:14.5-RELEASE", jailAddress, "running")
	jailIfconfig := runQuickstartCLI(ctx, t, cli, configPath, "exec", "demo", "/sbin/ifconfig")
	requireQuickstartExit(t, jailIfconfig, "exec ifconfig")
	requireQuickstartOutput(t, jailIfconfig.stdout, jailAddress)

	// 4. Run a command in the jail.
	execResult := runQuickstartCLI(ctx, t, cli, configPath, "exec", "demo", "/bin/sh", "-c", "exit 7")
	if execResult.exit != 7 {
		t.Fatalf("exec exit = %d, want 7\nstdout:\n%s\nstderr:\n%s", execResult.exit, execResult.stdout, execResult.stderr)
	}

	// 4b. Run a short-lived entry-point process and read its exit status.
	oneshot := runQuickstartCLI(
		ctx,
		t,
		cli,
		configPath,
		"run",
		"-d",
		"--name",
		"oneshot",
		"freebsd:14.5-RELEASE",
		"/bin/sh",
		"-c",
		"exit 3",
	)
	requireQuickstartExit(t, oneshot, "short-lived run")
	psOneshot := waitForExited(ctx, t, cli, configPath, "oneshot", "exited (3)")
	requireQuickstartOutput(t, psOneshot, "oneshot", "exited (3)")
	removeOneshot := runQuickstartCLI(ctx, t, cli, configPath, "rm", "oneshot")
	requireQuickstartExit(t, removeOneshot, "rm after a short-lived run")

	// 4c. Interactive stdio and exit codes.
	interactive := runQuickstartCLIInput(ctx, t, cli, configPath, strings.NewReader("hello\n"),
		"run", "-i", "--name", "interactive", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "read line; echo $line; exit 5")
	if interactive.exit != 5 {
		t.Fatalf(
			"interactive run exit = %d, want 5\nstdout:\n%s\nstderr:\n%s",
			interactive.exit,
			interactive.stdout,
			interactive.stderr,
		)
	}
	requireQuickstartOutput(t, interactive.stdout, "hello")
	removeInteractive := runQuickstartCLI(ctx, t, cli, configPath, "rm", "interactive")
	requireQuickstartExit(t, removeInteractive, "rm after an interactive run")

	execInteractive := runQuickstartCLIInput(ctx, t, cli, configPath, strings.NewReader("world\n"),
		"exec", "-i", "demo", "/bin/sh", "-c", "read line; echo $line; exit 6")
	if execInteractive.exit != 6 {
		t.Fatalf(
			"interactive exec exit = %d, want 6\nstdout:\n%s\nstderr:\n%s",
			execInteractive.exit,
			execInteractive.stdout,
			execInteractive.stderr,
		)
	}
	requireQuickstartOutput(t, execInteractive.stdout, "world")

	execTTY := runQuickstartCLI(ctx, t, cli, configPath, "exec", "-t", "demo", "/bin/true")
	if execTTY.exit == 0 {
		t.Fatal("exec -t succeeded without a terminal")
	}
	requireQuickstartOutput(t, execTTY.stderr, "requires a terminal")

	// 4d. Run-control boots /etc/rc and shuts services down with /etc/rc.shutdown.
	rc := runQuickstartCLI(
		ctx,
		t,
		cli,
		configPath,
		"run",
		"-d",
		"--name",
		"rc",
		"--runtime",
		"rc",
		"freebsd:14.5-RELEASE",
	)
	requireQuickstartExit(t, rc, "run-control run")
	rcID := strings.TrimSpace(rc.stdout)
	if !quickstartJailID.MatchString(rcID) {
		t.Fatalf("run-control run printed %q, want a jail id", rcID)
	}
	waitForJail(ctx, t, manager, "rc")
	for _, command := range [][]string{
		{"/usr/sbin/sysrc", "-f", "/etc/rc.conf", "cron_enable=YES"},
		{"/usr/sbin/service", "cron", "status"},
	} {
		result := runQuickstartCLI(ctx, t, cli, configPath, append([]string{"exec", "rc"}, command...)...)
		requireQuickstartExit(t, result, "exec "+command[0])
	}
	rcProcesses := runHostCommand(ctx, t, h, "/usr/sbin/jexec", "rc", "/bin/ps", "-ax")
	requireQuickstartOutput(t, rcProcesses, "cron")
	psRC := runQuickstartCLI(ctx, t, cli, configPath, "ps")
	requireQuickstartExit(t, psRC, "ps after run-control run")
	requireQuickstartOutput(t, psRC.stdout, "rc", "running")
	stopRC := runQuickstartCLI(ctx, t, cli, configPath, "stop", "rc")
	requireQuickstartExit(t, stopRC, "run-control stop")
	removeRC := runQuickstartCLI(ctx, t, cli, configPath, "rm", "rc")
	requireQuickstartExit(t, removeRC, "run-control rm")

	// 5. Publish a port and verify the service is reachable from the host.
	mainRulesBefore := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sr")
	mainNatBefore := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sn")
	hostPort := 20000 + os.Getpid()%20000
	web := runQuickstartCLI(
		ctx,
		t,
		cli,
		configPath,
		"run",
		"-d",
		"--name",
		"web",
		"-p",
		fmt.Sprintf("%d:80", hostPort),
		"freebsd:14.5-RELEASE",
		"/bin/sh",
		"-c",
		"while true; do printf 'HTTP/1.1 200 OK\\r\\nContent-Length: 2\\r\\n"+
			"Connection: close\\r\\n\\r\\nok' | /usr/bin/nc -4 -l 80; done",
	)
	requireQuickstartExit(t, web, "run with -p")
	webID := strings.TrimSpace(web.stdout)
	if !quickstartJailID.MatchString(webID) {
		t.Fatalf("run with -p printed %q, want a jail id", webID)
	}

	webJails, err := state.New(dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails state: %v", err)
	}
	webAddress := ""
	for _, record := range webJails.Jails {
		if record.ID == webID {
			webAddress = record.Address
			t.Logf("web record ports: %+v", record.Ports)
		}
	}
	if webAddress == "" {
		t.Fatalf("web jail %s has no recorded address", webID)
	}
	if portsFile, err := state.New(dataDir).LoadPorts(ctx); err == nil {
		t.Logf("port allocations: %+v", portsFile.Ports)
	}
	waitForPublishedPort(ctx, t, h, hostPort, "web", webID, webAddress)

	psWeb := runQuickstartCLI(ctx, t, cli, configPath, "ps")
	requireQuickstartExit(t, psWeb, "ps with a published port")
	requireQuickstartOutput(t, psWeb.stdout, "web", fmt.Sprintf("%d->80/tcp", hostPort))

	webRules := runHostCommand(ctx, t, h, "/sbin/pfctl", "-a", "harry/"+webID, "-sn")
	requireQuickstartOutput(t, webRules,
		webAddress,
		fmt.Sprintf("%d", hostPort),
		"port 80",
	)
	mainNatAfter := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sn")
	mainRulesAfter := runHostCommand(ctx, t, h, "/sbin/pfctl", "-sr")
	if mainRulesBefore != mainRulesAfter {
		t.Fatalf("publishing changed the main ruleset:\nbefore:\n%s\nafter:\n%s", mainRulesBefore, mainRulesAfter)
	}
	if mainNatBefore != mainNatAfter {
		t.Fatalf("publishing changed the main NAT ruleset:\nbefore:\n%s\nafter:\n%s", mainNatBefore, mainNatAfter)
	}

	stopWeb := runQuickstartCLI(ctx, t, cli, configPath, "stop", "web")
	requireQuickstartExit(t, stopWeb, "stop web")
	assertPublishedPortClosed(ctx, t, h, hostPort)
	if rules := runHostCommand(ctx, t, h, "/sbin/pfctl", "-a", "harry/"+webID, "-sn"); strings.TrimSpace(rules) != "" {
		t.Fatalf("stopped jail anchor still has NAT rules:\n%s", rules)
	}
	if rules := runHostCommand(ctx, t, h, "/sbin/pfctl", "-a", "harry/"+webID, "-sr"); strings.TrimSpace(rules) != "" {
		t.Fatalf("stopped jail anchor still has filter rules:\n%s", rules)
	}

	removeWeb := runQuickstartCLI(ctx, t, cli, configPath, "rm", "web")
	requireQuickstartExit(t, removeWeb, "rm web")

	// 6. Stop, remove and clean up. rm must refuse a running jail first.
	rmRunning := runQuickstartCLI(ctx, t, cli, configPath, "rm", "demo")
	if rmRunning.exit == 0 {
		t.Fatal("rm removed a running jail")
	}
	requireQuickstartOutput(t, rmRunning.stderr, "stop it first")

	stop := runQuickstartCLI(ctx, t, cli, configPath, "stop", "demo")
	requireQuickstartExit(t, stop, "stop")

	execStopped := runQuickstartCLI(ctx, t, cli, configPath, "exec", "demo", "/bin/sh", "-c", "true")
	if execStopped.exit == 0 {
		t.Fatal("exec succeeded on a stopped jail")
	}
	requireQuickstartOutput(t, execStopped.stderr, "jail is not running")

	psAll := runQuickstartCLI(ctx, t, cli, configPath, "ps", "-a")
	requireQuickstartExit(t, psAll, "ps -a")
	requireQuickstartOutput(t, psAll.stdout, "demo", "stopped")

	remove := runQuickstartCLI(ctx, t, cli, configPath, "rm", "demo")
	requireQuickstartExit(t, remove, "rm")

	if runtimes, err := manager.List(ctx); err != nil {
		t.Fatalf("listing jails after rm: %v", err)
	} else {
		for _, runtime := range runtimes {
			if runtime.Name == "demo" {
				t.Fatal("jail demo still exists after rm")
			}
		}
	}
	if exists, err := datasets.Exists(ctx, clone); err != nil || exists {
		t.Fatalf("clone %s still exists after rm (exists=%v, err=%v)", clone, exists, err)
	}
	ifconfig = runHostCommand(ctx, t, h, "/sbin/ifconfig", interfaceName)
	if strings.Contains(ifconfig, jailAddress) {
		t.Fatalf("jail address %s still exists after rm:\n%s", jailAddress, ifconfig)
	}
	requireQuickstartOutput(t, ifconfig, gateway)

	jailsFile, err := state.New(dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails state: %v", err)
	}
	if len(jailsFile.Jails) != 0 {
		t.Fatalf("jails state still has records: %+v", jailsFile.Jails)
	}
	portsFile, err := state.New(dataDir).LoadPorts(ctx)
	if err != nil {
		t.Fatalf("loading ports state: %v", err)
	}
	if len(portsFile.Addresses) != 0 || len(portsFile.Ports) != 0 {
		t.Fatalf("allocations still exist after rm: %+v", portsFile)
	}
	rules, err := h.host.Run(ctx, "/sbin/pfctl", "-a", "harry/"+id, "-sr")
	if err != nil {
		t.Fatalf("reading the jail sub-anchor: %v", err)
	}
	if strings.TrimSpace(string(rules.Stdout)) != "" {
		t.Fatalf("jail sub-anchor still has rules:\n%s", rules.Stdout)
	}

	rmAgain := runQuickstartCLI(ctx, t, cli, configPath, "rm", "demo")
	if rmAgain.exit == 0 {
		t.Fatal("second rm succeeded")
	}
	requireQuickstartOutput(t, rmAgain.stderr, "jail not found")

	// 7. Remove the image.
	rmi := runQuickstartCLI(ctx, t, cli, configPath, "rmi", "freebsd:14.5-RELEASE")
	requireQuickstartExit(t, rmi, "rmi")
	if exists, err := datasets.Exists(ctx, imageDataset); err != nil || exists {
		t.Fatalf("image dataset %s still exists after rmi (exists=%v, err=%v)", imageDataset, exists, err)
	}
	imagesAfter := runQuickstartCLI(ctx, t, cli, configPath, "images")
	requireQuickstartExit(t, imagesAfter, "images after rmi")
	if strings.Contains(imagesAfter.stdout, "freebsd:14.5-RELEASE") {
		t.Fatalf("images still lists the removed image:\n%s", imagesAfter.stdout)
	}
	imagesFile, err := state.New(dataDir).LoadImages(ctx)
	if err != nil {
		t.Fatalf("loading images state: %v", err)
	}
	if len(imagesFile.Images) != 0 {
		t.Fatalf("images state still has records: %+v", imagesFile.Images)
	}
}

func e2eCLIPath() (string, error) {
	path := os.Getenv("HP_E2E_CLI")
	if path == "" {
		path = "bin/harry"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(testHarness.root, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("CLI %s: %v; build it or set HP_E2E_CLI", path, err)
	}
	if info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("CLI %s is not executable", path)
	}
	return path, nil
}

func quickstartCLIPath(t *testing.T) string {
	t.Helper()
	path, err := e2eCLIPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func runQuickstartCLI(ctx context.Context, t *testing.T, cli, config string, args ...string) quickstartResult {
	t.Helper()
	return runQuickstartCLIInput(ctx, t, cli, config, nil, args...)
}

func runQuickstartCLIInput(
	ctx context.Context,
	t *testing.T,
	cli, config string,
	stdin io.Reader,
	args ...string,
) quickstartResult {
	t.Helper()
	full := append([]string{"--config", config}, args...)
	command := exec.CommandContext(ctx, cli, full...)
	command.Stdin = stdin
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := quickstartResult{stdout: stdout.String(), stderr: stderr.String()}
	if err == nil {
		return result
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.exit = exitErr.ExitCode()
		return result
	}
	t.Fatalf("running %s %v: %v", cli, full, err)
	return result
}

func requireQuickstartExit(t *testing.T, result quickstartResult, name string) {
	t.Helper()
	if result.exit != 0 {
		t.Fatalf("%s exited %d\nstdout:\n%s\nstderr:\n%s", name, result.exit, result.stdout, result.stderr)
	}
}

func requireQuickstartOutput(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
}

func runHostCommand(ctx context.Context, t *testing.T, h *harness, name string, args ...string) string {
	t.Helper()
	result, err := h.host.Run(ctx, name, args...)
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("%s %v: %s", name, args, result.Stderr)
	}
	return string(result.Stdout)
}

func writeQuickstartConfig(t *testing.T, h *harness, datasetRoot, dataDir, interfaceName, subnet string) string {
	t.Helper()
	return writeE2EConfig(t, h, datasetRoot, dataDir, interfaceName, subnet, defaultE2EMirror)
}

func writeE2EConfig(t *testing.T, h *harness, datasetRoot, dataDir, interfaceName, subnet, mirror string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(e2eConfigContents(h.pool, datasetRoot, dataDir,
		interfaceName, subnet, mirror)), 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	return path
}

func e2eConfigContents(pool, datasetRoot, dataDir, interfaceName, subnet, mirror string) string {
	return fmt.Sprintf(`paths:
  state: %s
  log: %s
zfs:
  dataset: %s
network:
  jail:
    interface: %s
    cidr: %s
  published-interface: em0
stop:
  timeout: 10s
images:
  mirror: %s
`, dataDir, filepath.Join(dataDir, "logs"), datasetRoot, interfaceName, subnet, mirror)
}

func quickstartAddresses(t *testing.T, subnet string) (string, string) {
	t.Helper()
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		t.Fatalf("parsing subnet %q: %v", subnet, err)
	}
	gateway := prefix.Masked().Addr().Next()
	return gateway.String(), gateway.Next().String()
}

func removeQuickstartJails(ctx context.Context, h *harness) {
	manager := jail.New(h.host)
	for _, name := range []string{"web", "demo", "rc", "oneshot", "interactive"} {
		_ = manager.Remove(ctx, name)
	}
}

func waitForExited(ctx context.Context, t *testing.T, cli, config, name, status string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		result := runQuickstartCLI(ctx, t, cli, config, "ps", "-a")
		if result.exit != 0 {
			t.Fatalf("ps -a exited %d\nstdout:\n%s\nstderr:\n%s", result.exit, result.stdout, result.stderr)
		}
		if strings.Contains(result.stdout, name) && strings.Contains(result.stdout, status) {
			return result.stdout
		}
		if time.Now().After(deadline) {
			t.Fatalf("jail %s did not reach %q:\n%s", name, status, result.stdout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitForPublishedPort(
	ctx context.Context,
	t *testing.T,
	h *harness,
	port int,
	jailName, jailID, jailAddress string,
) {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	deadline := time.Now().Add(5 * time.Second)
	for {
		result, err := h.host.Run(ctx, "/usr/bin/fetch", "-q", "-o", "-", url)
		if err == nil && result.ExitCode == 0 && strings.Contains(string(result.Stdout), "ok") {
			return
		}
		if time.Now().After(deadline) {
			logPublishedPortDiagnostics(ctx, t, h, jailName, jailID, jailAddress)
			t.Fatalf("published port %d was not reachable: err=%v stderr=%s", port, err, result.Stderr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func logPublishedPortDiagnostics(ctx context.Context, t *testing.T, h *harness, jailName, jailID, jailAddress string) {
	t.Helper()
	manual := "rdr pass on em0 inet proto tcp from any to any port 12345 -> " + jailAddress + " port 80\n"
	result, err := h.host.RunInput(ctx, strings.NewReader(manual), "/sbin/pfctl", "-a", "harry/manual", "-f", "-")
	t.Logf("manual pf load: err=%v exit=%d stdout=%s stderr=%s", err, result.ExitCode, result.Stdout, result.Stderr)
	commands := [][]string{
		{"/sbin/sysctl", "net.pf.filter_local"},
		{"/sbin/pfilctl", "heads"},
		{"/usr/sbin/jls", "-v"},
		{"/sbin/pfctl", "-sA"},
		{"/sbin/pfctl", "-a", "harry", "-sA"},
		{"/sbin/pfctl", "-a", "harry/" + jailID, "-sn"},
		{"/sbin/pfctl", "-a", "harry/manual", "-sn"},
		{"/sbin/pfctl", "-sn"},
		{"/sbin/pfctl", "-sr"},
		{"/sbin/ifconfig"},
		{"/usr/bin/fetch", "-q", "-o", "-", "http://" + jailAddress + ":80/"},
		{"/usr/sbin/jexec", jailName, "/bin/ps", "aux"},
		{"/usr/sbin/jexec", jailName, "/usr/bin/sockstat", "-4", "-l"},
		{"/usr/sbin/jexec", jailName, "/bin/cat", "/.harry-exit"},
	}
	for _, command := range commands {
		result, err := h.host.Run(ctx, command[0], command[1:]...)
		t.Logf("%v: err=%v exit=%d stdout=%s stderr=%s", command, err, result.ExitCode, result.Stdout, result.Stderr)
	}
}

func assertPublishedPortClosed(ctx context.Context, t *testing.T, h *harness, port int) {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	deadline := time.Now().Add(5 * time.Second)
	for {
		result, err := h.host.Run(ctx, "/usr/bin/fetch", "-q", "-o", "-", url)
		if err != nil || result.ExitCode != 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("published port %d is still reachable", port)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
