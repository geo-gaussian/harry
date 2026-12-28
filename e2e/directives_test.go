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
)

func directiveFixture(h *harness, parts ...string) string {
	return filepath.Join(append([]string{h.root, "e2e", "testdata", "directives"}, parts...)...)
}

func directiveInspectJSON(ctx context.Context, t *testing.T, cli, config, command, ref string) map[string]any {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, command, "inspect", "--format", "json", ref)
	requireQuickstartExit(t, result, command+" inspect JSON "+ref)
	records := decodeFormatJSON[[]map[string]any](t, result.stdout)
	if len(records) != 1 {
		t.Fatalf("%s inspect %s = %s, want one record", command, ref, result.stdout)
	}
	return records[0]
}

func directiveStrings(t *testing.T, raw any) []string {
	t.Helper()
	items := formatSlice(t, raw)
	values := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok {
			t.Fatalf("list item %v is not a string", item)
		}
		values = append(values, value)
	}
	return values
}

func directiveHistory(ctx context.Context, t *testing.T, cli, config, ref string) []string {
	t.Helper()
	result := runQuickstartCLI(ctx, t, cli, config, "history", "--format", "json", ref)
	requireQuickstartExit(t, result, "history JSON "+ref)
	entries := decodeFormatJSON[[]map[string]any](t, result.stdout)
	instructions := make([]string, 0, len(entries))
	for _, entry := range entries {
		instruction, ok := entry["instruction"].(string)
		if !ok {
			t.Fatalf("history entry instruction = %v", entry)
		}
		instructions = append(instructions, instruction)
	}
	if strings.Contains(result.stdout, "do-not-print") {
		t.Fatalf("history for %s leaked ENV value:\n%s", ref, result.stdout)
	}
	return instructions
}

func directiveRequireInstruction(t *testing.T, history []string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		found := false
		for _, instruction := range history {
			if instruction == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("history missing %q: %v", want, history)
		}
	}
}

// TestRuntimeDirectiveMetadataAndInspection proves runtime directives inherit,
// clear and replace through real builds, cache identity, history and all
// structured inspection modes; malformed directives fail without residue and
// runtime application honours VOLUME, STOPSIGNAL and report-only HEALTHCHECK.
func TestRuntimeDirectiveMetadataAndInspection(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 36, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	run := func(args ...string) quickstartResult {
		return runQuickstartCLI(ctx, t, cli, env.config, args...)
	}

	beforeInvalid := phase2Images(ctx, t, env)
	for _, invalid := range []struct {
		name  string
		parts []string
		want  []string
	}{
		{name: "volume", parts: []string{"invalid", "volume"}, want: []string{"line 2", "VOLUME", "absolute"}},
		{name: "signal", parts: []string{"invalid", "signal"}, want: []string{"line 2", "STOPSIGNAL", "unknown signal"}},
		{name: "healthcheck", parts: []string{"invalid", "healthcheck"},
			want: []string{"line 2", "HEALTHCHECK", "must be positive"}},
	} {
		bad := phase2Build(
			ctx,
			t,
			cli,
			env.config,
			"phase3-directives:bad-"+invalid.name,
			directiveFixture(h, invalid.parts...),
		)
		if bad.exit == 0 {
			t.Fatalf("invalid %s directive build succeeded", invalid.name)
		}
		requireQuickstartOutput(t, bad.stderr, invalid.want...)
		phase2RequireNoImage(ctx, t, env, "phase3-directives:bad-"+invalid.name)
	}
	afterInvalid := phase2Images(ctx, t, env)
	if len(afterInvalid.Images) != len(beforeInvalid.Images) || len(afterInvalid.Layers) != len(beforeInvalid.Layers) {
		t.Fatalf("invalid directives changed state: images %d->%d layers %d->%d",
			len(beforeInvalid.Images), len(afterInvalid.Images), len(beforeInvalid.Layers), len(afterInvalid.Layers))
	}
	phase2RequireNoBuildResidue(ctx, t, env)

	parentBuild := phase2Build(ctx, t, cli, env.config, "phase3-directives:parent", directiveFixture(h, "parent"))
	requireQuickstartExit(t, parentBuild, "build parent directives image")
	if strings.Contains(parentBuild.stdout, "deferred") || strings.Contains(parentBuild.stderr, "deferred") ||
		strings.Contains(parentBuild.stdout, "skipped") || strings.Contains(parentBuild.stderr, "skipped") {
		t.Fatalf("runtime directives still warn or skip: stdout=%q stderr=%q", parentBuild.stdout, parentBuild.stderr)
	}
	parent := phase2LoadImage(ctx, t, env, "phase3-directives:parent")
	cleared := phase2BuildAndLoad(ctx, t, cli, env, "phase3-directives:cleared", directiveFixture(h, "cleared"))
	replaced := phase2BuildAndLoad(ctx, t, cli, env, "phase3-directives:replaced", directiveFixture(h, "replaced"))
	if len(parent.Layers) != 5 || len(cleared.Layers) != 2 || len(replaced.Layers) != 3 {
		t.Fatalf("built directive layers parent=%d cleared=%d replaced=%d",
			len(parent.Layers), len(cleared.Layers), len(replaced.Layers))
	}

	parentConfig := parent.Config
	if strings.Join(parentConfig.Volumes, ",") != "/data,/var/lib/app" || parentConfig.StopSignal != "SIGQUIT" ||
		parentConfig.Healthcheck == nil || parentConfig.HealthcheckCleared ||
		parentConfig.Healthcheck.Form != jail.CommandExec ||
		strings.Join(parentConfig.Healthcheck.Args, ",") != "/bin/check,--quiet" ||
		parentConfig.Healthcheck.Interval != "1m0s" || parentConfig.Healthcheck.Timeout != "5s" ||
		parentConfig.Healthcheck.StartPeriod != "2s" || parentConfig.Healthcheck.Retries != 0 {
		t.Fatalf("parent directive metadata = %+v", parentConfig)
	}
	clearedConfig := cleared.Config
	if strings.Join(clearedConfig.Volumes, ",") != "/data,/var/lib/app,/child" ||
		clearedConfig.StopSignal != "SIGQUIT" || clearedConfig.Healthcheck != nil || !clearedConfig.HealthcheckCleared {
		t.Fatalf("cleared directive metadata = %+v", clearedConfig)
	}
	replacedConfig := replaced.Config
	if strings.Join(replacedConfig.Volumes, ",") != "/data,/var/lib/app,/child,/active" ||
		replacedConfig.StopSignal != "SIGTERM" || replacedConfig.Healthcheck == nil ||
		replacedConfig.HealthcheckCleared || replacedConfig.Healthcheck.Form != jail.CommandShell ||
		replacedConfig.Healthcheck.Command != "/usr/local/bin/check" ||
		replacedConfig.Healthcheck.Interval != "2m0s" || replacedConfig.Healthcheck.Timeout != "10s" ||
		replacedConfig.Healthcheck.StartPeriod != "0s" || replacedConfig.Healthcheck.Retries != 3 {
		t.Fatalf("replaced directive metadata = %+v", replacedConfig)
	}

	parentHistory := directiveHistory(ctx, t, cli, env.config, "phase3-directives:parent")
	directiveRequireInstruction(t, parentHistory, "ENV <redacted>", "VOLUME /data /var/lib/app",
		"STOPSIGNAL SIGQUIT",
		"HEALTHCHECK --interval=1m0s --timeout=5s --start-period=2s --retries=0 CMD /bin/check --quiet")
	clearedHistory := directiveHistory(ctx, t, cli, env.config, "phase3-directives:cleared")
	directiveRequireInstruction(t, clearedHistory, "VOLUME /child", "HEALTHCHECK NONE")
	replacedHistory := directiveHistory(ctx, t, cli, env.config, "phase3-directives:replaced")
	directiveRequireInstruction(t, replacedHistory, "VOLUME /active /data", "STOPSIGNAL SIGTERM",
		"HEALTHCHECK --interval=2m0s --timeout=10s --start-period=0s --retries=3 CMD /usr/local/bin/check")

	parentTable := run("image", "inspect", "phase3-directives:parent")
	requireQuickstartExit(t, parentTable, "image inspect parent table")
	requireQuickstartOutput(t, parentTable.stdout, "STOP_SIGNAL", "HEALTHCHECK", "VOLUMES", "SIGQUIT",
		"exec /bin/check --quiet interval=1m0s timeout=5s start_period=2s retries=0",
		"/data,/var/lib/app", "SECRET=***")
	if strings.Contains(parentTable.stdout, "do-not-print") {
		t.Fatalf("parent table leaked ENV value:\n%s", parentTable.stdout)
	}
	clearedTable := run("image", "inspect", "phase3-directives:cleared")
	requireQuickstartExit(t, clearedTable, "image inspect cleared table")
	requireQuickstartOutput(t, clearedTable.stdout, "NONE (cleared)", "SIGQUIT", "/data,/var/lib/app,/child")
	replacedTable := run("image", "inspect", "phase3-directives:replaced")
	requireQuickstartExit(t, replacedTable, "image inspect replaced table")
	requireQuickstartOutput(t, replacedTable.stdout, "SIGTERM",
		"shell /usr/local/bin/check interval=2m0s timeout=10s start_period=0s retries=3",
		"/data,/var/lib/app,/child,/active")

	parentJSON := directiveInspectJSON(ctx, t, cli, env.config, "image", "phase3-directives:parent")
	parentJSONConfig := formatMap(t, parentJSON["config"])
	parentJSONHealth := formatMap(t, parentJSONConfig["healthcheck"])
	if parentJSONConfig["stop_signal"] != "SIGQUIT" || parentJSONConfig["healthcheck_cleared"] != false ||
		parentJSONHealth["form"] != "exec" || parentJSONHealth["interval"] != "1m0s" ||
		parentJSONHealth["timeout"] != "5s" || parentJSONHealth["start_period"] != "2s" ||
		parentJSONHealth["retries"].(float64) != 0 ||
		strings.Join(directiveStrings(t, parentJSONHealth["args"]), ",") != "/bin/check,--quiet" ||
		strings.Join(directiveStrings(t, parentJSONConfig["volumes"]), ",") != "/data,/var/lib/app" ||
		formatMap(t, parentJSONConfig["env"])["SECRET"] != "***" {
		t.Fatalf("parent inspect JSON = %+v", parentJSON)
	}
	clearedJSON := directiveInspectJSON(ctx, t, cli, env.config, "image", "phase3-directives:cleared")
	clearedJSONConfig := formatMap(t, clearedJSON["config"])
	if clearedJSONConfig["healthcheck"] != nil || clearedJSONConfig["healthcheck_cleared"] != true ||
		clearedJSONConfig["stop_signal"] != "SIGQUIT" ||
		strings.Join(directiveStrings(t, clearedJSONConfig["volumes"]), ",") != "/data,/var/lib/app,/child" {
		t.Fatalf("cleared inspect JSON = %+v", clearedJSON)
	}
	replacedJSON := directiveInspectJSON(ctx, t, cli, env.config, "image", "phase3-directives:replaced")
	replacedJSONConfig := formatMap(t, replacedJSON["config"])
	replacedJSONHealth := formatMap(t, replacedJSONConfig["healthcheck"])
	if replacedJSONConfig["stop_signal"] != "SIGTERM" || replacedJSONConfig["healthcheck_cleared"] != false ||
		replacedJSONHealth["form"] != "shell" || replacedJSONHealth["command"] != "/usr/local/bin/check" ||
		replacedJSONHealth["interval"] != "2m0s" || replacedJSONHealth["timeout"] != "10s" ||
		replacedJSONHealth["start_period"] != "0s" || replacedJSONHealth["retries"].(float64) != 3 ||
		strings.Join(directiveStrings(t, replacedJSONConfig["volumes"]), ",") != "/data,/var/lib/app,/child,/active" {
		t.Fatalf("replaced inspect JSON = %+v", replacedJSON)
	}
	listJSON := run("images", "--format", "json")
	requireQuickstartExit(t, listJSON, "images JSON")
	if strings.Contains(listJSON.stdout, "do-not-print") {
		t.Fatalf("images JSON leaked ENV value:\n%s", listJSON.stdout)
	}
	listed := decodeFormatJSON[[]map[string]any](t, listJSON.stdout)
	listedParent := formatMap(t, formatFindName(t, listed, "identity", parent.Identity)["config"])
	listedCleared := formatMap(t, formatFindName(t, listed, "identity", cleared.Identity)["config"])
	if listedParent["stop_signal"] != "SIGQUIT" || listedParent["healthcheck"] == nil ||
		listedParent["healthcheck_cleared"] != false ||
		strings.Join(directiveStrings(t, listedParent["volumes"]), ",") != "/data,/var/lib/app" ||
		formatMap(t, listedParent["env"])["SECRET"] != "***" ||
		listedCleared["healthcheck"] != nil || listedCleared["healthcheck_cleared"] != true ||
		strings.Join(directiveStrings(t, listedCleared["volumes"]), ",") != "/data,/var/lib/app,/child" {
		t.Fatalf("images JSON directive metadata missing:\n%s", listJSON.stdout)
	}
	topJSON := run("inspect", "--format", "json", "phase3-directives:replaced")
	requireQuickstartExit(t, topJSON, "top-level inspect JSON")
	groupedJSON := run("image", "inspect", "--format", "json", "phase3-directives:replaced")
	requireQuickstartExit(t, groupedJSON, "grouped inspect JSON")
	if topJSON.stdout != groupedJSON.stdout {
		t.Fatalf("top-level and grouped inspect differ:\ntop:\n%s\ngrouped:\n%s", topJSON.stdout, groupedJSON.stdout)
	}

	parentTemplate := run("image", "inspect", "--format",
		"{{.config.stop_signal}} {{.config.healthcheck.retries}} {{.config.volumes}}", "phase3-directives:parent")
	requireQuickstartExit(t, parentTemplate, "parent inspect template")
	if parentTemplate.stdout != "SIGQUIT 0 [/data /var/lib/app]\n" {
		t.Fatalf("parent inspect template = %q", parentTemplate.stdout)
	}
	clearedTemplate := run("image", "inspect", "--format",
		"{{.config.stop_signal}} {{.config.healthcheck_cleared}} {{.config.volumes}}", "phase3-directives:cleared")
	requireQuickstartExit(t, clearedTemplate, "cleared inspect template")
	if clearedTemplate.stdout != "SIGQUIT true [/data /var/lib/app /child]\n" {
		t.Fatalf("cleared inspect template = %q", clearedTemplate.stdout)
	}
	replacedTemplate := run("image", "inspect", "--format",
		"{{.config.stop_signal}} {{.config.healthcheck.interval}} {{.config.healthcheck.retries}}",
		"phase3-directives:replaced")
	requireQuickstartExit(t, replacedTemplate, "replaced inspect template")
	if replacedTemplate.stdout != "SIGTERM 2m0s 3\n" {
		t.Fatalf("replaced inspect template = %q", replacedTemplate.stdout)
	}

	cacheDir := phase2CopyFixture(t, directiveFixture(h, "parent"))
	cacheFirst := phase2BuildAndLoad(ctx, t, cli, env, "phase3-directives:cache", cacheDir)
	if cacheFirst.Digest != parent.Digest || strings.Join(cacheFirst.Layers, ",") != strings.Join(parent.Layers, ",") {
		t.Fatalf("cache fixture differs from parent: %+v vs %+v", cacheFirst, parent)
	}
	eventsBefore := len(loadFailureEvents(t, env.dataDir))
	cacheRepeat := phase2Build(ctx, t, cli, env.config, "phase3-directives:cache", cacheDir)
	requireQuickstartExit(t, cacheRepeat, "repeat cache build")
	hits, steps := phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
	if hits != len(parent.Layers) || steps != 0 {
		t.Fatalf("repeat directive cache events hits=%d steps=%d, want %d/0", hits, steps, len(parent.Layers))
	}
	source, err := os.ReadFile(filepath.Join(cacheDir, "Jailfile"))
	if err != nil {
		t.Fatal(err)
	}
	changedSource := strings.Replace(string(source), "--interval=1m", "--interval=3m", 1)
	if changedSource == string(source) {
		t.Fatal("cache fixture does not contain the interval directive")
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "Jailfile"), []byte(changedSource), 0o600); err != nil {
		t.Fatal(err)
	}
	eventsBefore = len(loadFailureEvents(t, env.dataDir))
	cacheChanged := phase2Build(ctx, t, cli, env.config, "phase3-directives:cache", cacheDir)
	requireQuickstartExit(t, cacheChanged, "changed directive cache build")
	changedImage := phase2LoadImage(ctx, t, env, "phase3-directives:cache")
	if changedImage.Digest == parent.Digest || len(changedImage.Layers) != len(parent.Layers) {
		t.Fatalf("changed directive cache image = %+v, parent = %+v", changedImage, parent)
	}
	for index := 0; index < len(parent.Layers)-1; index++ {
		if changedImage.Layers[index] != parent.Layers[index] {
			t.Fatalf("directive change invalidated earlier layer %d: %v vs %v",
				index, changedImage.Layers, parent.Layers)
		}
	}
	if changedImage.Layers[len(parent.Layers)-1] == parent.Layers[len(parent.Layers)-1] {
		t.Fatal("HEALTHCHECK change did not invalidate the top layer")
	}
	if changedImage.Config.Healthcheck == nil || changedImage.Config.Healthcheck.Interval != "3m0s" {
		t.Fatalf("changed directive metadata = %+v", changedImage.Config)
	}
	hits, steps = phase2CountEvents(loadFailureEvents(t, env.dataDir)[eventsBefore:])
	if hits != len(parent.Layers)-1 || steps != 1 {
		t.Fatalf("changed directive cache events hits=%d steps=%d, want %d/1", hits, steps, len(parent.Layers)-1)
	}

	jailRun := run("run", "-d", "--name", "directive-jail", "phase3-directives:parent",
		"/bin/sh", "-c", lifecycleSignalScript)
	requireQuickstartExit(t, jailRun, "run directive jail")
	waitForJail(ctx, t, jail.New(h.host), "directive-jail")
	record := lifecycleRecord(t, ctx, env, "directive-jail")
	if record.StopSignal != "SIGQUIT" {
		t.Fatalf("directive jail stop signal = %q, want SIGQUIT", record.StopSignal)
	}
	waitForLifecycleReady(ctx, t, env, record, "")
	jailInspect := run("jail", "inspect", "--format", "json", "directive-jail")
	requireQuickstartExit(t, jailInspect, "jail inspect directive-jail")
	jailRecords := decodeFormatJSON[[]map[string]any](t, jailInspect.stdout)
	mounts := formatSlice(t, jailRecords[0]["mounts"])
	if len(mounts) != 2 {
		t.Fatalf("directive jail mounts = %+v", mounts)
	}
	byDestination := make(map[string]map[string]any, len(mounts))
	for _, item := range mounts {
		mount := formatMap(t, item)
		destination, _ := mount["destination"].(string)
		byDestination[destination] = mount
	}
	volumes := loadTestVolumes(t, env)
	for _, destination := range []string{"/data", "/var/lib/app"} {
		mount := byDestination[destination]
		name, _ := mount["volume_name"].(string)
		if mount["type"] != "volume" || mount["origin"] != "image-volume" || mount["anonymous"] != true ||
			!strings.HasPrefix(name, "volume-") {
			t.Fatalf("image volume mount %s = %+v", destination, mount)
		}
		volume := findTestVolume(t, volumes, name)
		if !volume.Anonymous || !strings.HasPrefix(volume.Name, "volume-") {
			t.Fatalf("anonymous image volume = %+v", volume)
		}
	}
	requireQuickstartExit(
		t,
		run("exec", "directive-jail", "/bin/sh", "-c", "echo mounted > /data/probe"),
		"write image volume",
	)
	waitForExecOutput(ctx, t, cli, env.config, "directive-jail", "mounted", "/bin/sh", "-c", "cat /data/probe")
	topResult := run("top", "directive-jail", "-ax", "-o", "pid,args")
	requireQuickstartExit(t, topResult, "top directive jail")
	if strings.Contains(topResult.stdout, "/bin/check") || strings.Contains(topResult.stdout, "--quiet") {
		t.Fatalf("healthcheck probe process was started:\n%s", topResult.stdout)
	}
	requireQuickstartExit(t, run("stop", "directive-jail"), "stop directive-jail")
	requireLifecycleEvent(t, env, "jail.stop", record.ID, state.OutcomeSuccess,
		map[string]any{"forced": false, "signal": "SIGQUIT"})
	marker := filepath.Join(t.TempDir(), "signal-quit")
	requireQuickstartExit(t, run("cp", "directive-jail:/signal-quit", marker), "cp SIGQUIT marker")
	requireFileContent(t, marker, "QUIT\n")
	requireQuickstartExit(t, run("rm", "-v", "directive-jail"), "rm -v directive-jail")
	requireJailRemoved(t, ctx, env, record)
	if datasets := volumeDatasets(t, ctx, env); len(datasets) != 0 {
		t.Fatalf("image volume datasets remain after rm -v: %v", datasets)
	}
	requireTestNoJail(t, ctx, env, "directive-jail")

	for _, tag := range []string{"phase3-directives:cache", "phase3-directives:replaced",
		"phase3-directives:cleared", "phase3-directives:parent"} {
		requireQuickstartExit(t, run("rmi", tag), "rmi "+tag)
		phase2RequireNoImage(ctx, t, env, tag)
	}
	if images := phase2Images(ctx, t, env); len(images.Layers) != 0 {
		t.Fatalf("directive layers remain after image removal: %+v", images.Layers)
	}
	phase2RequireNoBuildResidue(ctx, t, env)
	requireNoLifecycleResidue(t, ctx, env)
}
