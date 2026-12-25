package command

import (
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestVersionBuildVariableDefaults(t *testing.T) {
	for name, value := range map[string]string{
		"Version":   Version,
		"Commit":    Commit,
		"BuildDate": BuildDate,
	} {
		if value == "" {
			t.Errorf("build variable %s should not be empty", name)
		}
	}
}

func TestVersionCommandUse(t *testing.T) {
	if !strings.HasPrefix(versionCommand.Use, "version") {
		t.Errorf("versionCommand.Use = %q, want prefix 'version'", versionCommand.Use)
	}
}

func TestVersionCommandShortDescription(t *testing.T) {
	if versionCommand.Short == "" {
		t.Error("versionCommand.Short should not be empty")
	}
}

func TestVersionCommandHasShortFlag(t *testing.T) {
	if !hasFlag(versionCommand, "short") {
		t.Error("--short flag not registered on versionCommand")
	}
}

func captureStdout(t *testing.T, run func()) string {
	t.Helper()

	old := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	os.Stdout = writer
	t.Cleanup(func() {
		os.Stdout = old
	})

	run()

	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close reader: %v", err)
	}
	return string(output)
}

func TestVersionCommandPrintsShortVersion(t *testing.T) {
	old, err := versionCommand.Flags().GetBool("short")
	if err != nil {
		t.Fatalf("read short flag: %v", err)
	}
	t.Cleanup(func() {
		_ = versionCommand.Flags().Set("short", strconv.FormatBool(old))
	})
	if err := versionCommand.Flags().Set("short", "true"); err != nil {
		t.Fatalf("set short flag: %v", err)
	}

	output := captureStdout(t, func() {
		versionCommand.Run(versionCommand, nil)
	})

	if got := strings.TrimSpace(output); got != Version {
		t.Errorf("short output = %q, want %q", got, Version)
	}
}

func TestVersionCommandPrintsFullVersion(t *testing.T) {
	old, err := versionCommand.Flags().GetBool("short")
	if err != nil {
		t.Fatalf("read short flag: %v", err)
	}
	t.Cleanup(func() {
		_ = versionCommand.Flags().Set("short", strconv.FormatBool(old))
	})
	if err := versionCommand.Flags().Set("short", "false"); err != nil {
		t.Fatalf("set short flag: %v", err)
	}

	output := captureStdout(t, func() {
		versionCommand.Run(versionCommand, nil)
	})

	for _, want := range []string{
		"harry:",
		"Version:      " + Version,
		"Go version:   " + runtime.Version(),
		"OS/Arch:      " + runtime.GOOS + "/" + runtime.GOARCH,
	} {
		if !strings.Contains(output, want) {
			t.Errorf("full output %q missing %q", output, want)
		}
	}
}
