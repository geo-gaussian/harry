package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOptions(t *testing.T) {
	var stderr bytes.Buffer
	opts, help, err := parseOptions(nil, &stderr)
	if err != nil || help || opts.markdown != "docs/cli-reference.md" ||
		opts.manDir != "bin/man/man1" || opts.binary != "harry" {
		t.Fatalf("defaults = %+v help=%v err=%v", opts, help, err)
	}

	opts, help, err = parseOptions([]string{"--markdown", "out.md", "--man-dir", "man", "--binary", "harry"}, &stderr)
	if err != nil || help || opts.markdown != "out.md" || opts.manDir != "man" || opts.binary != "harry" {
		t.Fatalf("explicit = %+v help=%v err=%v", opts, help, err)
	}

	_, help, err = parseOptions([]string{"-h"}, &stderr)
	if err != nil || !help {
		t.Fatalf("help = %v err=%v", help, err)
	}

	if _, _, err = parseOptions([]string{"--unknown"}, &stderr); err == nil {
		t.Fatal("expected an error for an unknown flag")
	}
	if _, _, err = parseOptions([]string{"extra"}, &stderr); err == nil ||
		!strings.Contains(err.Error(), "unexpected arguments") {
		t.Fatalf("extra argument error = %v", err)
	}
	if _, _, err = parseOptions([]string{"--binary="}, &stderr); err == nil ||
		!strings.Contains(err.Error(), "binary name") {
		t.Fatalf("empty binary error = %v", err)
	}
}

func TestRunWritesDocumentation(t *testing.T) {
	dir := t.TempDir()
	markdown := filepath.Join(dir, "docs", "cli-reference.md")
	manDir := filepath.Join(dir, "man")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--markdown", markdown, "--man-dir", manDir}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run code = %d stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "wrote "+markdown) ||
		!strings.Contains(stdout.String(), "man pages in "+manDir) {
		t.Fatalf("stdout = %q", stdout.String())
	}
	data, err := os.ReadFile(markdown)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# 📚 CLI Reference") {
		t.Fatalf("markdown missing heading: %s", data)
	}
	entries, err := os.ReadDir(manDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no man pages were written")
	}
}

func TestRunReportsUsageAndGenerationErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--unknown"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown flag code = %d", code)
	}
	if !strings.Contains(stderr.String(), "hp-docgen:") {
		t.Fatalf("unknown flag stderr = %q", stderr.String())
	}

	stderr.Reset()
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("help code = %d", code)
	}

	dir := t.TempDir()
	stderr.Reset()
	if code := run([]string{"--markdown", dir, "--man-dir", filepath.Join(dir, "man")}, &stdout, &stderr); code != 1 {
		t.Fatalf("generation error code = %d", code)
	}
	if !strings.Contains(stderr.String(), "hp-docgen: writing") {
		t.Fatalf("generation error stderr = %q", stderr.String())
	}
}

func TestGenerateAndWriteErrors(t *testing.T) {
	dir := t.TempDir()
	manDir := filepath.Join(dir, "man")

	blocking := filepath.Join(dir, "blocking")
	if err := os.WriteFile(blocking, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeMarkdown(filepath.Join(blocking, "cli.md"), "content"); err == nil {
		t.Fatal("expected a markdown directory error")
	}
	if err := writeMarkdown(dir, "content"); err == nil {
		t.Fatal("expected a markdown write error")
	}
	if err := writeManPages(blocking, map[string]string{"harry.1": "page"}); err == nil {
		t.Fatal("expected a man directory error")
	}
	if err := os.MkdirAll(manDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(manDir, "harry.1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeManPages(manDir, map[string]string{"harry.1": "page"}); err == nil {
		t.Fatal("expected a man write error")
	}
	if code := run([]string{"--manifest", "x"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Fatalf("manifest code = %d", code)
	}

	root := testCommandTree()
	if _, err := generate(root, options{
		markdown: filepath.Join(blocking, "docs.md"),
		manDir:   filepath.Join(dir, "ok-man"),
		binary:   "harry",
	}); err == nil {
		t.Fatal("expected a generation markdown error")
	}
	if _, err := generate(root, options{
		markdown: filepath.Join(dir, "ok.md"),
		manDir:   blocking,
		binary:   "harry",
	}); err == nil {
		t.Fatal("expected a generation man error")
	}
}

func TestMainExitsWithRunCode(t *testing.T) {
	dir := t.TempDir()
	oldArgs := os.Args
	oldExit := exitProcess
	defer func() {
		os.Args = oldArgs
		exitProcess = oldExit
	}()
	codes := make([]int, 0)
	exitProcess = func(code int) { codes = append(codes, code) }
	os.Args = []string{
		"hp-docgen",
		"--markdown", filepath.Join(dir, "cli.md"),
		"--man-dir", filepath.Join(dir, "man"),
	}
	main()
	if len(codes) != 1 || codes[0] != 0 {
		t.Fatalf("exit codes = %v", codes)
	}
	if _, err := os.Stat(filepath.Join(dir, "cli.md")); err != nil {
		t.Fatalf("markdown was not written: %v", err)
	}
}
