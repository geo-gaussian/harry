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

	"github.com/geo-gaussian/harry-potter/internal/docexamples"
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
		if err := tarWriter.WriteHeader(&tar.Header{Name: "index.txt", Mode: 0o644, Size: int64(len(content))}); err != nil {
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

func writeDocExampleWrappers(t *testing.T, h *harness, binDir string) {
	t.Helper()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sourceDir := filepath.Join(h.root, "e2e", "testdata", "doc_examples")
	wrappers := []struct{ source, target string }{
		{source: "hp-wrapper.sh", target: "hp"},
		{source: "hp-wrapper.sh", target: "harry-potter"},
		{source: "fetch-wrapper.sh", target: "fetch"},
	}
	for _, wrapper := range wrappers {
		data, err := os.ReadFile(filepath.Join(sourceDir, wrapper.source))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, wrapper.target), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func runDocumentedShellExample(ctx context.Context, t *testing.T, block docexamples.Block, dir, binDir string, strict bool) string {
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

func TestDocumentedJailfileExamples(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()
	env := newFailureEnvironment(t, ctx, h, 23, true, true, defaultE2EMirror)
	cli := quickstartCLIPath(t)
	t.Setenv("HP_DOC_CLI", cli)
	t.Setenv("HP_DOC_CONFIG", env.config)
	files := []string{
		"README.md",
		"docs/jailfile-reference.md",
		"specs/001-mvp-core/quickstart.md",
		"specs/002-declarative-builds/quickstart.md",
	}
	blocks, err := docexamples.Extract(h.root, files...)
	if err != nil {
		t.Fatalf("extracting documented examples: %v", err)
	}

	count := 0
	for _, block := range blocks {
		if block.Language != "dockerfile" || !docExampleComplete(block.Content) {
			continue
		}
		count++
		dir := t.TempDir()
		writeDocExampleContext(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "Jailfile"), []byte(block.Content), 0o600); err != nil {
			t.Fatal(err)
		}
		tag := fmt.Sprintf("doc-example-%d:latest", count)
		result := phase2Build(ctx, t, cli, env.config, tag, dir)
		if result.exit != 0 {
			t.Fatalf("%s:%d: Jailfile example in %q failed to build (exit %d)\nstdout:\n%s\nstderr:\n%s",
				block.File, block.Line+1, block.Heading, result.exit, result.stdout, result.stderr)
		}
		requireDocExampleOutput(t, block, result.stdout, "built "+tag+"@sha256:")
	}
	if count == 0 {
		t.Fatal("no complete documented Jailfile examples found")
	}

	contextDir := t.TempDir()
	writeDocExampleContext(t, contextDir)
	complete := ""
	for _, block := range blocks {
		if block.File == "docs/jailfile-reference.md" && block.Language == "dockerfile" &&
			docExampleComplete(block.Content) {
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
	binDir := filepath.Join(t.TempDir(), "bin")
	writeDocExampleWrappers(t, h, binDir)
	references := 0
	for _, block := range blocks {
		if block.File != "docs/jailfile-reference.md" || block.Language != "sh" ||
			!strings.Contains(block.Content, "hp build") {
			continue
		}
		references++
		output := runDocumentedShellExample(ctx, t, block, contextDir, binDir, true)
		wants := []string{"built demo:"}
		if strings.Contains(block.Content, "hp history") {
			wants = append(wants, "LAYER", "ENV <redacted>")
		}
		requireDocExampleOutput(t, block, output, wants...)
	}
	if references != 2 {
		t.Fatalf("Jailfile reference shell examples = %d, want 2", references)
	}
}

func TestDocumentedQuickstartExamples(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), quickstartTimeout)
	defer cancel()

	t.Run("phase 1", func(t *testing.T) {
		env := newFailureEnvironment(t, ctx, h, 24, false, false, defaultE2EMirror)
		cli := quickstartCLIPath(t)
		t.Setenv("HP_DOC_CLI", cli)
		t.Setenv("HP_DOC_CONFIG", env.config)
		workdir := t.TempDir()
		binDir := filepath.Join(workdir, "docbin")
		writeDocExampleWrappers(t, h, binDir)
		blocks, err := docexamples.Extract(h.root, "specs/001-mvp-core/quickstart.md")
		if err != nil {
			t.Fatal(err)
		}
		pulled := false
		executed := 0
		for _, block := range blocks {
			if block.Language != "sh" || !strings.Contains(block.Content, "hp ") ||
				strings.Contains(strings.ToLower(block.Heading), "interactive") {
				continue
			}
			if strings.Contains(block.Content, "hp pull freebsd:14.5-RELEASE") && !pulled {
				env.pull(t, ctx)
				pulled = true
			}
			executed++
			strict := !strings.Contains(block.Content, "echo $?")
			output := runDocumentedShellExample(ctx, t, block, workdir, binDir, strict)
			switch {
			case strings.Contains(block.Heading, "Prepare the host"):
				requireDocExampleOutput(t, block, output, "would change:", "change:", "check:")
			case strings.Contains(block.Heading, "Pull a base image"):
				requireDocExampleOutput(t, block, output, "freebsd:14.5-RELEASE")
			case strings.Contains(block.Heading, "Run a detached jail"):
				requireDocExampleOutput(t, block, output, "demo", "running")
			case strings.Contains(block.Heading, "Run a command in the jail"):
				requireDocExampleOutput(t, block, output, "7")
			case strings.Contains(block.Heading, "Publish a port"):
				requireDocExampleOutput(t, block, output, "ok")
			}
		}
		if executed != 7 {
			t.Fatalf("executed Phase 1 quickstart shell examples = %d, want 7", executed)
		}
	})

	t.Run("phase 2", func(t *testing.T) {
		env := newFailureEnvironment(t, ctx, h, 25, false, false, defaultE2EMirror)
		cli := quickstartCLIPath(t)
		t.Setenv("HP_DOC_CLI", cli)
		t.Setenv("HP_DOC_CONFIG", env.config)
		workdir := t.TempDir()
		binDir := filepath.Join(workdir, "bin")
		writeDocExampleWrappers(t, h, binDir)
		blocks, err := docexamples.Extract(h.root, "specs/002-declarative-builds/quickstart.md")
		if err != nil {
			t.Fatal(err)
		}
		pulled := false
		executed := 0
		demoPrepared := false
		demoDir := filepath.Join(workdir, "demo")
		for _, block := range blocks {
			if block.Language != "sh" {
				continue
			}
			switch {
			case strings.Contains(block.Content, "bin/harry-potter host-setup"):
				executed++
				output := runDocumentedShellExample(ctx, t, block, workdir, binDir, true)
				requireDocExampleOutput(t, block, output, "would change:", "change:", "check:")
				if !pulled {
					env.pull(t, ctx)
					pulled = true
				}
			case strings.Contains(block.Content, "hp init"):
				executed++
				output := runDocumentedShellExample(ctx, t, block, workdir, binDir, true)
				requireDocExampleOutput(t, block, output, "wrote Jailfile")
				writeDocExampleContext(t, demoDir)
				for _, candidate := range blocks {
					if candidate.Language == "dockerfile" && docExampleComplete(candidate.Content) {
						if err := os.WriteFile(filepath.Join(demoDir, "Jailfile"), []byte(candidate.Content), 0o600); err != nil {
							t.Fatal(err)
						}
					}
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
	})
}
