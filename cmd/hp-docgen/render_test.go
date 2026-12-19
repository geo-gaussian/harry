package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func testCommandTree() *cobra.Command {
	root := &cobra.Command{Use: "hp", Short: "root command", Long: "Root description.\n.It starts with a dot\n'and a quote"}
	root.PersistentFlags().String("config", "", "config\nfile")
	alpha := &cobra.Command{
		Use:     "beta [OPTIONS] ARG | OTHER",
		Aliases: []string{"b", "beta-alias"},
		Short:   "Beta\ncommand",
		Long:    "Beta description.\n",
	}
	alpha.Flags().BoolP("all", "a", false, "show\nall")
	alpha.Flags().StringP("file", "f", "", "input file")
	hidden := &cobra.Command{Use: "hidden", Hidden: true}
	group := &cobra.Command{Use: "group", Short: "Group\tcommand"}
	group.AddCommand(&cobra.Command{Use: "sub", Short: "Subcommand"})
	empty := &cobra.Command{Use: "empty"}
	root.AddCommand(group, empty, hidden, alpha)
	return root
}

func TestVisibleFlagsFormatsAndSkipsHidden(t *testing.T) {
	set := pflag.NewFlagSet("test", pflag.ContinueOnError)
	set.BoolP("verbose", "v", false, "enable verbose output")
	set.StringP("file", "f", "", "input file")
	set.Bool("hidden", false, "hidden flag")
	if err := set.MarkHidden("hidden"); err != nil {
		t.Fatal(err)
	}
	flags := visibleFlags(set)
	if len(flags) != 2 {
		t.Fatalf("flags = %+v", flags)
	}
	if flags[0].name != "-f, --file string" || flags[1].name != "-v, --verbose" {
		t.Fatalf("flag names = %+v", flags)
	}
}

func TestSortedCommandsOrderingAndHidden(t *testing.T) {
	root := testCommandTree()
	children := sortedCommands(root)
	names := make([]string, 0, len(children))
	for _, child := range children {
		names = append(names, child.Name())
	}
	if got := strings.Join(names, ","); got != "beta,empty,group" {
		t.Fatalf("sorted children = %q", got)
	}
}

func TestRenderMarkdown(t *testing.T) {
	markdown := renderMarkdown(testCommandTree(), "hp")
	for _, want := range []string{
		"# 📚 CLI Reference",
		"## 🌍 Global Flags",
		"- `--config string` — config file",
		"## 🧭 Commands",
		"- `hp beta [OPTIONS] ARG | OTHER` (aliases: b, beta-alias) — Beta command; flags: `-a, --all` show all; `-f, --file string` input file",
		"- `hp empty`",
		"### 🧩 `hp group` — Group command",
		"- `hp group sub` — Subcommand",
	} {
		if !strings.Contains(markdown, want) {
			t.Errorf("markdown missing %q:\n%s", want, markdown)
		}
	}
	if strings.Contains(markdown, "hidden") {
		t.Errorf("markdown contains hidden command:\n%s", markdown)
	}
}

func TestRenderMarkdownWithoutGlobalFlags(t *testing.T) {
	root := &cobra.Command{Use: "bare"}
	markdown := renderMarkdown(root, "bare")
	if !strings.Contains(markdown, "None.\n") {
		t.Fatalf("markdown = %s", markdown)
	}
}

func TestRenderManPages(t *testing.T) {
	pages := renderManPages(testCommandTree(), "hp")
	if len(pages) != 5 {
		t.Fatalf("pages = %d", len(pages))
	}
	for _, name := range []string{"hp.1", "hp-beta.1", "hp-empty.1", "hp-group.1", "hp-group-sub.1"} {
		if _, ok := pages[name]; !ok {
			t.Errorf("missing page %s", name)
		}
	}
	root := pages["hp.1"]
	for _, want := range []string{
		".TH HP 1",
		".SH SYNOPSIS\n.B hp [command]",
		".SH OPTIONS",
		"\\&.It starts with a dot",
		".SH COMMANDS",
		".B beta",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("root page missing %q:\n%s", want, root)
		}
	}
	beta := pages["hp-beta.1"]
	if !strings.Contains(beta, ".SH SEE ALSO\n.BR hp (1)") || !strings.Contains(beta, ".B hp beta [OPTIONS] ARG | OTHER") {
		t.Errorf("beta page = %s", beta)
	}
	if !strings.Contains(pages["hp-empty.1"], "hp-empty \\- hp empty") {
		t.Errorf("empty page = %s", pages["hp-empty.1"])
	}
}

func TestRoffText(t *testing.T) {
	if got := roffText(""); got != "" {
		t.Fatalf("empty = %q", got)
	}
	got := roffText(".dot\n'quote\nplain\n")
	want := "\\&.dot\n\\&'quote\nplain"
	if got != want {
		t.Fatalf("roffText = %q, want %q", got, want)
	}
}
