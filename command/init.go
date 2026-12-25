package command

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"
)

//go:embed templates/Jailfile
var starterJailfile []byte

var (
	initWorkingDir = os.Getwd
	initReadDir    = os.ReadDir
	initWriteFile  = os.WriteFile
)

func newInitCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "init",
		Short: "Scaffold a starter Jailfile in the current directory",
		Long: `Write a commented starter Jailfile with examples for the supported
Phase 2 instructions and COPY/ADD modifiers, then show the next build command.
Existing Jailfile variants are refused unless --force is given.`,
		Args: cobra.NoArgs,
		RunE: runInit,
	}
	command.Flags().Bool("force", false, "Replace an existing Jailfile or case variant")
	return command
}

var initCommand = newInitCommand()

func runInit(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("init takes no positional arguments")
	}
	force, _ := invoked.Flags().GetBool("force")

	dir, err := initWorkingDir()
	if err != nil {
		return fmt.Errorf("init: finding the current directory: %w", err)
	}
	name, err := writeStarterJailfile(dir, force)
	if err != nil {
		return err
	}
	output := invoked.OutOrStdout()
	fmt.Fprintf(output, "wrote %s\n", name)
	fmt.Fprintln(output, "next: harry build -t <repository>:<tag> .")
	return nil
}

func writeStarterJailfile(dir string, force bool) (string, error) {
	entries, err := initReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("init: reading %s: %w", dir, err)
	}
	matches := make([]string, 0, 1)
	for _, entry := range entries {
		if asciiEqualFold(entry.Name(), "Jailfile") {
			matches = append(matches, entry.Name())
		}
	}
	sort.Strings(matches)
	target := "Jailfile"
	if len(matches) > 0 {
		if !force {
			return "", fmt.Errorf("init: %s already exists; pass --force to replace it", matches[0])
		}
		target = matches[0]
		for _, match := range matches {
			if match == "Jailfile" {
				target = match
				break
			}
		}
	}
	path := filepath.Join(dir, target)
	if err := initWriteFile(path, starterJailfile, 0o644); err != nil {
		return "", fmt.Errorf("init: writing %s: %w", path, err)
	}
	return target, nil
}

func asciiEqualFold(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := 0; index < len(left); index++ {
		a, b := left[index], right[index]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func init() {
	rootCommand.AddCommand(initCommand)
}
