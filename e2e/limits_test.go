//go:build freebsd

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func limitsRCTLEnabled(ctx context.Context, h *harness) bool {
	result, err := h.host.Run(ctx, "/sbin/sysctl", "-n", "kern.racct.enable")
	return err == nil && result.ExitCode == 0 && strings.TrimSpace(string(result.Stdout)) == "1"
}

func limitsRCTLRules(ctx context.Context, t *testing.T, h *harness) string {
	t.Helper()
	result, err := h.host.Run(ctx, "/usr/bin/rctl")
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("rctl: err=%v exit=%d stderr=%s", err, result.ExitCode, result.Stderr)
	}
	return string(result.Stdout)
}

func limitsCPUSetMask(ctx context.Context, t *testing.T, h *harness, name string) string {
	t.Helper()
	result, err := h.host.Run(ctx, "/usr/bin/cpuset", "-g", "-j", name)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("cpuset -g -j %s: err=%v exit=%d stderr=%s", name, err, result.ExitCode, result.Stderr)
	}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		if _, after, ok := strings.Cut(line, "mask:"); ok {
			return strings.TrimSpace(after)
		}
	}
	t.Fatalf("cpuset -g -j %s printed no mask: %q", name, result.Stdout)
	return ""
}

func limitsRequireResources(t *testing.T, label string, raw any, want map[string]any) {
	t.Helper()
	got := formatMap(t, raw)
	if len(got) != len(want) {
		t.Fatalf("%s = %+v, want %+v", label, got, want)
	}
	for key, value := range want {
		if fmt.Sprint(got[key]) != fmt.Sprint(value) {
			t.Fatalf("%s[%s] = %v, want %v (all: %+v)", label, key, got[key], value, got)
		}
	}
}

func limitsJailRecord(ctx context.Context, t *testing.T, cli, config, name string) map[string]any {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, "jail", "inspect", "--format", "json", name)
	requireQuickstartExit(t, result, "jail inspect "+name)
	records := decodeFormatJSON[[]map[string]any](t, result.stdout)
	if len(records) != 1 || records[0]["name"] != name {
		t.Fatalf("jail inspect %s = %s", name, result.stdout)
	}
	return records[0]
}

func limitsPSRecord(ctx context.Context, t *testing.T, cli, config, name string) map[string]any {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, "ps", "-a", "--format", "json")
	requireQuickstartExit(t, result, "ps -a JSON")
	records := decodeFormatJSON[[]map[string]any](t, result.stdout)
	return formatFindName(t, records, "name", name)
}

func limitsTableRow(t *testing.T, output, id string) []string {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 8 && fields[0] == id {
			return fields
		}
	}
	t.Fatalf("ps table has no 8-column row for %s:\n%s", id, output)
	return nil
}

func limitsRequireNoRule(t *testing.T, rules, rule string) {
	t.Helper()
	if strings.Contains(rules, rule) {
		t.Fatalf("host still has rule %q:\n%s", rule, rules)
	}
}

// TestResourceLimitsInspectUpdateAndCleanup verifies requested and applied
// limit reporting, host observation, running-jail update and rollback,
// invalid update preservation, stopped applied-state clearing, controller
// failure rollback and removal cleanup on a real FreeBSD guest.
func TestResourceLimitsInspectUpdateAndCleanup(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 33, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	rctlEnabled := limitsRCTLEnabled(ctx, h)

	stopped := runQuickstartCLI(ctx, t, cli, env.config, "create", "--name", "limits-stopped",
		"--cpuset-cpus", "0", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, stopped, "create limits-stopped")
	stoppedFields := strings.Fields(stopped.stdout)
	if len(stoppedFields) != 2 || !quickstartJailID.MatchString(stoppedFields[0]) {
		t.Fatalf("create limits-stopped output = %q", stopped.stdout)
	}
	stoppedID := stoppedFields[0]
	stoppedRecord := lifecycleRecord(t, ctx, env, stoppedID)
	if stoppedRecord.Resources != (jail.ResourceConfig{CPUSetCPUs: "0"}) ||
		stoppedRecord.AppliedResources != (jail.ResourceConfig{}) {
		t.Fatalf("created limit resources=%+v applied=%+v", stoppedRecord.Resources, stoppedRecord.AppliedResources)
	}
	stoppedInspect := limitsJailRecord(ctx, t, cli, env.config, "limits-stopped")
	limitsRequireResources(t, "stopped resources", stoppedInspect["resources"], map[string]any{"cpuset_cpus": "0"})
	limitsRequireResources(t, "stopped applied", stoppedInspect["applied_resources"], map[string]any{})
	stoppedPS := limitsPSRecord(ctx, t, cli, env.config, "limits-stopped")
	limitsRequireResources(t, "stopped ps resources", stoppedPS["resources"], map[string]any{"cpuset_cpus": "0"})
	limitsRequireResources(t, "stopped ps applied", stoppedPS["applied_resources"], map[string]any{})
	stoppedTable := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a")
	requireQuickstartExit(t, stoppedTable, "ps -a table")
	stoppedRow := limitsTableRow(t, stoppedTable.stdout, stoppedID)
	if stoppedRow[6] != "cpuset_cpus=0" || stoppedRow[7] != "-" {
		t.Fatalf("stopped ps row = %v", stoppedRow)
	}

	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "start", "limits-stopped"), "start limits-stopped")
	waitForJail(ctx, t, jail.New(h.host), "limits-stopped")
	stoppedRecord = lifecycleRecord(t, ctx, env, stoppedID)
	if stoppedRecord.AppliedResources != (jail.ResourceConfig{CPUSetCPUs: "0"}) {
		t.Fatalf("started applied resources = %+v", stoppedRecord.AppliedResources)
	}
	if mask := limitsCPUSetMask(ctx, t, h, "limits-stopped"); mask != "0" {
		t.Fatalf("limits-stopped cpuset mask = %q, want 0", mask)
	}
	startedInspect := limitsJailRecord(ctx, t, cli, env.config, "limits-stopped")
	limitsRequireResources(t, "started applied", startedInspect["applied_resources"], map[string]any{"cpuset_cpus": "0"})
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "limits-stopped"), "stop limits-stopped")
	stoppedRecord = lifecycleRecord(t, ctx, env, stoppedID)
	if stoppedRecord.AppliedResources != (jail.ResourceConfig{}) {
		t.Fatalf("stopped applied resources = %+v", stoppedRecord.AppliedResources)
	}
	stoppedAgain := limitsJailRecord(ctx, t, cli, env.config, "limits-stopped")
	limitsRequireResources(
		t,
		"stopped resources preserved",
		stoppedAgain["resources"],
		map[string]any{"cpuset_cpus": "0"},
	)
	limitsRequireResources(t, "stopped applied cleared", stoppedAgain["applied_resources"], map[string]any{})
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "limits-stopped"), "rm limits-stopped")
	requireJailRemoved(t, ctx, env, stoppedRecord)
	requireTestNoJail(t, ctx, env, "limits-stopped")

	failedRun := runQuickstartCLI(ctx, t, cli, env.config, "run", "-d", "--name", "limits-run-fail",
		"--cpuset-cpus", "1000", "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	if failedRun.exit == 0 || !strings.Contains(failedRun.stderr, "cpuset_cpus") ||
		!strings.Contains(failedRun.stderr, "limits-run-fail") {
		t.Fatalf("failed run exit=%d stderr=%q", failedRun.exit, failedRun.stderr)
	}
	requireTestNoJail(t, ctx, env, "limits-run-fail")
	env.assertNoJail(t, ctx, "limits-run-fail")
	env.assertNoClone(t, ctx)
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	if events := loadFailureEvents(t, env.dataDir); !limitsHasApplyFailure(events) {
		t.Fatalf("failed run recorded no jail.limit apply failure: %+v", events)
	}

	runArgs := []string{"run", "-d", "--name", "limits-jail", "--cpuset-cpus", "all"}
	if rctlEnabled {
		runArgs = append(runArgs, "--cpus", "1", "--memory", "512m", "--memory-swap", "1g", "--pids-limit", "64")
	}
	runArgs = append(runArgs, "freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	running := runQuickstartCLI(ctx, t, cli, env.config, runArgs...)
	requireQuickstartExit(t, running, "run limits-jail")
	id := strings.TrimSpace(running.stdout)
	waitForJail(ctx, t, jail.New(h.host), "limits-jail")
	record := lifecycleRecord(t, ctx, env, id)
	wantResources := map[string]any{"cpuset_cpus": "all"}
	wantConfig := jail.ResourceConfig{CPUSetCPUs: "all"}
	if rctlEnabled {
		wantResources["cpus"], wantResources["memory"], wantResources["memory_swap"], wantResources["pids_limit"] =
			"1", "512m", "1g", float64(64)
		wantConfig = jail.ResourceConfig{CPUs: "1", CPUSetCPUs: "all", Memory: "512m", MemorySwap: "1g", PidsLimit: 64}
	}
	if record.Resources != wantConfig || record.AppliedResources != wantConfig {
		t.Fatalf("run resources=%+v applied=%+v want=%+v", record.Resources, record.AppliedResources, wantConfig)
	}
	inspectRecord := limitsJailRecord(ctx, t, cli, env.config, "limits-jail")
	limitsRequireResources(t, "run resources", inspectRecord["resources"], wantResources)
	limitsRequireResources(t, "run applied", inspectRecord["applied_resources"], wantResources)
	psRecord := limitsPSRecord(ctx, t, cli, env.config, "limits-jail")
	limitsRequireResources(t, "ps resources", psRecord["resources"], wantResources)
	limitsRequireResources(t, "ps applied", psRecord["applied_resources"], wantResources)
	runningTable := runQuickstartCLI(ctx, t, cli, env.config, "ps")
	requireQuickstartExit(t, runningTable, "ps table")
	runningRow := limitsTableRow(t, runningTable.stdout, id)
	if !strings.Contains(runningRow[6], "cpuset_cpus=all") || runningRow[7] != runningRow[6] {
		t.Fatalf("running ps row = %v", runningRow)
	}
	if rctlEnabled {
		rules := limitsRCTLRules(ctx, t, h)
		for _, rule := range []string{
			"jail:limits-jail:pcpu:deny=100",
			"jail:limits-jail:memoryuse:deny=536870912",
			"jail:limits-jail:swapuse:deny=536870912",
			"jail:limits-jail:maxproc:deny=64",
		} {
			if !strings.Contains(rules, rule) {
				t.Fatalf("rctl rules missing %q:\n%s", rule, rules)
			}
		}
	}

	updated := runQuickstartCLI(ctx, t, cli, env.config, "update", "--cpuset-cpus", "0", "limits-jail")
	requireQuickstartExit(t, updated, "update cpuset")
	requireQuickstartOutput(t, updated.stdout, "limits-jail running")
	if mask := limitsCPUSetMask(ctx, t, h, "limits-jail"); mask != "0" {
		t.Fatalf("updated cpuset mask = %q, want 0", mask)
	}
	wantResources["cpuset_cpus"] = "0"
	record = lifecycleRecord(t, ctx, env, id)
	if record.Resources.CPUSetCPUs != "0" || record.AppliedResources.CPUSetCPUs != "0" {
		t.Fatalf("updated cpuset record resources=%+v applied=%+v", record.Resources, record.AppliedResources)
	}

	invalid := runQuickstartCLI(ctx, t, cli, env.config, "update", "--cpus", "0", "limits-jail")
	if invalid.exit == 0 || !strings.Contains(invalid.stderr, "cpus") {
		t.Fatalf("invalid update exit=%d stderr=%q", invalid.exit, invalid.stderr)
	}
	unchanged := lifecycleRecord(t, ctx, env, id)
	if unchanged.Resources != record.Resources || unchanged.AppliedResources != record.AppliedResources {
		t.Fatalf("invalid update changed state: %+v -> %+v", record, unchanged)
	}
	if mask := limitsCPUSetMask(ctx, t, h, "limits-jail"); mask != "0" {
		t.Fatalf("invalid update changed cpuset mask = %q", mask)
	}

	controllerFailure := runQuickstartCLI(ctx, t, cli, env.config, "update",
		"--cpus", "2", "--cpuset-cpus", "1000-1001", "limits-jail")
	if controllerFailure.exit == 0 || !strings.Contains(controllerFailure.stderr, "limits-jail") {
		t.Fatalf("controller failure update exit=%d stderr=%q", controllerFailure.exit, controllerFailure.stderr)
	}
	if rctlEnabled && !strings.Contains(controllerFailure.stderr, "cpuset_cpus") {
		t.Fatalf("controller failure stderr = %q, want cpuset_cpus failure", controllerFailure.stderr)
	}
	if !rctlEnabled && !strings.Contains(controllerFailure.stderr, "unsupported") {
		t.Fatalf("disabled rctl failure stderr = %q, want unsupported", controllerFailure.stderr)
	}
	afterFailure := lifecycleRecord(t, ctx, env, id)
	if afterFailure.Resources != record.Resources || afterFailure.AppliedResources != record.AppliedResources {
		t.Fatalf("controller failure changed state: %+v -> %+v", record, afterFailure)
	}
	if mask := limitsCPUSetMask(ctx, t, h, "limits-jail"); mask != "0" {
		t.Fatalf("controller failure changed cpuset mask = %q", mask)
	}
	if rctlEnabled {
		rules := limitsRCTLRules(ctx, t, h)
		if !strings.Contains(rules, "jail:limits-jail:pcpu:deny=100") {
			t.Fatalf("controller failure did not restore previous cpu rule:\n%s", rules)
		}
		limitsRequireNoRule(t, rules, "jail:limits-jail:pcpu:deny=200")
	}
	failureEvents := loadFailureEvents(t, env.dataDir)
	if !limitsHasEvent(failureEvents, "jail.update", id, "failure") {
		t.Fatalf("controller failure recorded no jail.update failure event: %+v", failureEvents)
	}

	if rctlEnabled {
		memoryUpdate := runQuickstartCLI(ctx, t, cli, env.config, "update",
			"--memory", "768m", "--pids-limit", "48", "limits-jail")
		requireQuickstartExit(t, memoryUpdate, "update memory and pids")
		wantResources["memory"], wantResources["pids_limit"] = "768m", float64(48)
		record = lifecycleRecord(t, ctx, env, id)
		if record.Resources.Memory != "768m" || record.Resources.PidsLimit != 48 ||
			record.AppliedResources.Memory != "768m" || record.AppliedResources.PidsLimit != 48 {
			t.Fatalf("memory update resources=%+v applied=%+v", record.Resources, record.AppliedResources)
		}
		rules := limitsRCTLRules(ctx, t, h)
		for _, rule := range []string{
			"jail:limits-jail:memoryuse:deny=805306368",
			"jail:limits-jail:swapuse:deny=268435456",
			"jail:limits-jail:maxproc:deny=48",
		} {
			if !strings.Contains(rules, rule) {
				t.Fatalf("updated rctl rules missing %q:\n%s", rule, rules)
			}
		}
		for _, old := range []string{
			"jail:limits-jail:memoryuse:deny=536870912",
			"jail:limits-jail:swapuse:deny=536870912",
			"jail:limits-jail:maxproc:deny=64",
		} {
			limitsRequireNoRule(t, rules, old)
		}
	} else {
		unsupported := runQuickstartCLI(ctx, t, cli, env.config, "update", "--memory", "512m", "limits-jail")
		if unsupported.exit == 0 || !strings.Contains(unsupported.stderr, "unsupported") {
			t.Fatalf("unsupported rctl update exit=%d stderr=%q", unsupported.exit, unsupported.stderr)
		}
		unchanged = lifecycleRecord(t, ctx, env, id)
		if unchanged.Resources != record.Resources || unchanged.AppliedResources != record.AppliedResources {
			t.Fatalf("unsupported update changed state: %+v -> %+v", record, unchanged)
		}
	}
	updatedInspect := limitsJailRecord(ctx, t, cli, env.config, "limits-jail")
	limitsRequireResources(t, "updated resources", updatedInspect["resources"], wantResources)
	limitsRequireResources(t, "updated applied", updatedInspect["applied_resources"], wantResources)

	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "stop", "limits-jail"), "stop limits-jail")
	stoppedFinal := lifecycleRecord(t, ctx, env, id)
	if stoppedFinal.Resources != record.Resources || stoppedFinal.AppliedResources != (jail.ResourceConfig{}) {
		t.Fatalf("stopped final resources=%+v applied=%+v", stoppedFinal.Resources, stoppedFinal.AppliedResources)
	}
	stoppedFinalInspect := limitsJailRecord(ctx, t, cli, env.config, "limits-jail")
	limitsRequireResources(t, "stopped final resources", stoppedFinalInspect["resources"], wantResources)
	limitsRequireResources(t, "stopped final applied", stoppedFinalInspect["applied_resources"], map[string]any{})
	requireQuickstartExit(t, runQuickstartCLI(ctx, t, cli, env.config, "rm", "limits-jail"), "rm limits-jail")
	requireJailRemoved(t, ctx, env, record)
	requireTestNoJail(t, ctx, env, "limits-jail")
	env.assertNoJail(t, ctx, "limits-jail")
	env.assertNoAllocations(t, ctx)
	env.assertNoAddress(t, ctx)
	if result, err := h.host.Run(ctx, "/usr/bin/cpuset", "-g", "-j", "limits-jail"); err == nil && result.ExitCode == 0 {
		t.Fatalf("cpuset still resolves removed jail:\n%s", result.Stdout)
	}
	if rctlEnabled {
		limitsRequireNoRule(t, limitsRCTLRules(ctx, t, h), "jail:limits-jail:")
	}
}

func limitsHasEvent(events []state.Event, action, subject, outcome string) bool {
	for _, event := range events {
		if event.Action == action && event.Subject == subject && event.Outcome == outcome {
			return true
		}
	}
	return false
}

func limitsHasApplyFailure(events []state.Event) bool {
	for _, event := range events {
		if event.Action == "jail.limit" && event.Outcome == state.OutcomeFailure &&
			event.Detail["operation"] == "apply" {
			return true
		}
	}
	return false
}
