//go:build freebsd

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/zfs"
)

type buildProgressRecord struct {
	Type        string `json:"type"`
	Mode        string `json:"mode"`
	Source      string `json:"source"`
	Step        int    `json:"step"`
	Total       int    `json:"total"`
	Instruction string `json:"instruction"`
	Cache       string `json:"cache"`
	Outcome     string `json:"outcome"`
	Line        int    `json:"line"`
	Directive   string `json:"directive"`
	Phase       int    `json:"phase"`
	Message     string `json:"message"`
	Identity    string `json:"identity"`
	Digest      string `json:"digest"`
	Stream      string `json:"stream"`
	Data        string `json:"data"`
	Truncated   bool   `json:"truncated"`
}

func buildOutputFixture(h *harness, parts ...string) string {
	return filepath.Join(append([]string{h.root, "e2e", "testdata", "phase3", "output"}, parts...)...)
}

func buildOutputContext(t *testing.T, h *harness, variant string) string {
	t.Helper()
	dir := phase2CopyFixture(t, buildOutputFixture(h))
	path := filepath.Join(dir, "Jailfile")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading build output fixture: %v", err)
	}
	updated := strings.Replace(string(source), "ENV SECRET=do-not-print",
		"ENV SECRET=do-not-print BUILD_OUTPUT="+variant, 1)
	if updated == string(source) {
		t.Fatal("build output fixture has no ENV instruction to vary")
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		t.Fatalf("writing variant build output fixture: %v", err)
	}
	return dir
}

func decodeBuildProgressOutput(t *testing.T, output string) []buildProgressRecord {
	t.Helper()
	if output == "" || !strings.HasSuffix(output, "\n") {
		t.Fatalf("raw JSON output must be non-empty and newline-terminated: %q", output)
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	records := make([]buildProgressRecord, 0, len(lines))
	for index, line := range lines {
		if line == "" || line[0] != '{' || line[len(line)-1] != '}' {
			t.Fatalf("raw JSON line %d is not a JSON object: %q", index+1, line)
		}
		var record buildProgressRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding raw JSON line %d (%q): %v", index+1, line, err)
		}
		records = append(records, record)
	}
	return records
}

func buildProgressTypes(records []buildProgressRecord) string {
	types := make([]string, 0, len(records))
	for _, record := range records {
		types = append(types, record.Type)
	}
	return strings.Join(types, ",")
}

func requireBuildOutputResult(t *testing.T, output, identity string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) == 0 || lines[len(lines)-1] != "built "+identity {
		t.Fatalf("build output does not end with built %s:\n%s", identity, output)
	}
}

func requireNoBuildSecret(t *testing.T, name, output string) {
	t.Helper()
	if strings.Contains(output, "do-not-print") {
		t.Fatalf("%s leaked the ENV value:\n%s", name, output)
	}
}

// TestBuildProgressAndOutputContract verifies live build progress, cache
// decisions, warnings, quiet mode and all progress modes through the CLI.
func TestBuildProgressAndOutputContract(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 38, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)

	t.Run("plain cache miss hit and rebuild", func(t *testing.T) {
		contextDir := buildOutputContext(t, h, "plain")
		plan := "using " + filepath.Join(contextDir, "Jailfile") + " (bsd mode)"
		tag := "phase3-output:plain"
		built := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--progress", "plain")
		requireQuickstartExit(t, built, "plain cache miss build")
		if built.stderr != "" {
			t.Fatalf("plain build stderr = %q", built.stderr)
		}
		image := phase2LoadImage(ctx, t, env, tag)
		requireNoBuildSecret(t, "plain cache miss stdout", built.stdout)
		if strings.Contains(built.stdout, "\x1b[") {
			t.Fatalf("plain output contains ANSI styling:\n%q", built.stdout)
		}
		requireObserveOrder(t, built.stdout,
			plan,
			"[1/4] ENV <redacted> (cache miss)",
			"[1/4] ENV <redacted> (success)",
			"[2/4] COPY payload.txt /opt/payload.txt (cache miss)",
			"[2/4] COPY payload.txt /opt/payload.txt (success)",
			"[3/4] ADD archive.tar /opt/archive (cache miss)",
			"warning: line 4: BSD mode stripped implicit setuid/setgid bits",
			"[3/4] ADD archive.tar /opt/archive (success)",
			"[4/4] LABEL role=output (cache miss)",
			"[4/4] LABEL role=output (success)",
			"built "+image.Identity)
		if strings.Count(built.stdout, "(cache miss)") != 4 {
			t.Errorf("plain cache miss count = %d:\n%s",
				strings.Count(built.stdout, "(cache miss)"), built.stdout)
		}
		requireBuildOutputResult(t, built.stdout, image.Identity)
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)

		hit := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--progress", "plain")
		requireQuickstartExit(t, hit, "plain cache hit build")
		if hit.stderr != "" {
			t.Fatalf("cache hit stderr = %q", hit.stderr)
		}
		requireNoBuildSecret(t, "plain cache hit stdout", hit.stdout)
		requireObserveOrder(t, hit.stdout,
			plan,
			"[1/4] ENV <redacted> (cache hit)",
			"[1/4] ENV <redacted> (success)",
			"[2/4] COPY payload.txt /opt/payload.txt (cache hit)",
			"[2/4] COPY payload.txt /opt/payload.txt (success)",
			"[3/4] ADD archive.tar /opt/archive (cache hit)",
			"[3/4] ADD archive.tar /opt/archive (success)",
			"[4/4] LABEL role=output (cache hit)",
			"[4/4] LABEL role=output (success)",
			"built "+image.Identity)
		if strings.Count(hit.stdout, "(cache hit)") != 4 ||
			strings.Contains(hit.stdout, "(cache miss)") || strings.Contains(hit.stdout, "warning:") {
			t.Fatalf("cache hit output has unexpected cache or warning lines:\n%s", hit.stdout)
		}
		phase2RequireNoBuildResidue(ctx, t, env)

		rebuilt := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--no-cache", "--progress", "plain")
		requireQuickstartExit(t, rebuilt, "plain no-cache build")
		if rebuilt.stderr != "" {
			t.Fatalf("no-cache stderr = %q", rebuilt.stderr)
		}
		requireNoBuildSecret(t, "plain no-cache stdout", rebuilt.stdout)
		requireObserveOrder(t, rebuilt.stdout,
			plan,
			"[1/4] ENV <redacted> (cache rebuild)",
			"[1/4] ENV <redacted> (success)",
			"[2/4] COPY payload.txt /opt/payload.txt (cache rebuild)",
			"[2/4] COPY payload.txt /opt/payload.txt (success)",
			"[3/4] ADD archive.tar /opt/archive (cache rebuild)",
			"warning: line 4: BSD mode stripped implicit setuid/setgid bits",
			"[3/4] ADD archive.tar /opt/archive (success)",
			"[4/4] LABEL role=output (cache rebuild)",
			"[4/4] LABEL role=output (success)",
			"built "+image.Identity)
		if strings.Count(rebuilt.stdout, "(cache rebuild)") != 4 {
			t.Errorf("cache rebuild count = %d:\n%s",
				strings.Count(rebuilt.stdout, "(cache rebuild)"), rebuilt.stdout)
		}
		rebuiltImage := phase2LoadImage(ctx, t, env, tag)
		if rebuiltImage.Identity != image.Identity || rebuiltImage.Digest != image.Digest {
			t.Fatalf("no-cache changed equal image identity: %+v vs %+v", rebuiltImage, image)
		}
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
	})

	t.Run("raw json records and cache hit", func(t *testing.T) {
		contextDir := buildOutputContext(t, h, "json")
		tag := "phase3-output:json"
		built := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--progress", "rawjson")
		requireQuickstartExit(t, built, "rawjson cache miss build")
		if built.stderr != "" {
			t.Fatalf("rawjson stderr = %q", built.stderr)
		}
		image := phase2LoadImage(ctx, t, env, tag)
		requireNoBuildSecret(t, "rawjson stdout", built.stdout)
		if strings.Contains(built.stdout, "\x1b[") || strings.Contains(built.stdout, "using ") ||
			strings.Contains(built.stdout, "built ") {
			t.Fatalf("rawjson output contains human text:\n%s", built.stdout)
		}
		records := decodeBuildProgressOutput(t, built.stdout)
		wantTypes := "plan,cache,step,cache,step,cache,warning,step,cache,step,result"
		if got := buildProgressTypes(records); got != wantTypes {
			t.Fatalf("rawjson types = %q, want %q\n%s", got, wantTypes, built.stdout)
		}
		if records[0].Mode != "bsd" || records[0].Source != filepath.Join(contextDir, "Jailfile") {
			t.Errorf("plan record = %+v", records[0])
		}
		caches, steps := 0, 0
		for _, record := range records {
			switch record.Type {
			case "cache":
				caches++
				if record.Cache != "miss" || record.Step < 1 || record.Total != 4 || record.Instruction == "" {
					t.Errorf("cache record = %+v", record)
				}
			case "step":
				steps++
				if record.Cache != "miss" || record.Outcome != "success" || record.Total != 4 {
					t.Errorf("step record = %+v", record)
				}
			case "warning":
				if record.Line != 4 || record.Directive != "ADD" ||
					!strings.Contains(record.Message, "BSD mode stripped implicit setuid/setgid bits") {
					t.Errorf("warning record = %+v", record)
				}
			case "result":
				if record.Identity != image.Identity || record.Digest != image.Digest {
					t.Errorf("result record = %+v, image = %+v", record, image)
				}
			}
		}
		if caches != 4 || steps != 4 {
			t.Errorf("rawjson cache=%d step=%d records", caches, steps)
		}

		hit := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--progress", "rawjson")
		requireQuickstartExit(t, hit, "rawjson cache hit build")
		requireNoBuildSecret(t, "rawjson cache hit stdout", hit.stdout)
		hitRecords := decodeBuildProgressOutput(t, hit.stdout)
		wantHit := "plan,cache,step,cache,step,cache,step,cache,step,result"
		if got := buildProgressTypes(hitRecords); got != wantHit {
			t.Fatalf("rawjson cache hit types = %q, want %q\n%s", got, wantHit, hit.stdout)
		}
		for _, record := range hitRecords {
			if (record.Type == "cache" || record.Type == "step") && record.Cache != "hit" {
				t.Errorf("cache hit record = %+v", record)
			}
			if record.Type == "result" && record.Identity != image.Identity {
				t.Errorf("cache hit result = %+v, want %s", record, image.Identity)
			}
		}
		phase2RequireNoBuildResidue(ctx, t, env)
	})

	t.Run("quiet precedence and shorthand", func(t *testing.T) {
		contextDir := buildOutputContext(t, h, "quiet")
		tag := "phase3-output:quiet"
		built := phase2Build(ctx, t, cli, env.config, tag, contextDir, "--quiet", "--progress", "rawjson")
		requireQuickstartExit(t, built, "quiet build")
		image := phase2LoadImage(ctx, t, env, tag)
		if built.stdout != "built "+image.Identity+"\n" || built.stderr != "" {
			t.Fatalf("quiet stdout=%q stderr=%q", built.stdout, built.stderr)
		}
		requireNoBuildSecret(t, "quiet stdout", built.stdout)

		short := phase2Build(ctx, t, cli, env.config, tag, contextDir, "-q")
		requireQuickstartExit(t, short, "quiet shorthand build")
		if short.stdout != "built "+image.Identity+"\n" || short.stderr != "" {
			t.Fatalf("short quiet stdout=%q stderr=%q", short.stdout, short.stderr)
		}
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
	})

	t.Run("auto and tty non-terminal fallback", func(t *testing.T) {
		for _, testCase := range []struct {
			name string
			mode string
			tag  string
		}{
			{name: "auto", mode: "auto", tag: "phase3-output:auto"},
			{name: "tty fallback", mode: "tty", tag: "phase3-output:tty"},
		} {
			contextDir := buildOutputContext(t, h, testCase.mode)
			result := phase2Build(ctx, t, cli, env.config, testCase.tag, contextDir, "--progress", testCase.mode)
			requireQuickstartExit(t, result, testCase.name+" build")
			if result.stderr != "" {
				t.Fatalf("%s stderr = %q", testCase.name, result.stderr)
			}
			image := phase2LoadImage(ctx, t, env, testCase.tag)
			requireNoBuildSecret(t, testCase.name+" stdout", result.stdout)
			if strings.Contains(result.stdout, "\x1b[") {
				t.Fatalf("%s captured output contains ANSI styling:\n%q", testCase.name, result.stdout)
			}
			requireObserveOrder(t, result.stdout,
				"using "+filepath.Join(contextDir, "Jailfile")+" (bsd mode)",
				"[1/4] ENV <redacted> (cache miss)",
				"[1/4] ENV <redacted> (success)",
				"[3/4] ADD archive.tar /opt/archive (cache miss)",
				"warning: line 4: BSD mode stripped implicit setuid/setgid bits",
				"built "+image.Identity)
			requireBuildOutputResult(t, result.stdout, image.Identity)
		}
		phase2RequireNoBuildResidue(ctx, t, env)
	})

	t.Run("progress is streamed before RUN completes", func(t *testing.T) {
		tag := "phase3-output:live"
		liveDir := buildOutputFixture(h, "live")
		process := startObserveCLI(ctx, t, cli, env.config,
			"build", "--progress", "plain", "-t", tag, liveDir)
		process.waitForOutput(t, "[2/3] RUN /bin/sleep 3 (cache miss)", 20*time.Second)
		select {
		case <-process.done:
			t.Fatalf("build exited before RUN progress could be observed live:\nstdout:\n%s\nstderr:\n%s",
				process.result.stdout, process.result.stderr)
		default:
		}
		partial := process.stdout.String()
		if strings.Contains(partial, "built ") {
			t.Fatalf("final result appeared before RUN completed:\n%s", partial)
		}
		requireObserveOrder(t, partial,
			"using "+filepath.Join(liveDir, "Jailfile")+" (bsd mode)",
			"[1/3] ENV <redacted> (cache miss)",
			"[1/3] ENV <redacted> (success)",
			"[2/3] RUN /bin/sleep 3 (cache miss)")
		result := process.wait(t, 2*time.Minute)
		requireQuickstartExit(t, result, "live progress build")
		if result.stderr != "" {
			t.Fatalf("live build stderr = %q", result.stderr)
		}
		image := phase2LoadImage(ctx, t, env, tag)
		requireNoBuildSecret(t, "live build stdout", result.stdout)
		requireObserveOrder(t, result.stdout,
			"[2/3] RUN /bin/sleep 3 (success)",
			"[3/3] LABEL role=live (cache miss)",
			"[3/3] LABEL role=live (success)",
			"built "+image.Identity)
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
	})

	t.Run("failure quiet and invalid progress contract", func(t *testing.T) {
		contextDir := buildOutputContext(t, h, "invalid")
		failedFixture := phase2Fixture(h, "failure", "run")
		rawFailure := phase2Build(ctx, t, cli, env.config, "phase3-output:json-fail", failedFixture,
			"--progress", "rawjson")
		if rawFailure.exit == 0 {
			t.Fatal("rawjson failing build succeeded")
		}
		requireQuickstartOutput(t, rawFailure.stderr, "RUN /usr/bin/fetch", "status 1")
		records := decodeBuildProgressOutput(t, rawFailure.stdout)
		wantFailure := "plan,cache,step,cache,log,step"
		if got := buildProgressTypes(records); got != wantFailure {
			t.Fatalf("rawjson failure types = %q, want %q\n%s", got, wantFailure, rawFailure.stdout)
		}
		if len(records) < 6 || records[len(records)-1].Type != "step" ||
			records[len(records)-1].Outcome != "failure" ||
			!strings.HasPrefix(records[len(records)-1].Instruction, "RUN /usr/bin/fetch") {
			t.Fatalf("rawjson failure records = %+v", records)
		}
		outputRecord := records[len(records)-2]
		if outputRecord.Type != "log" || outputRecord.Step != 2 || outputRecord.Total != 2 ||
			outputRecord.Stream != "stderr" || outputRecord.Data == "" || outputRecord.Truncated {
			t.Fatalf("rawjson failed RUN output record = %+v", outputRecord)
		}
		for _, record := range records {
			if record.Type == "result" || record.Type == "warning" {
				t.Errorf("rawjson failure unexpected record = %+v", record)
			}
		}
		phase2RequireNoImage(ctx, t, env, "phase3-output:json-fail")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)

		quietFailure := phase2Build(ctx, t, cli, env.config, "phase3-output:quiet-fail", failedFixture,
			"--quiet", "--progress", "rawjson")
		if quietFailure.exit == 0 {
			t.Fatal("quiet failing build succeeded")
		}
		if quietFailure.stdout != "" {
			t.Fatalf("quiet failure wrote stdout: %q", quietFailure.stdout)
		}
		requireQuickstartOutput(t, quietFailure.stderr, "RUN /usr/bin/fetch", "status 1")
		phase2RequireNoImage(ctx, t, env, "phase3-output:quiet-fail")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)

		beforeImages := phase2Images(ctx, t, env)
		beforeEvents := len(loadFailureEvents(t, env.dataDir))
		beforeDatasets, err := zfs.New(h.host).List(ctx)
		if err != nil {
			t.Fatalf("listing datasets before invalid progress: %v", err)
		}
		sort.Strings(beforeDatasets)
		for _, extra := range [][]string{
			{"--progress", "verbose"},
			{"--quiet", "--progress", "verbose"},
		} {
			invalid := phase2Build(ctx, t, cli, env.config, "phase3-output:invalid", contextDir, extra...)
			if invalid.exit == 0 {
				t.Fatalf("invalid progress %v succeeded", extra)
			}
			if invalid.stdout != "" {
				t.Fatalf("invalid progress %v wrote stdout: %q", extra, invalid.stdout)
			}
			requireQuickstartOutput(t, invalid.stderr, "unsupported progress mode", "verbose")
		}
		afterImages := phase2Images(ctx, t, env)
		if len(afterImages.Images) != len(beforeImages.Images) ||
			len(afterImages.Layers) != len(beforeImages.Layers) {
			t.Fatalf("invalid progress changed image state: images %d->%d layers %d->%d",
				len(beforeImages.Images), len(afterImages.Images),
				len(beforeImages.Layers), len(afterImages.Layers))
		}
		if events := len(loadFailureEvents(t, env.dataDir)); events != beforeEvents {
			t.Fatalf("invalid progress changed event count: %d->%d", beforeEvents, events)
		}
		afterDatasets, err := zfs.New(h.host).List(ctx)
		if err != nil {
			t.Fatalf("listing datasets after invalid progress: %v", err)
		}
		sort.Strings(afterDatasets)
		if strings.Join(beforeDatasets, "\n") != strings.Join(afterDatasets, "\n") {
			t.Fatalf("invalid progress changed datasets:\nbefore:\n%s\nafter:\n%s",
				strings.Join(beforeDatasets, "\n"), strings.Join(afterDatasets, "\n"))
		}
		phase2RequireNoImage(ctx, t, env, "phase3-output:invalid")
		phase2RequireNoBuildResidue(ctx, t, env)
		phase2RequireNoWorkingDatasets(ctx, t, env)
	})
}
