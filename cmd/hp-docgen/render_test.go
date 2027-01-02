package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func testCommandTree() *cobra.Command {
	root := &cobra.Command{
		Use: "harry", Short: "root command",
		Long: "Root description.\n.It starts with a dot\n'and a quote",
	}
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
	markdown := renderMarkdown(testCommandTree(), "harry")
	for _, want := range []string{
		"# 📚 CLI Reference",
		"## 🌍 Global Flags",
		"- `--config string` — config file",
		"## 🧭 Commands",
		"- `harry beta [OPTIONS] ARG | OTHER` (aliases: b, beta-alias) — Beta command; " +
			"flags: `-a, --all` show all; `-f, --file string` input file",
		"- `harry empty`",
		"### 🧩 `harry group` — Group command",
		"- `harry group sub` — Subcommand",
		"## 🧾 Configuration Reference",
		"## 🌐 Virtual Network Reference",
		"## 🧩 Typed Capability Reference",
		"## 📣 Live Build Output Reference",
		"- `harry network create NAME` accepts",
		"`harry build` accepts `--progress auto|plain|tty|rawjson`",
	} {
		if !strings.Contains(markdown, want) {
			t.Errorf("markdown missing %q:\n%s", want, markdown)
		}
	}
	if strings.Contains(markdown, "{{binary}}") {
		t.Errorf("markdown contains an unreplaced binary placeholder:\n%s", markdown)
	}
	if strings.Contains(markdown, "hidden") {
		t.Errorf("markdown contains hidden command:\n%s", markdown)
	}
}

func TestRenderMarkdownWithoutGlobalFlags(t *testing.T) {
	root := &cobra.Command{Use: "bare"}
	markdown := renderMarkdown(root, "bare")
	if !strings.Contains(markdown, "None.\n") ||
		!strings.Contains(markdown, "- `bare network create NAME` accepts") ||
		strings.Contains(markdown, "{{binary}}") {
		t.Fatalf("markdown = %s", markdown)
	}
}

func TestRenderManPages(t *testing.T) {
	pages := renderManPages(testCommandTree(), "harry")
	if len(pages) != 5 {
		t.Fatalf("pages = %d", len(pages))
	}
	for _, name := range []string{"harry.1", "harry-beta.1", "harry-empty.1", "harry-group.1", "harry-group-sub.1"} {
		if _, ok := pages[name]; !ok {
			t.Errorf("missing page %s", name)
		}
	}
	root := pages["harry.1"]
	for _, want := range []string{
		".TH HARRY 1",
		".SH SYNOPSIS\n.B harry [command]",
		".SH OPTIONS",
		"\\&.It starts with a dot",
		".SH COMMANDS",
		".B beta",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("root page missing %q:\n%s", want, root)
		}
	}
	beta := pages["harry-beta.1"]
	if !strings.Contains(beta, ".SH SEE ALSO\n.BR harry (1)") ||
		!strings.Contains(beta, ".B harry beta [OPTIONS] ARG | OTHER") {
		t.Errorf("beta page = %s", beta)
	}
	if !strings.Contains(pages["harry-empty.1"], "harry-empty \\- harry empty") {
		t.Errorf("empty page = %s", pages["harry-empty.1"])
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
