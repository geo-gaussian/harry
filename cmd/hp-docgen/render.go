package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type docFlag struct {
	name  string
	usage string
}

func visibleFlags(set *pflag.FlagSet) []docFlag {
	flags := make([]docFlag, 0)
	set.VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden {
			return
		}
		name := "--" + flag.Name
		if flag.Shorthand != "" {
			name = "-" + flag.Shorthand + ", " + name
		}
		if flag.Value.Type() != "bool" {
			name += " " + flag.Value.Type()
		}
		flags = append(flags, docFlag{name: name, usage: flag.Usage})
	})
	return flags
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func sortedCommands(cmd *cobra.Command) []*cobra.Command {
	children := make([]*cobra.Command, 0, len(cmd.Commands()))
	for _, child := range cmd.Commands() {
		if child.Hidden {
			continue
		}
		children = append(children, child)
	}
	sort.Slice(children, func(i, j int) bool {
		return children[i].Name() < children[j].Name()
	})
	return children
}

func renderMarkdown(root *cobra.Command, binary string) string {
	var builder strings.Builder
	builder.WriteString("# 📚 CLI Reference\n\n")
	builder.WriteString("This reference is generated from the Cobra command tree by `make docs`. " +
		"Do not edit it by hand;\n")
	builder.WriteString("update the command definitions and run `make docs`. Commands and flags registered as\n")
	builder.WriteString("placeholders for later phases remain visible here and fail explicitly before mutation;\n")
	builder.WriteString("the [Docker compatibility](./docker-compatibility.md) reference records verified status.\n\n")
	builder.WriteString("## 🌍 Global Flags\n\n")
	flags := visibleFlags(root.PersistentFlags())
	if len(flags) == 0 {
		builder.WriteString("None.\n")
	} else {
		for _, flag := range flags {
			fmt.Fprintf(&builder, "- `%s` — %s\n", flag.name, oneLine(flag.usage))
		}
	}
	builder.WriteString("\n## 🧭 Commands\n\n")
	children := sortedCommands(root)
	writeCommandList(&builder, children, binary)
	for _, child := range children {
		subcommands := sortedCommands(child)
		if len(subcommands) == 0 {
			continue
		}
		fmt.Fprintf(&builder, "\n### 🧩 `%s %s` — %s\n\n", binary, child.Name(), oneLine(child.Short))
		writeCommandList(&builder, subcommands, binary+" "+child.Name())
	}
	return builder.String()
}

func writeCommandList(builder *strings.Builder, commands []*cobra.Command, parent string) {
	for _, cmd := range commands {
		fmt.Fprintf(builder, "- `%s %s`", parent, oneLine(cmd.Use))
		if len(cmd.Aliases) > 0 {
			fmt.Fprintf(builder, " (aliases: %s)", oneLine(strings.Join(cmd.Aliases, ", ")))
		}
		if cmd.Short != "" {
			fmt.Fprintf(builder, " — %s", oneLine(cmd.Short))
		}
		flags := visibleFlags(cmd.NonInheritedFlags())
		if len(flags) > 0 {
			builder.WriteString("; flags:")
			for index, flag := range flags {
				if index > 0 {
					builder.WriteString(";")
				}
				fmt.Fprintf(builder, " `%s` %s", flag.name, oneLine(flag.usage))
			}
		}
		builder.WriteString("\n")
	}
}

func renderManPages(root *cobra.Command, binary string) map[string]string {
	pages := make(map[string]string)
	collectManPages(root, binary, binary, pages)
	return pages
}

func collectManPages(cmd *cobra.Command, binary, path string, pages map[string]string) {
	pageName := strings.ReplaceAll(path, " ", "-")
	pages[pageName+".1"] = renderManPage(cmd, binary, path, pageName)
	for _, child := range sortedCommands(cmd) {
		collectManPages(child, binary, path+" "+child.Name(), pages)
	}
}

func renderManPage(cmd *cobra.Command, binary, path, pageName string) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, ".TH %s 1 \"\" \"harry\" \"User Commands\"\n", strings.ToUpper(pageName))
	builder.WriteString(".SH NAME\n")
	short := oneLine(cmd.Short)
	if short == "" {
		short = path
	}
	fmt.Fprintf(&builder, "%s \\- %s\n", pageName, roffText(short))
	builder.WriteString(".SH SYNOPSIS\n")
	synopsis := path
	if path == binary {
		synopsis += " [command]"
	} else {
		synopsis += strings.TrimPrefix(cmd.Use, cmd.Name())
	}
	fmt.Fprintf(&builder, ".B %s\n", roffText(oneLine(synopsis)))
	builder.WriteString(".SH DESCRIPTION\n")
	description := cmd.Long
	if description == "" {
		description = short
	}
	fmt.Fprintf(&builder, "%s\n", roffText(description))
	flags := visibleFlags(cmd.NonInheritedFlags())
	if len(flags) > 0 {
		builder.WriteString(".SH OPTIONS\n")
		for _, flag := range flags {
			builder.WriteString(".TP\n")
			fmt.Fprintf(&builder, ".B %s\n", roffText(flag.name))
			fmt.Fprintf(&builder, "%s\n", roffText(flag.usage))
		}
	}
	children := sortedCommands(cmd)
	if len(children) > 0 {
		builder.WriteString(".SH COMMANDS\n")
		for _, child := range children {
			builder.WriteString(".TP\n")
			fmt.Fprintf(&builder, ".B %s\n", roffText(child.Name()))
			fmt.Fprintf(&builder, "%s\n", roffText(oneLine(child.Short)))
		}
	}
	if path != binary {
		builder.WriteString(".SH SEE ALSO\n.BR harry (1)\n")
	}
	return builder.String()
}

func roffText(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for index, line := range lines {
		if strings.HasPrefix(line, ".") || strings.HasPrefix(line, "'") {
			lines[index] = `\&` + line
		}
	}
	return strings.Join(lines, "\n")
}
