package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/geo-gaussian/harry-potter/command"
	"github.com/spf13/cobra"
)

var exitProcess = os.Exit

type options struct {
	markdown string
	manDir   string
	binary   string
}

func main() {
	exitProcess(run(os.Args[1:], os.Stdout, os.Stderr))
}

func parseOptions(args []string, stderr io.Writer) (options, bool, error) {
	flags := flag.NewFlagSet("hp-docgen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var opts options
	flags.StringVar(&opts.markdown, "markdown", "docs/cli-reference.md", "path for the generated Markdown reference")
	flags.StringVar(&opts.manDir, "man-dir", "bin/man/man1", "directory for the generated man pages")
	flags.StringVar(&opts.binary, "binary", "hp", "top-level command name used in the documentation")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: hp-docgen [--markdown FILE] [--man-dir DIR] [--binary NAME]")
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return options{}, true, nil
		}
		return options{}, false, err
	}
	if flags.NArg() != 0 {
		return options{}, false, fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if opts.binary == "" {
		return options{}, false, fmt.Errorf("binary name must not be empty")
	}
	return opts, false, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	opts, help, err := parseOptions(args, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "hp-docgen:", err)
		return 2
	}
	if help {
		return 0
	}
	pages, err := generate(command.RootCommand(), opts)
	if err != nil {
		fmt.Fprintln(stderr, "hp-docgen:", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s and %d man pages in %s\n", opts.markdown, pages, opts.manDir)
	return 0
}

func generate(root *cobra.Command, opts options) (int, error) {
	if err := writeMarkdown(opts.markdown, renderMarkdown(root, opts.binary)); err != nil {
		return 0, err
	}
	pages := renderManPages(root, opts.binary)
	if err := writeManPages(opts.manDir, pages); err != nil {
		return 0, err
	}
	return len(pages), nil
}

func writeMarkdown(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

func writeManPages(dir string, pages map[string]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(pages[name]), 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", path, err)
		}
	}
	return nil
}
