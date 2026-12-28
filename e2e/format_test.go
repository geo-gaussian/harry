//go:build freebsd

package e2e

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func decodeFormatJSON[T any](t *testing.T, output string) T {
	t.Helper()
	var decoded T
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		t.Fatalf("decoding JSON output: %v\n%s", err, output)
	}
	return decoded
}

func formatMap(t *testing.T, value any) map[string]any {
	t.Helper()
	record, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("value is not an object: %v", value)
	}
	return record
}

func formatSlice(t *testing.T, value any) []any {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("value is not an array: %v", value)
	}
	return items
}

func formatListContains(value any, want string) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func formatFindName(t *testing.T, records []map[string]any, field, want string) map[string]any {
	t.Helper()
	for _, record := range records {
		if record[field] == want {
			return record
		}
	}
	t.Fatalf("no record with %s=%q in %+v", field, want, records)
	return nil
}

// TestStructuredOutputContractE2E runs every listing and inspection surface in
// table, JSON and Go-template modes against live state and verifies metadata
// redaction, grouped equivalence and invalid-format failures.
func TestStructuredOutputContractE2E(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 31, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	phase2BuildAndLoad(ctx, t, cli, env, "phase3-format:latest", filepath.Join(h.root, "e2e", "testdata", "format"))
	volumeID := "f0f0f0f0f0"
	volumeDataset := env.datasetRoot + "/volumes/" + volumeID
	datasets := zfs.New(h.host)
	if _, err := datasets.EnsureDataset(ctx, volumeDataset); err != nil {
		t.Fatalf("creating format test volume dataset: %v", err)
	}
	if err := datasets.SetProperty(ctx, volumeDataset, "mountpoint", "/"+volumeDataset); err != nil {
		t.Fatalf("setting format test volume mountpoint: %v", err)
	}
	volume := jail.Volume{
		ID: volumeID, Name: "fmt-vol", Driver: "zfs", Dataset: volumeDataset,
		Mountpoint: "/" + volumeDataset, SizeBytes: 1024, Labels: map[string]string{"env": "test"},
		Scope: "local", CreatedAt: time.Now().UTC(),
	}
	if err := state.New(env.dataDir).SaveVolumes(ctx, state.VolumesFile{
		SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{volume},
	}); err != nil {
		t.Fatalf("saving format test volume: %v", err)
	}

	created := runQuickstartCLI(ctx, t, cli, env.config, "create", "--name", "fmt-created", "phase3-format:latest")
	requireQuickstartExit(t, created, "create metadata image jail")
	run := runQuickstartCLI(ctx, t, cli, env.config, "run", "-d", "--name", "fmt-jail", "-p", "18080:80",
		"freebsd:14.5-RELEASE", "/bin/sh", "-c", "sleep 300")
	requireQuickstartExit(t, run, "run format jail")
	if !quickstartJailID.MatchString(strings.TrimSpace(run.stdout)) {
		t.Fatalf("run printed %q, want a jail id", run.stdout)
	}
	waitForJail(ctx, t, jail.New(h.host), "fmt-jail")

	imageInspect := runQuickstartCLI(
		ctx,
		t,
		cli,
		env.config,
		"image",
		"inspect",
		"--format",
		"json",
		"phase3-format:latest",
	)
	requireQuickstartExit(t, imageInspect, "image inspect JSON")
	if strings.Contains(imageInspect.stdout, "do-not-print") {
		t.Fatalf("image inspect leaked an ENV value:\n%s", imageInspect.stdout)
	}
	imageRecords := decodeFormatJSON[[]map[string]any](t, imageInspect.stdout)
	if len(imageRecords) != 1 ||
		!strings.HasPrefix(imageRecords[0]["identity"].(string), "phase3-format:latest@sha256:") {
		t.Fatalf("image inspect = %s", imageInspect.stdout)
	}
	config := formatMap(t, imageRecords[0]["config"])
	envConfig := formatMap(t, config["env"])
	if envConfig["APP_HOME"] != "***" || envConfig["SECRET"] != "***" ||
		config["workdir"] != "/opt/app" || config["user"] != "daemon:daemon" ||
		!formatListContains(config["expose"], "8080/tcp") ||
		!formatListContains(config["shell"], "HP_SHELL=yes") ||
		formatMap(t, config["entrypoint"])["args"].([]any)[0] != "/usr/bin/env" ||
		formatMap(t, config["cmd"])["args"].([]any)[0] != "/bin/sh" ||
		formatMap(t, config["labels"])["org.example.role"] != "web" ||
		config["maintainer"] != "example@example.invalid" {
		t.Fatalf("image metadata config = %+v", config)
	}

	imagesJSON := runQuickstartCLI(ctx, t, cli, env.config, "images", "--format", "json")
	requireQuickstartExit(t, imagesJSON, "images JSON")
	if strings.Contains(imagesJSON.stdout, "do-not-print") {
		t.Fatalf("images JSON leaked an ENV value:\n%s", imagesJSON.stdout)
	}
	images := decodeFormatJSON[[]map[string]any](t, imagesJSON.stdout)
	builtRecord := formatFindName(t, images, "identity", imageRecords[0]["identity"].(string))
	if formatMap(t, builtRecord["config"])["maintainer"] != "example@example.invalid" {
		t.Fatalf("images JSON metadata = %s", imagesJSON.stdout)
	}

	historyJSON := runQuickstartCLI(ctx, t, cli, env.config, "history", "--format", "json", "phase3-format:latest")
	requireQuickstartExit(t, historyJSON, "history JSON")
	if strings.Contains(historyJSON.stdout, "do-not-print") {
		t.Fatalf("history JSON leaked an ENV value: %s", historyJSON.stdout)
	}
	history := decodeFormatJSON[[]map[string]any](t, historyJSON.stdout)
	if len(history) < 3 || !strings.HasPrefix(history[0]["instruction"].(string), "FROM freebsd:14.5-RELEASE") {
		t.Fatalf("history JSON = %s", historyJSON.stdout)
	}
	redacted := false
	for _, entry := range history {
		if entry["instruction"] == "ENV <redacted>" {
			redacted = true
		}
		if _, ok := entry["layer"]; !ok {
			t.Errorf("history entry missing layer: %+v", entry)
		}
		if _, ok := entry["instruction"]; !ok {
			t.Errorf("history entry missing instruction: %+v", entry)
		}
	}
	if !redacted {
		t.Fatalf("history JSON missing redacted ENV summary: %s", historyJSON.stdout)
	}

	jailInspect := runQuickstartCLI(ctx, t, cli, env.config, "jail", "inspect", "--format", "json", "fmt-created")
	requireQuickstartExit(t, jailInspect, "jail inspect JSON")
	if strings.Contains(jailInspect.stdout, "do-not-print") {
		t.Fatalf("jail inspect leaked an ENV value:\n%s", jailInspect.stdout)
	}
	jailRecords := decodeFormatJSON[[]map[string]any](t, jailInspect.stdout)
	if len(jailRecords) != 1 || jailRecords[0]["name"] != "fmt-created" ||
		formatMap(t, jailRecords[0]["env"])["SECRET"] != "***" ||
		jailRecords[0]["workdir"] != "/opt/app" || jailRecords[0]["user"] != "daemon:daemon" {
		t.Fatalf("jail inspect JSON = %s", jailInspect.stdout)
	}

	psJSON := runQuickstartCLI(ctx, t, cli, env.config, "ps", "-a", "--format", "json")
	requireQuickstartExit(t, psJSON, "ps JSON")
	if strings.Contains(psJSON.stdout, "do-not-print") {
		t.Fatalf("ps JSON leaked an ENV value:\n%s", psJSON.stdout)
	}
	psRecords := decodeFormatJSON[[]map[string]any](t, psJSON.stdout)
	runningJail := formatFindName(t, psRecords, "name", "fmt-jail")
	if runningJail["state"] != "running" || runningJail["image"] != "freebsd:14.5-RELEASE" ||
		len(formatSlice(t, runningJail["ports"])) != 1 || runningJail["address"] == "" {
		t.Fatalf("running jail JSON = %+v", runningJail)
	}
	createdJail := formatFindName(t, psRecords, "name", "fmt-created")
	if formatMap(t, createdJail["env"])["SECRET"] != "***" || createdJail["state"] != "stopped" {
		t.Fatalf("created jail JSON = %+v", createdJail)
	}

	volumeJSON := runQuickstartCLI(ctx, t, cli, env.config, "volume", "ls", "--format", "json")
	requireQuickstartExit(t, volumeJSON, "volume ls JSON")
	volumes := decodeFormatJSON[[]map[string]any](t, volumeJSON.stdout)
	volumeRecord := formatFindName(t, volumes, "name", "fmt-vol")
	if volumeRecord["driver"] != "zfs" || volumeRecord["size_bytes"].(float64) != 1024 ||
		volumeRecord["in_use"] != false {
		t.Fatalf("volume ls JSON = %+v", volumeRecord)
	}
	volumeInspect := runQuickstartCLI(ctx, t, cli, env.config, "volume", "inspect", "--format", "json", "fmt-vol")
	requireQuickstartExit(t, volumeInspect, "volume inspect JSON")
	volumeRecords := decodeFormatJSON[[]map[string]any](t, volumeInspect.stdout)
	if len(volumeRecords) != 1 || volumeRecords[0]["mountpoint"] != "/"+volumeDataset {
		t.Fatalf("volume inspect JSON = %s", volumeInspect.stdout)
	}

	portJSON := runQuickstartCLI(ctx, t, cli, env.config, "port", "--format", "json", "fmt-jail")
	requireQuickstartExit(t, portJSON, "port JSON")
	ports := decodeFormatJSON[[]map[string]any](t, portJSON.stdout)
	if len(ports) != 1 || ports[0]["host_ip"] != "0.0.0.0" || ports[0]["host_port"] != "18080" ||
		ports[0]["jail_port"] != "80" || ports[0]["protocol"] != "tcp" {
		t.Fatalf("port JSON = %s", portJSON.stdout)
	}
	filteredPort := runQuickstartCLI(ctx, t, cli, env.config, "jail", "port", "--format", "json", "fmt-jail", "80/tcp")
	requireQuickstartExit(t, filteredPort, "filtered jail port JSON")
	if filteredPort.stdout != portJSON.stdout {
		t.Fatalf("filtered port output = %q, want %q", filteredPort.stdout, portJSON.stdout)
	}

	mixedInspect := runQuickstartCLI(ctx, t, cli, env.config, "inspect", "--format", "json",
		"fmt-jail", "phase3-format:latest", "fmt-vol")
	requireQuickstartExit(t, mixedInspect, "mixed inspect JSON")
	mixed := decodeFormatJSON[[]map[string]any](t, mixedInspect.stdout)
	if len(mixed) != 3 || mixed[0]["type"] != "jail" || mixed[1]["type"] != "image" || mixed[2]["type"] != "volume" ||
		mixed[0]["name"] != "fmt-jail" || mixed[2]["name"] != "fmt-vol" {
		t.Fatalf("mixed inspect JSON = %s", mixedInspect.stdout)
	}

	statsJSON := runQuickstartCLI(ctx, t, cli, env.config, "stats", "--no-stream", "--format", "json", "fmt-jail")
	requireQuickstartExit(t, statsJSON, "stats JSON")
	stats := decodeFormatJSON[[]map[string]any](t, statsJSON.stdout)
	if len(stats) != 1 || stats[0]["name"] != "fmt-jail" || stats[0]["state"] != "running" {
		t.Fatalf("stats JSON = %s", statsJSON.stdout)
	}
	eventsJSON := runQuickstartCLI(ctx, t, cli, env.config, "system", "events", "--format", "json")
	requireQuickstartExit(t, eventsJSON, "system events JSON")
	events := decodeFormatJSON[[]map[string]any](t, eventsJSON.stdout)
	if len(events) == 0 || events[0]["action"] == "" {
		t.Fatalf("system events JSON = %s", eventsJSON.stdout)
	}
	dfJSON := runQuickstartCLI(ctx, t, cli, env.config, "system", "df", "--format", "json")
	requireQuickstartExit(t, dfJSON, "system df JSON")
	df := decodeFormatJSON[map[string]any](t, dfJSON.stdout)
	if formatMap(t, df["images"])["status"] != "available" || formatMap(t, df["jails"])["status"] != "available" {
		t.Fatalf("system df JSON = %s", dfJSON.stdout)
	}
	infoJSON := runQuickstartCLI(ctx, t, cli, env.config, "system", "info", "--format", "json")
	requireQuickstartExit(t, infoJSON, "system info JSON")
	info := decodeFormatJSON[map[string]any](t, infoJSON.stdout)
	if formatMap(t, info["release"])["status"] != "available" ||
		formatMap(t, info["runtime"])["value"] != "direct CLI (no daemon)" {
		t.Fatalf("system info JSON = %s", infoJSON.stdout)
	}

	tableCases := []struct {
		name  string
		args  []string
		wants []string
	}{
		{
			name:  "ps",
			args:  []string{"ps", "-a"},
			wants: []string{"ID", "NAME", "IMAGE", "IP", "PORTS", "STATUS", "RESOURCES", "APPLIED", "fmt-jail"},
		},
		{
			name:  "images",
			args:  []string{"images"},
			wants: []string{"IDENTITY", "DIGEST", "SIZE", "AGE", "phase3-format:latest"},
		},
		{
			name:  "history",
			args:  []string{"history", "phase3-format:latest"},
			wants: []string{"LAYER", "INSTRUCTION", "FROM"},
		},
		{
			name:  "volume ls",
			args:  []string{"volume", "ls"},
			wants: []string{"NAME", "DRIVER", "MOUNTPOINT", "SIZE", "IN USE", "fmt-vol"},
		},
		{
			name:  "volume inspect",
			args:  []string{"volume", "inspect", "fmt-vol"},
			wants: []string{"NAME", "DRIVER", "DATASET", "MOUNTPOINT", "fmt-vol"},
		},
		{
			name:  "port",
			args:  []string{"port", "fmt-jail"},
			wants: []string{"HOST_IP", "HOST_PORT", "JAIL_PORT", "PROTOCOL", "18080", "80"},
		},
		{name: "inspect", args: []string{"inspect", "fmt-jail", "phase3-format:latest", "fmt-vol"},
			wants: []string{"TYPE", "NAME", "SUMMARY", "jail", "image", "volume"}},
		{
			name:  "jail inspect",
			args:  []string{"jail", "inspect", "fmt-created"},
			wants: []string{"ID", "NAME", "IMAGE", "STATE", "fmt-created"},
		},
		{name: "image inspect", args: []string{"image", "inspect", "phase3-format:latest"},
			wants: []string{
				"IDENTITY",
				"KIND",
				"ENV",
				"WORKDIR",
				"USER",
				"LABELS",
				"MAINTAINER",
				"org.example.role=web",
				"example@example.invalid",
			}},
		{
			name:  "stats",
			args:  []string{"stats", "--no-stream", "fmt-jail"},
			wants: []string{"ID", "NAME", "STATE", "CPU", "MEMORY", "PROCESSES", "fmt-jail"},
		},
		{
			name:  "system events",
			args:  []string{"system", "events"},
			wants: []string{"TIMESTAMP", "ACTION", "SUBJECT", "OUTCOME"},
		},
		{
			name:  "system df",
			args:  []string{"system", "df"},
			wants: []string{"SECTION", "ITEMS", "TOTAL", "STATUS", "images", "available"},
		},
		{
			name:  "system info",
			args:  []string{"system", "info"},
			wants: []string{"SECTION", "VALUE", "STATUS", "memory_total", "direct CLI (no daemon)"},
		},
	}
	for _, testCase := range tableCases {
		t.Run("table "+testCase.name, func(t *testing.T) {
			result := runQuickstartCLI(ctx, t, cli, env.config, testCase.args...)
			requireQuickstartExit(t, result, testCase.name+" table")
			requireQuickstartOutput(t, result.stdout, testCase.wants...)
		})
	}

	templateCases := []struct {
		name string
		args []string
		want string
	}{
		{name: "ps", args: []string{"ps", "-a", "--format", "{{.name}}"}, want: "fmt-jail"},
		{name: "images", args: []string{"images", "--format", "{{.identity}}"}, want: "phase3-format:latest"},
		{
			name: "history",
			args: []string{"history", "--format", "{{.instruction}}", "phase3-format:latest"},
			want: "FROM freebsd:14.5-RELEASE",
		},
		{name: "volume ls", args: []string{"volume", "ls", "--format", "{{.name}}"}, want: "fmt-vol"},
		{name: "volume inspect", args: []string{"volume", "inspect", "--format", "{{.name}}", "fmt-vol"}, want: "fmt-vol"},
		{name: "port", args: []string{"port", "--format", "{{.host_port}}", "fmt-jail"}, want: "18080"},
		{name: "inspect", args: []string{"inspect", "--format", "{{.type}}", "fmt-jail"}, want: "jail"},
		{
			name: "jail inspect",
			args: []string{"jail", "inspect", "--format", "{{.name}}", "fmt-created"},
			want: "fmt-created",
		},
		{
			name: "image inspect",
			args: []string{"image", "inspect", "--format", "{{.config.workdir}}", "phase3-format:latest"},
			want: "/opt/app",
		},
		{name: "stats", args: []string{"stats", "--no-stream", "--format", "{{.name}}", "fmt-jail"}, want: "fmt-jail"},
		{name: "system events", args: []string{"system", "events", "--format", "{{.action}}"}, want: "jail.start"},
		{name: "system df", args: []string{"system", "df", "--format", "{{.images.status}}"}, want: "available"},
		{
			name: "system info",
			args: []string{"system", "info", "--format", "{{.runtime.value}}"},
			want: "direct CLI (no daemon)",
		},
	}
	for _, testCase := range templateCases {
		t.Run("template "+testCase.name, func(t *testing.T) {
			result := runQuickstartCLI(ctx, t, cli, env.config, testCase.args...)
			requireQuickstartExit(t, result, testCase.name+" template")
			requireQuickstartOutput(t, result.stdout, testCase.want)
		})
	}

	groupedPairs := [][]string{
		{"ps", "-a", "--format", "json"},
		{"images", "--format", "json"},
		{"history", "--format", "json", "phase3-format:latest"},
		{"port", "--format", "json", "fmt-jail"},
	}
	for _, top := range groupedPairs {
		grouped := append([]string{top[0]}, top[1:]...)
		var groupedArgs []string
		switch top[0] {
		case "ps":
			groupedArgs = append([]string{"jail", "ls"}, top[1:]...)
		case "images":
			groupedArgs = append([]string{"image", "ls"}, top[1:]...)
		case "history":
			groupedArgs = append([]string{"image", "history"}, top[1:]...)
		case "port":
			groupedArgs = append([]string{"jail", "port"}, top[1:]...)
		}
		topResult := runQuickstartCLI(ctx, t, cli, env.config, top...)
		requireQuickstartExit(t, topResult, top[0]+" top-level")
		groupedResult := runQuickstartCLI(ctx, t, cli, env.config, groupedArgs...)
		requireQuickstartExit(t, groupedResult, grouped[0]+" grouped")
		if topResult.stdout != groupedResult.stdout {
			t.Errorf("grouped and top-level output differ for %s:\ntop:\n%s\ngrouped:\n%s",
				top[0], topResult.stdout, groupedResult.stdout)
		}
	}

	invalidFormat := [][]string{
		{"ps", "--format", "{{.missing}}"},
		{"images", "--format", "{{.missing}}"},
		{"history", "--format", "{{.missing}}", "phase3-format:latest"},
		{"volume", "ls", "--format", "{{.missing}}"},
		{"volume", "inspect", "--format", "{{.missing}}", "fmt-vol"},
		{"port", "--format", "{{.missing}}", "fmt-jail"},
		{"inspect", "--format", "{{.missing}}", "fmt-jail"},
		{"jail", "inspect", "--format", "{{.missing}}", "fmt-jail"},
		{"image", "inspect", "--format", "{{.missing}}", "phase3-format:latest"},
		{"stats", "--no-stream", "--format", "{{.missing}}", "fmt-jail"},
		{"system", "events", "--format", "{{.missing}}"},
		{"system", "df", "--format", "{{.missing}}"},
		{"system", "info", "--format", "{{.missing}}"},
		{"ps", "--format", "{{"},
		{"inspect", "--format", "json", "missing-target"},
	}
	for _, args := range invalidFormat {
		t.Run("invalid "+strings.Join(args, " "), func(t *testing.T) {
			result := runQuickstartCLI(ctx, t, cli, env.config, args...)
			if result.exit == 0 || strings.TrimSpace(result.stderr) == "" {
				t.Fatalf("invalid invocation succeeded: exit=%d stdout=%q stderr=%q",
					result.exit, result.stdout, result.stderr)
			}
			if result.stdout != "" {
				t.Errorf("invalid invocation wrote partial stdout: %q", result.stdout)
			}
		})
	}
}
