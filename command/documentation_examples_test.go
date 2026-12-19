package command

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/docexamples"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var documentedExampleFiles = []string{
	"README.md",
	"docs/jailfile-reference.md",
	"specs/001-mvp-core/quickstart.md",
	"specs/002-declarative-builds/quickstart.md",
}

func documentedExamples(t *testing.T) []docexamples.Block {
	t.Helper()
	blocks, err := docexamples.Extract("..", documentedExampleFiles...)
	if err != nil {
		t.Fatalf("extracting documented examples: %v", err)
	}
	return blocks
}

func documentedJailfileSource(content string) string {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && !strings.HasPrefix(fields[0], "#") && strings.EqualFold(fields[0], "FROM") {
			return content
		}
	}
	return "FROM freebsd:14.5-RELEASE\n" + content
}

func TestDocumentedJailfileExamplesParse(t *testing.T) {
	count := 0
	for _, block := range documentedExamples(t) {
		if block.Language != "dockerfile" {
			continue
		}
		count++
		source := []byte(documentedJailfileSource(block.Content))
		for _, mode := range []jailfile.Mode{jailfile.ModeDocker, jailfile.ModeBSD} {
			if _, err := jailfile.Parse(source, mode); err != nil {
				t.Errorf("%s:%d: Jailfile example %q fails %s validation: %v",
					block.File, block.Line+1, block.Heading, mode, err)
			}
		}
	}
	if count == 0 {
		t.Fatal("no documented Jailfile examples found")
	}
}

func TestDocumentedCommandExamplesValidate(t *testing.T) {
	count := 0
	for _, block := range documentedExamples(t) {
		if block.Language != "sh" {
			continue
		}
		for offset, line := range documentedLogicalLines(block.Content) {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.HasPrefix(fields[0], "#") || !documentedBinary(fields[0]) {
				continue
			}
			count++
			if err := validateDocumentedCommand(fields[1:]); err != nil {
				t.Errorf("%s:%d: command example in %q (%s): %v",
					block.File, block.Line+1+offset, block.Heading, line, err)
			}
		}
	}
	if count == 0 {
		t.Fatal("no documented hp command examples found")
	}
}

func documentedLogicalLines(content string) []string {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	for index := 0; index < len(lines); index++ {
		text := strings.TrimSpace(lines[index])
		for strings.HasSuffix(text, "\\") && index+1 < len(lines) {
			index++
			text = strings.TrimSuffix(text, "\\") + " " + strings.TrimSpace(lines[index])
		}
		out = append(out, text)
	}
	return out
}

func documentedBinary(token string) bool {
	switch filepath.Base(token) {
	case "hp", "harry", "potter", "harry-potter":
		return true
	default:
		return false
	}
}

func findDocumentedChild(cmd *cobra.Command, name string) *cobra.Command {
	for _, child := range cmd.Commands() {
		if child.Name() == name || child.HasAlias(name) {
			return child
		}
	}
	return nil
}

func findDocumentedFlag(cmd *cobra.Command, long, short string) *pflag.Flag {
	sets := []*pflag.FlagSet{cmd.NonInheritedFlags(), rootCommand.PersistentFlags()}
	for _, set := range sets {
		if long != "" {
			if flag := set.Lookup(long); flag != nil {
				return flag
			}
		}
		if short != "" {
			if flag := set.ShorthandLookup(short); flag != nil {
				return flag
			}
		}
	}
	return nil
}

func validateDocumentedCommand(args []string) error {
	cmd := rootCommand
	index := 0
	for index < len(args) && !strings.HasPrefix(args[index], "-") {
		child := findDocumentedChild(cmd, args[index])
		if child == nil {
			break
		}
		cmd = child
		index++
	}
	if index < len(args) && !strings.HasPrefix(args[index], "-") && cmd.Run == nil && cmd.RunE == nil {
		return fmt.Errorf("unknown command %q", strings.Join(args[:index+1], " "))
	}
	for index < len(args) {
		token := args[index]
		if token == "--" || !strings.HasPrefix(token, "-") {
			break
		}
		if strings.HasPrefix(token, "--") {
			name := strings.TrimPrefix(token, "--")
			value := ""
			if equals := strings.IndexByte(name, '='); equals >= 0 {
				value, name = name[equals+1:], name[:equals]
			}
			flag := findDocumentedFlag(cmd, name, "")
			if flag == nil {
				return fmt.Errorf("unknown flag --%s", name)
			}
			if value == "" && flag.NoOptDefVal == "" {
				index++
				if index >= len(args) {
					return fmt.Errorf("flag --%s needs a value", name)
				}
			}
			index++
			continue
		}
		shorthands := strings.TrimPrefix(token, "-")
		for len(shorthands) > 0 {
			short := shorthands[:1]
			shorthands = shorthands[1:]
			flag := findDocumentedFlag(cmd, "", short)
			if flag == nil {
				return fmt.Errorf("unknown shorthand -%s", short)
			}
			if flag.NoOptDefVal == "" {
				if shorthands == "" {
					index++
					if index >= len(args) {
						return fmt.Errorf("flag -%s needs a value", short)
					}
				}
				shorthands = ""
			}
		}
		index++
	}
	return nil
}
