//go:build freebsd

package e2e

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/docexamples"
)

const docExampleTimeout = 3 * time.Minute

func writeDocExampleContext(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "app.conf"), []byte("mode=test\nvalue=one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sites.tar.gz", "assets.tar.gz"} {
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		gzipWriter := gzip.NewWriter(file)
		tarWriter := tar.NewWriter(gzipWriter)
		content := []byte("example\n")
		if err := tarWriter.WriteHeader(&tar.Header{Name: "index.txt", Mode: 0o644,
			Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := tarWriter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gzipWriter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func writeDocExampleWrappers(t *testing.T, h *harness, binDir string, blocks []docexamples.Block) {
	t.Helper()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sourceDir := filepath.Join(h.root, "e2e", "testdata", "doc_examples")
	targets := map[string]string{
		"hp":    "hp-wrapper.sh",
		"harry": "hp-wrapper.sh",
		"fetch": "fetch-wrapper.sh",
	}
	for _, block := range blocks {
		if block.Language != "sh" {
			continue
		}
		for _, line := range strings.Split(block.Content, "\n") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) == 0 || !strings.HasPrefix(fields[0], "bin/") {
				continue
			}
			target := filepath.Base(fields[0])
			if _, exists := targets[target]; !exists {
				targets[target] = "hp-wrapper.sh"
			}
		}
	}
	for target, source := range targets {
		data, err := os.ReadFile(filepath.Join(sourceDir, source))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, target), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func runDocumentedShellExample(
	ctx context.Context,
	t *testing.T,
	block docexamples.Block,
	dir, binDir string,
	strict bool,
) string {
	t.Helper()
	script := block.Content
	if strict {
		script = "set -e\n" + script
	}
	t.Logf("running documented example %s:%d from %q: %s", block.File, block.Line+1, block.Heading, script)
	started := time.Now()
	exampleCtx, cancel := context.WithTimeout(ctx, docExampleTimeout)
	defer cancel()
	command := exec.CommandContext(exampleCtx, "/bin/sh", "-c", script)
	command.Dir = dir
	command.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return err
		}
		return nil
	}
	command.WaitDelay = 5 * time.Second
	output, err := command.CombinedOutput()
	elapsed := time.Since(started).Round(time.Millisecond)
	if err != nil {
		reason := err.Error()
		if exampleCtx.Err() == context.DeadlineExceeded {
			reason = fmt.Sprintf("timed out after %s", docExampleTimeout)
		}
		t.Fatalf("%s:%d: documented example in %q failed after %s: %s\n%s",
			block.File, block.Line+1, block.Heading, elapsed, reason, output)
	}
	t.Logf("documented example %s:%d from %q completed in %s: %s",
		block.File, block.Line+1, block.Heading, elapsed, script)
	return string(output)
}

func requireDocExampleOutput(t *testing.T, block docexamples.Block, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("%s:%d: documented example in %q output missing %q:\n%s",
				block.File, block.Line+1, block.Heading, want, output)
		}
	}
}

func docExampleComplete(content string) bool {
	hasFrom := false
	instructions := 0
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if strings.EqualFold(fields[0], "FROM") {
			hasFrom = true
			continue
		}
		instructions++
	}
	return hasFrom && instructions > 0
}

func docBlocksForFile(blocks []docexamples.Block, file string) []docexamples.Block {
	filtered := make([]docexamples.Block, 0)
	for _, block := range blocks {
		if block.File == file {
			filtered = append(filtered, block)
		}
	}
	return filtered
}

func TestDocumentedExamples(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 23, false, false, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	t.Setenv("HP_DOC_CLI", cli)
	t.Setenv("HP_DOC_CONFIG", env.config)

	docFiles := []string{
		"README.md",
		"docs/jailfile-reference.md",
		"specs/001-mvp-core/quickstart.md",
		"specs/002-declarative-builds/quickstart.md",
	}
	blocks, err := docexamples.Extract(h.root, docFiles...)
	if err != nil {
		t.Fatalf("extracting documented examples: %v", err)
	}
	phase2File := "specs/002-declarative-builds/quickstart.md"
	phase2Blocks := docBlocksForFile(blocks, phase2File)

	workDir := t.TempDir()
	binDir := filepath.Join(workDir, "bin")
	writeDocExampleWrappers(t, h, binDir, blocks)

	// The Phase 2 quickstart host-setup block runs before builds need a base
	// image. Reuse the same environment and cache for Jailfile and Phase 2
	// quickstart examples so repeated documented builds reuse layers.
	hostSetupBlocks := 0
	for _, block := range phase2Blocks {
		if block.Language != "sh" || !strings.Contains(block.Content, "host-setup") {
			continue
		}
		hostSetupBlocks++
		output := runDocumentedShellExample(ctx, t, block, workDir, binDir, true)
		requireDocExampleOutput(t, block, output, "would change:", "change:", "check:")
	}
	if hostSetupBlocks != 1 {
		t.Fatalf("Phase 2 host-setup documented shell blocks = %d, want 1", hostSetupBlocks)
	}
	env.pull(t, ctx)

	examples := 0
	quickstartExample := ""
	for _, block := range blocks {
		if block.Language != "dockerfile" || !docExampleComplete(block.Content) {
			continue
		}
		examples++
		if block.File == phase2File {
			quickstartExample = block.Content
		}
		dir := t.TempDir()
		writeDocExampleContext(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "Jailfile"), []byte(block.Content), 0o600); err != nil {
			t.Fatal(err)
		}
		tag := fmt.Sprintf("doc-example-%d:latest", examples)
		result := phase2Build(ctx, t, cli, env.config, tag, dir)
		if result.exit != 0 {
			t.Fatalf("%s:%d: Jailfile example in %q failed to build (exit %d)\nstdout:\n%s\nstderr:\n%s",
				block.File, block.Line+1, block.Heading, result.exit, result.stdout, result.stderr)
		}
		requireDocExampleOutput(t, block, result.stdout, "built "+tag+"@sha256:")
	}
	if examples == 0 {
		t.Fatal("no complete documented Jailfile examples found")
	}
	if quickstartExample == "" {
		t.Fatal("the Phase 2 quickstart complete Jailfile example was not found")
	}

	referenceFile := "docs/jailfile-reference.md"
	referenceBlocks := docBlocksForFile(blocks, referenceFile)
	contextDir := t.TempDir()
	writeDocExampleContext(t, contextDir)
	complete := ""
	for _, block := range referenceBlocks {
		if block.Language == "dockerfile" && docExampleComplete(block.Content) {
			complete = block.Content
		}
	}
	if complete == "" {
		t.Fatal("the Jailfile reference complete example was not found")
	}
	for _, name := range []string{"Jailfile", "custom.docker"} {
		if err := os.WriteFile(filepath.Join(contextDir, name), []byte(complete), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	references := 0
	for _, block := range referenceBlocks {
		if block.Language != "sh" || !strings.Contains(block.Content, "harry build") {
			continue
		}
		references++
		output := runDocumentedShellExample(ctx, t, block, contextDir, binDir, true)
		wants := []string{"built demo:"}
		if strings.Contains(block.Content, "harry history") {
			wants = append(wants, "LAYER", "ENV <redacted>")
		}
		requireDocExampleOutput(t, block, output, wants...)
	}
	if references != 2 {
		t.Fatalf("Jailfile reference shell examples = %d, want 2", references)
	}

	phase2WorkDir := t.TempDir()
	demoDir := filepath.Join(phase2WorkDir, "demo")
	executed := 1 // host-setup block executed above
	demoPrepared := false
	for _, block := range phase2Blocks {
		if block.Language != "sh" || strings.Contains(block.Content, "host-setup") {
			continue
		}
		switch {
		case strings.Contains(block.Content, "hp init"):
			executed++
			output := runDocumentedShellExample(ctx, t, block, phase2WorkDir, binDir, true)
			requireDocExampleOutput(t, block, output, "wrote Jailfile")
			writeDocExampleContext(t, demoDir)
			if err := os.WriteFile(filepath.Join(demoDir, "Jailfile"), []byte(quickstartExample), 0o600); err != nil {
				t.Fatal(err)
			}
			demoPrepared = true
		case demoPrepared:
			executed++
			output := runDocumentedShellExample(ctx, t, block, demoDir, binDir, true)
			if strings.Contains(block.Content, "hp history") {
				requireDocExampleOutput(t, block, output,
					"built demo:latest@sha256:", "ENV <redacted>", "ok", "/app")
			} else {
				requireDocExampleOutput(t, block, output,
					"built demo:latest@sha256:", "built demo:docker@sha256:", "built demo:bsd@sha256:")
			}
		}
	}
	if executed != 4 {
		t.Fatalf("executed Phase 2 quickstart shell examples = %d, want 4", executed)
	}
}
