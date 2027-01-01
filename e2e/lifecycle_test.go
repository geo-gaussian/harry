//go:build freebsd

package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const (
	lifecycleSleepScript  = `while :; do sleep 1; done`
	lifecycleSignalScript = `trap 'echo QUIT > /signal-quit; exit 0' QUIT; ` +
		`trap 'echo TERM > /signal-term; exit 0' TERM; echo $$ > /ready; while :; do sleep 1; done`
	lifecycleIgnoreScript = `trap '' QUIT TERM; echo $$ > /ready; while :; do sleep 1; done`
)

type lifecyclePSRecord struct {
	id, name, image, address, ports, resources, applied, status string
}

// TestLifecycleCommandsAndResidue drives the complete Phase 3 lifecycle CLI
// surface from a created jail through prune and removal, asserting state,
// failure handling and zero residue at every transition.
func TestLifecycleCommandsAndResidue(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env, cli, built := newLifecycleEnvironment(t, ctx, h, 26)
	if built.Config.StopSignal != "SIGQUIT" {
		t.Fatalf("fixture stop signal = %q, want SIGQUIT", built.Config.StopSignal)
	}
	manager := jail.New(h.host)
	hostDir := t.TempDir()
	hostFile := filepath.Join(hostDir, "payload.txt")
	if err := os.WriteFile(hostFile, []byte("harry-lifecycle\n"), 0o640); err != nil {
		t.Fatalf("writing host payload: %v", err)
	}
	hostLink := filepath.Join(hostDir, "payload-link")
	if err := os.Symlink(hostFile, hostLink); err != nil {
		t.Fatalf("creating host symlink: %v", err)
	}

	life := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest",
		"life", "/bin/sh", "-c", lifecycleSleepScript)
	if life.State != jail.StateStopped || life.StartedAt != nil || life.StopSignal != "SIGQUIT" ||
		life.Dataset == "" || life.ConfigPath == "" {
		t.Fatalf("created jail record = %+v", life)
	}
	if exists, err := zfs.New(h.host).Exists(ctx, life.Dataset); err != nil || !exists {
		t.Fatalf("created clone %s exists=%v err=%v", life.Dataset, exists, err)
	}
	if _, err := os.Stat(life.ConfigPath); err != nil {
		t.Fatalf("created jail config %s: %v", life.ConfigPath, err)
	}
	requireLifecycleEvent(t, env, "jail.create", life.ID, state.OutcomeSuccess, map[string]any{"name": "life"})
	requirePSStatus(ctx, t, cli, env.config, life.ID, "life", "stopped")
	visible := runQuickstartCLI(ctx, t, cli, env.config, "ps")
	requireQuickstartExit(t, visible, "ps")
	if strings.Contains(visible.stdout, life.ID) {
		t.Fatalf("created jail appeared in running ps:\n%s", visible.stdout)
	}

	duplicate := runQuickstartCLI(ctx, t, cli, env.config, "create", "--name", "life",
		"phase3-lifecycle:latest", "/bin/sleep", "300")
	if duplicate.exit == 0 {
		t.Fatal("create accepted a duplicate name")
	}
	requireQuickstartOutput(t, duplicate.stderr, "already in use")
	if current := lifecycleRecord(t, ctx, env, life.ID); current.Name != "life" || current.State != jail.StateStopped {
		t.Fatalf("duplicate create changed the existing record: %+v", current)
	}

	neverRan := runQuickstartCLI(ctx, t, cli, env.config, "wait", "life")
	if neverRan.exit == 0 {
		t.Fatal("wait succeeded for a created jail with no exit code")
	}
	requireQuickstartOutput(t, neverRan.stderr, "never run")
	for _, invalid := range []struct {
		args []string
		want string
	}{
		{[]string{"pause", "life"}, "not running"},
		{[]string{"unpause", "life"}, "not paused"},
		{[]string{"attach", "life"}, "not running"},
		{[]string{"top", "life"}, "not running"},
	} {
		result := runQuickstartCLI(ctx, t, cli, env.config, invalid.args...)
		if result.exit == 0 {
			t.Fatalf("%v succeeded in the wrong state", invalid.args)
		}
		requireQuickstartOutput(t, result.stderr, invalid.want)
	}

	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", hostFile,
		"life:/payload.txt"), "cp host to stopped jail")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", "-L", "-q",
		hostLink, "life:/linked.txt"), "cp followed host link")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", "-a", hostFile,
		"life:/archive.txt"), "cp archive")
	outFile := filepath.Join(hostDir, "payload.out")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", "life:/payload.txt",
		outFile), "cp stopped jail to host")
	requireFileContent(t, outFile, "harry-lifecycle\n")
	linkedOut := filepath.Join(hostDir, "linked.out")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", "life:/linked.txt",
		linkedOut), "cp linked file to host")
	requireFileContent(t, linkedOut, "harry-lifecycle\n")
	archiveOut := filepath.Join(hostDir, "archive.out")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", "-a",
		"life:/archive.txt", archiveOut), "cp archive back")
	requireFileContent(t, archiveOut, "harry-lifecycle\n")
	requireLifecycleEvent(t, env, "jail.copy", life.ID, state.OutcomeSuccess, nil)
	traversal := runQuickstartCLI(ctx, t, cli, env.config, "cp", "life:/../escape", filepath.Join(hostDir, "escape"))
	if traversal.exit == 0 {
		t.Fatal("cp accepted a traversal jail path")
	}
	requireQuickstartOutput(t, traversal.stderr, "traversal")
	missingOut := filepath.Join(hostDir, "missing.out")
	missingCopy := runQuickstartCLI(ctx, t, cli, env.config, "cp", "life:/missing", missingOut)
	if missingCopy.exit == 0 {
		t.Fatal("cp succeeded for a missing jail source")
	}
	if _, err := os.Stat(missingOut); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed cp left destination %s (err=%v)", missingOut, err)
	}

	lifecycleStart(ctx, t, cli, env.config, env, "life")
	life = lifecycleRecord(t, ctx, env, life.ID)
	if life.State != jail.StateRunning || life.JID == 0 || life.StartedAt == nil {
		t.Fatalf("started jail record = %+v", life)
	}
	requireLifecycleEvent(t, env, "jail.start", life.ID, state.OutcomeSuccess, nil)
	jailIfconfig := runQuickstartCLI(ctx, t, cli, env.config, "exec", "life", "/sbin/ifconfig")
	requireQuickstartExit(t, jailIfconfig, "exec ifconfig")
	requireQuickstartOutput(t, jailIfconfig.stdout, life.Address)
	startRunning := runQuickstartCLI(ctx, t, cli, env.config, "start", "life")
	if startRunning.exit == 0 {
		t.Fatal("start accepted an already running jail")
	}
	requireQuickstartOutput(t, startRunning.stderr, "already running")

	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "pause", "life"), "pause")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "life", "paused")
	requireLifecycleEvent(t, env, "jail.pause", life.ID, state.OutcomeSuccess, nil)
	pausedExec := runQuickstartCLI(ctx, t, cli, env.config, "exec", "life", "/bin/true")
	if pausedExec.exit == 0 {
		t.Fatal("exec succeeded on a paused jail")
	}
	requireQuickstartOutput(t, pausedExec.stderr, "not running")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "unpause", "life"), "unpause")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "life", "running")
	requireLifecycleEvent(t, env, "jail.unpause", life.ID, state.OutcomeSuccess, nil)
	unpauseAgain := runQuickstartCLI(ctx, t, cli, env.config, "unpause", "life")
	if unpauseAgain.exit == 0 {
		t.Fatal("unpause succeeded on a running jail")
	}
	requireQuickstartOutput(t, unpauseAgain.stderr, "not paused")
	execAlive := runQuickstartCLI(ctx, t, cli, env.config, "exec", "life", "/bin/sh", "-c", "printf alive")
	requireQuickstartExit(t, execAlive, "exec after unpause")
	requireQuickstartOutput(t, execAlive.stdout, "alive")

	taken := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest", "taken", "/bin/sleep", "300")
	renameCollision := runQuickstartCLI(ctx, t, cli, env.config, "rename", "life", "taken")
	if renameCollision.exit == 0 {
		t.Fatal("rename accepted an existing name")
	}
	requireQuickstartOutput(t, renameCollision.stderr, "already in use")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "life", "running")
	renameInvalid := runQuickstartCLI(ctx, t, cli, env.config, "rename", "life", "bad name")
	if renameInvalid.exit == 0 {
		t.Fatal("rename accepted an invalid name")
	}
	requireQuickstartOutput(t, renameInvalid.stderr, "not valid")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rename", "life", "service"), "rename")
	requireLifecycleEvent(t, env, "jail.rename", life.ID, state.OutcomeSuccess,
		map[string]any{"old_name": "life", "new_name": "service"})
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	configData, err := os.ReadFile(life.ConfigPath)
	if err != nil {
		t.Fatalf("reading renamed config: %v", err)
	}
	requireQuickstartOutput(t, string(configData), "\nservice {")
	oldNameExec := runQuickstartCLI(ctx, t, cli, env.config, "exec", "life", "/bin/true")
	if oldNameExec.exit == 0 {
		t.Fatal("old jail name still resolved after rename")
	}
	requireQuickstartOutput(t, oldNameExec.stderr, "not found")
	renamedExec := runQuickstartCLI(ctx, t, cli, env.config, "exec", "service", "/bin/sh", "-c", "printf renamed")
	requireQuickstartExit(t, renamedExec, "exec renamed jail")
	requireQuickstartOutput(t, renamedExec.stdout, "renamed")

	restarted := runQuickstartCLI(ctx, t, cli, env.config, "restart", "service")
	requireQuickstartExit(t, restarted, "restart")
	requireQuickstartOutput(t, restarted.stdout, "service running")
	waitForJail(ctx, t, manager, "service")
	life = lifecycleRecord(t, ctx, env, life.ID)
	if life.State != jail.StateRunning || life.JID == 0 {
		t.Fatalf("restarted jail record = %+v", life)
	}
	requireLifecycleEvent(t, env, "jail.restart", life.ID, state.OutcomeSuccess, nil)
	afterRestart := filepath.Join(hostDir, "after-restart.txt")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp",
		"service:/payload.txt", afterRestart), "cp after restart")
	requireFileContent(t, afterRestart, "harry-lifecycle\n")
	for _, invalid := range []struct {
		args []string
		want string
	}{
		{[]string{"restart", "--signal", "BOGUS", "service"}, "signal"},
		{[]string{"restart", "--time", "0", "service"}, "positive"},
	} {
		result := runQuickstartCLI(ctx, t, cli, env.config, invalid.args...)
		if result.exit == 0 {
			t.Fatalf("%v succeeded", invalid.args)
		}
		requireQuickstartOutput(t, result.stderr, invalid.want)
		requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	}

	attached := runQuickstartCLIInput(ctx, t, cli, env.config, strings.NewReader("printf 'attached-output'; exit 0\n"),
		"attach", "--detach-keys", "ctrl-p", "service")
	requireQuickstartExit(t, attached, "attach")
	requireQuickstartOutput(t, attached.stdout, "attached-output")
	requireLifecycleEvent(t, env, "jail.attach", life.ID, state.OutcomeSuccess, map[string]any{"detach_keys": true})
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "attach",
		"--no-stdin", "--sig-proxy=false", "service"), "attach no-stdin")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")

	topResult := runQuickstartCLI(ctx, t, cli, env.config, "top", "service", "-ax", "-o", "pid,args")
	requireQuickstartExit(t, topResult, "top")
	requireQuickstartOutput(t, topResult.stdout, "PID", "sleep")
	requireLifecycleEvent(t, env, "jail.top", life.ID, state.OutcomeSuccess, map[string]any{"args": "-ax -o pid,args"})
	invalidTop := runQuickstartCLI(ctx, t, cli, env.config, "top", "service", "-Q")
	if invalidTop.exit == 0 {
		t.Fatal("top accepted an invalid ps option")
	}
	requireQuickstartOutput(t, invalidTop.stderr, "unsupported ps option")

	signalJail := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest", "signal-jail",
		"/bin/sh", "-c", `trap 'echo TERM > /killed; exit 0' TERM; echo $$ > /ready; while :; do sleep 1; done`)
	lifecycleStart(ctx, t, cli, env.config, env, "signal-jail")
	waitForLifecycleReady(ctx, t, env, signalJail, "")
	invalidKill := runQuickstartCLI(ctx, t, cli, env.config, "kill", "--signal", "BOGUS", "service")
	if invalidKill.exit == 0 {
		t.Fatal("kill accepted an invalid signal")
	}
	requireQuickstartOutput(t, invalidKill.stderr, "signal")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "kill", "--signal", "TERM", "signal-jail"), "kill")
	waitForLifecycleStatus(ctx, t, cli, env.config, signalJail.ID, "signal-jail", "stopped")
	requireLifecycleEvent(t, env, "jail.kill", signalJail.ID, state.OutcomeSuccess, map[string]any{"signal": "SIGTERM"})
	marker := filepath.Join(hostDir, "killed")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp",
		"signal-jail:/killed", marker), "cp kill marker")
	requireFileContent(t, marker, "TERM\n")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "signal-jail"), "rm killed jail")
	requireJailRemoved(t, ctx, env, signalJail)

	exitA := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest",
		"exit-a", "/bin/sh", "-c", "sleep 1; exit 7")
	exitB := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest",
		"exit-b", "/bin/sh", "-c", "sleep 1; exit 3")
	startBoth := runQuickstartCLI(ctx, t, cli, env.config, "start", "exit-a", "exit-b")
	requireQuickstartExit(t, startBoth, "start exit jails")
	requireQuickstartOutput(t, startBoth.stdout, "exit-a running", "exit-b running")
	waited := runQuickstartCLI(ctx, t, cli, env.config, "wait", "exit-b", "exit-a")
	requireQuickstartExit(t, waited, "wait")
	if waited.stdout != "3\n7\n" {
		t.Fatalf("wait output = %q, want %q", waited.stdout, "3\n7\n")
	}
	requireLifecycleEvent(t, env, "jail.wait", exitA.ID, state.OutcomeSuccess, nil)
	waitAgain := runQuickstartCLI(ctx, t, cli, env.config, "wait", "exit-a")
	requireQuickstartExit(t, waitAgain, "wait exited jail")
	if waitAgain.stdout != "7\n" {
		t.Fatalf("repeated wait output = %q, want 7", waitAgain.stdout)
	}
	requirePSStatus(ctx, t, cli, env.config, exitA.ID, "exit-a", "exited (7)")
	requirePSStatus(ctx, t, cli, env.config, exitB.ID, "exit-b", "exited (3)")

	pruneStopped := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest",
		"prune-stopped", "/bin/sleep", "300")
	lifecycleStart(ctx, t, cli, env.config, env, "prune-stopped")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "prune-stopped"), "stop prune-stopped")
	requirePSStatus(ctx, t, cli, env.config, pruneStopped.ID, "prune-stopped", "stopped")
	refused := runQuickstartCLI(ctx, t, cli, env.config, "jail", "prune")
	if refused.exit == 0 {
		t.Fatal("prune succeeded without force on a non-terminal")
	}
	requireQuickstartOutput(t, refused.stderr, "force")
	requirePSStatus(ctx, t, cli, env.config, taken.ID, "taken", "stopped")
	filterPrune := runQuickstartCLI(ctx, t, cli, env.config, "jail", "prune", "--force", "--filter", "state=created")
	requireQuickstartExit(t, filterPrune, "prune created")
	requireQuickstartOutput(t, filterPrune.stdout, taken.ID, taken.Name)
	requireJailRemoved(t, ctx, env, taken)
	requireLifecycleEvent(t, env, "jail.prune", taken.ID, state.OutcomeSuccess, nil)
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	requirePSStatus(ctx, t, cli, env.config, pruneStopped.ID, "prune-stopped", "stopped")
	allPrune := runQuickstartCLI(ctx, t, cli, env.config, "jail", "prune", "--force")
	requireQuickstartExit(t, allPrune, "prune all eligible")
	requireQuickstartOutput(t, allPrune.stdout, pruneStopped.ID, pruneStopped.Name)
	requireJailRemoved(t, ctx, env, pruneStopped)
	requireLifecycleEvent(t, env, "jail.prune", pruneStopped.ID, state.OutcomeSuccess, nil)
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	requirePSStatus(ctx, t, cli, env.config, exitA.ID, "exit-a", "exited (7)")
	requirePSStatus(ctx, t, cli, env.config, exitB.ID, "exit-b", "exited (3)")

	rmRunning := runQuickstartCLI(ctx, t, cli, env.config, "rm", "service")
	if rmRunning.exit == 0 {
		t.Fatal("rm removed a running jail")
	}
	requireQuickstartOutput(t, rmRunning.stderr, "stop it first")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "running")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "service"), "stop")
	requirePSStatus(ctx, t, cli, env.config, life.ID, "service", "stopped")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "service"), "stop again")
	stoppedExec := runQuickstartCLI(ctx, t, cli, env.config, "exec", "service", "/bin/true")
	if stoppedExec.exit == 0 {
		t.Fatal("exec succeeded on a stopped jail")
	}
	requireQuickstartOutput(t, stoppedExec.stderr, "not running")
	ifconfig := runHostCommand(ctx, t, h, "/sbin/ifconfig", env.interfaceName)
	if strings.Contains(ifconfig, life.Address) {
		t.Fatalf("stopped jail address %s remains:\n%s", life.Address, ifconfig)
	}
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm",
		"service", "exit-a", "exit-b"), "rm lifecycle jails")
	for _, record := range []jail.Jail{life, exitA, exitB} {
		requireJailRemoved(t, ctx, env, record)
	}
	requireLifecycleEvent(t, env, "jail.rm", life.ID, state.OutcomeSuccess, nil)
	requireNoLifecycleResidue(t, ctx, env)
}

// TestLifecycleStopSignalsAndRestart verifies image STOPSIGNAL precedence,
// explicit overrides and timeout escalation for stop and restart, including
// observed signal markers and warning events.
func TestLifecycleStopSignalsAndRestart(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env, cli, _ := newLifecycleEnvironment(t, ctx, h, 27)
	hostDir := t.TempDir()
	createAndStart := func(name, script string) jail.Jail {
		record := lifecycleCreate(ctx, t, cli, env.config, env, "phase3-lifecycle:latest", name, "/bin/sh", "-c", script)
		if record.StopSignal != "SIGQUIT" {
			t.Fatalf("created %s stop signal = %q, want SIGQUIT", name, record.StopSignal)
		}
		lifecycleStart(ctx, t, cli, env.config, env, name)
		waitForLifecycleReady(ctx, t, env, record, "")
		return record
	}
	cpSignal := func(jailName, file, want string) {
		path := filepath.Join(hostDir, jailName+file)
		requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "cp", jailName+":"+file, path), "cp "+file)
		requireFileContent(t, path, want)
	}

	stopped := createAndStart("sig-stop", lifecycleSignalScript)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "sig-stop"), "stop default signal")
	requirePSStatus(ctx, t, cli, env.config, stopped.ID, "sig-stop", "stopped")
	requireLifecycleEvent(t, env, "jail.stop", stopped.ID, state.OutcomeSuccess,
		map[string]any{"forced": false, "signal": "SIGQUIT"})
	cpSignal("sig-stop", "/signal-quit", "QUIT\n")

	explicit := createAndStart("sig-explicit", lifecycleSignalScript)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop",
		"--signal", "TERM", "sig-explicit"), "stop explicit signal")
	requirePSStatus(ctx, t, cli, env.config, explicit.ID, "sig-explicit", "stopped")
	requireLifecycleEvent(t, env, "jail.stop", explicit.ID, state.OutcomeSuccess,
		map[string]any{"forced": false, "signal": "SIGTERM"})
	cpSignal("sig-explicit", "/signal-term", "TERM\n")

	restarted := createAndStart("sig-restart", lifecycleSignalScript)
	ready := lifecycleReadyToken(t, env, restarted)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "restart",
		"sig-restart"), "restart default signal")
	ready = waitForLifecycleReady(ctx, t, env, restarted, ready)
	restartedPS := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
	requireQuickstartExit(t, restartedPS, "ps after default restart")
	requireQuickstartOutput(t, restartedPS.stdout, "sig-restart", "running")
	cpSignal("sig-restart", "/signal-quit", "QUIT\n")
	requireLifecycleEvent(t, env, "jail.stop", restarted.ID, state.OutcomeSuccess, map[string]any{"forced": false})
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "restart",
		"--signal", "TERM", "sig-restart"), "restart explicit signal")
	ready = waitForLifecycleReady(ctx, t, env, restarted, ready)
	explicitPS := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
	requireQuickstartExit(t, explicitPS, "ps after explicit restart")
	requireQuickstartOutput(t, explicitPS.stdout, "sig-restart", "running")
	cpSignal("sig-restart", "/signal-term", "TERM\n")
	_ = ready
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "sig-restart"), "stop restarted jail")
	requirePSStatus(ctx, t, cli, env.config, stopped.ID, "sig-stop", "stopped")

	timedOut := createAndStart("sig-timeout", lifecycleIgnoreScript)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "--time", "1",
		"sig-timeout"), "stop timeout")
	requirePSStatus(ctx, t, cli, env.config, timedOut.ID, "sig-timeout", "stopped")
	requireLifecycleEvent(t, env, "jail.stop", timedOut.ID, state.OutcomeWarning,
		map[string]any{"forced": true, "signal": "SIGQUIT"})

	ignoreRestart := createAndStart("sig-ignore", lifecycleIgnoreScript)
	ready = lifecycleReadyToken(t, env, ignoreRestart)
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "restart", "--time",
		"1", "sig-ignore"), "restart timeout")
	ready = waitForLifecycleReady(ctx, t, env, ignoreRestart, ready)
	_ = ready
	requirePSStatus(ctx, t, cli, env.config, ignoreRestart.ID, "sig-ignore", "running")
	requireLifecycleEvent(t, env, "jail.stop", ignoreRestart.ID, state.OutcomeWarning, map[string]any{"forced": true})
	execAfterRestart := runQuickstartCLI(ctx, t, cli, env.config, "exec", "sig-ignore",
		"/bin/sh", "-c", "printf restarted")
	requireQuickstartExit(t, execAfterRestart, "exec after forced restart")
	requireQuickstartOutput(t, execAfterRestart.stdout, "restarted")
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "--time", "1",
		"sig-ignore"), "stop ignored jail")
	for _, record := range []jail.Jail{stopped, explicit, restarted, timedOut, ignoreRestart} {
		name := record.Name
		requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", name), "rm "+name)
		requireJailRemoved(t, ctx, env, record)
	}
	requireNoLifecycleResidue(t, ctx, env)
}

// TestLifecyclePruneFailureAndResidue proves prune continues past a busy
// ineligible dataset, reports the failure without purging its record and
// reclaims it on retry after the obstacle is removed.
func TestLifecyclePruneFailureAndResidue(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 28, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	busy := lifecycleCreate(ctx, t, cli, env.config, env, "freebsd:14.5-RELEASE", "prune-busy", "/bin/sleep", "300")
	ok := lifecycleCreate(ctx, t, cli, env.config, env, "freebsd:14.5-RELEASE", "prune-ok", "/bin/sleep", "300")
	for _, name := range []string{"prune-busy", "prune-ok"} {
		lifecycleStart(ctx, t, cli, env.config, env, name)
	}
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop",
		"prune-busy", "prune-ok"), "stop prune jails")
	requirePSStatus(ctx, t, cli, env.config, busy.ID, "prune-busy", "stopped")
	requirePSStatus(ctx, t, cli, env.config, ok.ID, "prune-ok", "stopped")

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

	failed := runQuickstartCLI(ctx, t, cli, env.config, "jail", "prune", "--force")
	if failed.exit == 0 {
		t.Fatal("prune succeeded while a stopped clone was busy")
	}
	requireQuickstartOutput(t, failed.stdout, ok.ID, ok.Name)
	requireQuickstartOutput(t, failed.stderr, "busy", busy.Name)
	requireJailRemoved(t, ctx, env, ok)
	if current := lifecycleRecord(t, ctx, env, busy.ID); current.State != jail.StateStopped {
		t.Fatalf("busy record changed after failed prune: %+v", current)
	}
	if exists, err := datasets.Exists(ctx, busy.Dataset); err != nil || !exists {
		t.Fatalf("busy clone %s should remain (exists=%v err=%v)", busy.Dataset, exists, err)
	}
	if _, err := os.Stat(busy.ConfigPath); err != nil {
		t.Fatalf("busy config should remain: %v", err)
	}

	if result, err := h.host.Run(ctx, "/sbin/umount", hold); err != nil || result.ExitCode != 0 {
		t.Fatalf("unmounting prune hold: %v: %s", err, result.Stderr)
	}
	holdMounted = false
	retry := runQuickstartCLI(ctx, t, cli, env.config, "jail", "prune", "--force")
	requireQuickstartExit(t, retry, "prune retry")
	requireQuickstartOutput(t, retry.stdout, busy.ID, busy.Name)
	requireJailRemoved(t, ctx, env, busy)
	requireNoLifecycleResidue(t, ctx, env)
}

func newLifecycleEnvironment(t *testing.T, ctx context.Context, h *harness,
	index int) (*failureEnvironment, string, jail.Image) {
	t.Helper()
	env := newFailureEnvironment(t, ctx, h, index, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	built := phase2BuildAndLoad(ctx, t, cli, env, "phase3-lifecycle:latest",
		filepath.Join(h.root, "e2e", "testdata", "lifecycle"))
	if built.Kind != jail.ImageBuilt || built.Config.StopSignal != "SIGQUIT" || built.Dataset == "" ||
		built.Snapshot == "" {
		t.Fatalf("lifecycle fixture image = %+v, want a built SIGQUIT image with dataset and snapshot", built)
	}
	return env, cli, built
}

func lifecycleCreate(ctx context.Context, t *testing.T, cli, config string,
	env *failureEnvironment, image, name string, command ...string) jail.Jail {
	t.Helper()
	args := append([]string{"create", "--name", name, image}, command...)
	result := runQuickstartCLI(ctx, t, cli, config, args...)
	requireQuickstartExit(t, result, "create "+name)
	fields := strings.Fields(result.stdout)
	if len(fields) != 2 || !quickstartJailID.MatchString(fields[0]) || fields[1] != name {
		t.Fatalf("create %s output = %q, want '<id> %s'", name, result.stdout, name)
	}
	return lifecycleRecord(t, ctx, env, fields[0])
}

func lifecycleStart(ctx context.Context, t *testing.T, cli, config string, env *failureEnvironment, ref string) {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, "start", ref)
	requireQuickstartExit(t, result, "start "+ref)
	requireQuickstartOutput(t, result.stdout, ref+" running")
	waitForJail(ctx, t, jail.New(env.h.host), ref)
}

func lifecycleRecord(t *testing.T, ctx context.Context, env *failureEnvironment, ref string) jail.Jail {
	t.Helper()
	file, err := state.New(env.dataDir).LoadJails(ctx)
	if err != nil {
		t.Fatalf("loading jails state: %v", err)
	}
	for _, record := range file.Jails {
		if record.ID == ref || record.Name == ref {
			return record
		}
	}
	t.Fatalf("jail %q is not recorded in state: %+v", ref, file.Jails)
	return jail.Jail{}
}

func readPSRecord(ctx context.Context, t *testing.T, cli, config, id string) lifecyclePSRecord {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, "ps", "-a")
	requireQuickstartExit(t, result, "ps -a")
	for _, line := range strings.Split(result.stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[0] != id {
			continue
		}
		status := fields[5]
		next := 6
		if strings.HasPrefix(fields[next], "(") {
			status += " " + fields[next]
			next++
		}
		if len(fields) < next+2 {
			continue
		}
		return lifecyclePSRecord{
			id: fields[0], name: fields[1], image: fields[2], address: fields[3], ports: fields[4],
			status: status, resources: fields[next], applied: fields[next+1],
		}
	}
	t.Fatalf("ps -a has no row for jail %s:\n%s", id, result.stdout)
	return lifecyclePSRecord{}
}

func requirePSStatus(ctx context.Context, t *testing.T, cli, config, id, name, status string) {
	t.Helper()
	row := readPSRecord(ctx, t, cli, config, id)
	if row.name != name || row.status != status {
		t.Fatalf("ps %s = %+v, want name %q status %q", id, row, name, status)
	}
}

func lifecycleReadyToken(t *testing.T, env *failureEnvironment, record jail.Jail) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mountpoint, err := zfs.New(env.h.host).GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading mountpoint for %s: %v", record.Name, err)
	}
	data, err := os.ReadFile(filepath.Join(mountpoint, "ready"))
	if err != nil {
		t.Fatalf("reading readiness marker for %s: %v", record.Name, err)
	}
	return strings.TrimSpace(string(data))
}

func waitForLifecycleReady(ctx context.Context, t *testing.T, env *failureEnvironment,
	record jail.Jail, previous string) string {
	t.Helper()
	mountpoint, err := zfs.New(env.h.host).GetProperty(ctx, record.Dataset, "mountpoint")
	if err != nil {
		t.Fatalf("reading mountpoint for %s: %v", record.Name, err)
	}
	path := filepath.Join(mountpoint, "ready")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil {
			token := strings.TrimSpace(string(data))
			if token != "" && token != previous {
				return token
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("jail %s did not become ready after %q", record.Name, previous)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitForLifecycleStatus(ctx context.Context, t *testing.T, cli, config, id, name, status string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		row := readPSRecord(ctx, t, cli, config, id)
		if row.name == name && row.status == status {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("jail %s did not reach %q: %+v", name, status, row)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func requireFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if string(data) != want {
		t.Fatalf("%s content = %q, want %q", path, data, want)
	}
}

func requireLifecycleEvent(t *testing.T, env *failureEnvironment, action, subject, outcome string,
	detail map[string]any) {
	t.Helper()
	for _, event := range loadFailureEvents(t, env.dataDir) {
		if event.Action != action || (subject != "" && event.Subject != subject) || event.Outcome != outcome {
			continue
		}
		matched := true
		for key, want := range detail {
			if got := event.Detail[key]; got != want {
				matched = false
				break
			}
		}
		if matched {
			return
		}
	}
	related := make([]string, 0)
	for _, event := range loadFailureEvents(t, env.dataDir) {
		if event.Action == action && (subject == "" || event.Subject == subject) {
			related = append(related, fmt.Sprintf("%s/%s/%v", event.Action, event.Outcome, event.Detail))
		}
	}
	t.Fatalf("no event action=%q subject=%q outcome=%q detail=%v; related=%v", action, subject, outcome, detail, related)
}

func requireJailRemoved(t *testing.T, ctx context.Context, env *failureEnvironment, record jail.Jail) {
	t.Helper()
	if file, err := state.New(env.dataDir).LoadJails(ctx); err != nil {
		t.Fatalf("loading jails after removal: %v", err)
	} else {
		for _, current := range file.Jails {
			if current.ID == record.ID {
				t.Fatalf("jail record %s remains after removal", record.ID)
			}
		}
	}
	if exists, err := zfs.New(env.h.host).Exists(ctx, record.Dataset); err != nil || exists {
		t.Fatalf("clone %s remains (exists=%v err=%v)", record.Dataset, exists, err)
	}
	if record.ConfigPath != "" {
		if _, err := os.Stat(record.ConfigPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("jail config %s remains (err=%v)", record.ConfigPath, err)
		}
	}
	ifconfig := runHostCommand(ctx, t, env.h, "/sbin/ifconfig", env.interfaceName)
	if strings.Contains(ifconfig, record.Address) {
		t.Fatalf("jail address %s remains:\n%s", record.Address, ifconfig)
	}
	result, err := env.h.host.Run(ctx, "/sbin/pfctl", "-a", "harry/"+record.ID, "-sr")
	if err != nil {
		t.Fatalf("reading removed jail anchor: %v", err)
	}
	if strings.TrimSpace(string(result.Stdout)) != "" {
		t.Fatalf("jail anchor for %s remains:\n%s", record.ID, result.Stdout)
	}
	ports, err := state.New(env.dataDir).LoadPorts(ctx)
	if err != nil {
		t.Fatalf("loading allocations after removal: %v", err)
	}
	for _, allocation := range ports.Addresses {
		if allocation.JailID == record.ID {
			t.Fatalf("address allocation for %s remains: %+v", record.ID, allocation)
		}
	}
	for _, allocation := range ports.Ports {
		if allocation.JailID == record.ID {
			t.Fatalf("port allocation for %s remains: %+v", record.ID, allocation)
		}
	}
}

func requireNoLifecycleResidue(t *testing.T, ctx context.Context, env *failureEnvironment) {
	t.Helper()
	env.assertNoJail(t, ctx, "")
	env.assertNoClone(t, ctx)
	env.assertNoConfig(t)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	env.assertNoJailAnchor(t, ctx, "")
	if file, err := state.New(env.dataDir).LoadJails(ctx); err != nil {
		t.Fatalf("loading jails after cleanup: %v", err)
	} else if len(file.Jails) != 0 {
		t.Fatalf("jail records remain after cleanup: %+v", file.Jails)
	}
	env.h.requireOnlyGatewayAddress(ctx, t, env.interfaceName, env.gateway)
}
