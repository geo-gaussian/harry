package command

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

type fakeInitEntry struct {
	name string
}

func (e fakeInitEntry) Name() string               { return e.name }
func (e fakeInitEntry) IsDir() bool                { return false }
func (e fakeInitEntry) Type() fs.FileMode          { return 0 }
func (e fakeInitEntry) Info() (fs.FileInfo, error) { return nil, nil }

func resetInitSeams(t *testing.T) {
	t.Helper()
	oldWorkingDir := initWorkingDir
	oldReadDir := initReadDir
	oldWriteFile := initWriteFile
	t.Cleanup(func() {
		initWorkingDir = oldWorkingDir
		initReadDir = oldReadDir
		initWriteFile = oldWriteFile
	})
}

func runInitCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	command := newInitCommand()
	buffer := &bytes.Buffer{}
	command.SetOut(buffer)
	command.SetErr(buffer)
	command.SetArgs(args)
	err := command.Execute()
	return buffer.String(), err
}

func TestInitCommandRegistrationAndFlags(t *testing.T) {
	if !hasSubcommand(rootCommand, "init") {
		t.Fatal("init is not registered on the root command")
	}
	if !hasFlag(initCommand, "force") {
		t.Error("--force is not registered on init")
	}
	rootPreRunState := func() error {
		resetRootState(t)
		isRoot = func() bool { return false }
		return rootPreRun(initCommand, nil)
	}
	if err := rootPreRunState(); err != nil {
		t.Errorf("init requires root: %v", err)
	}
	if _, err := runInitCommand(t, "extra"); err == nil {
		t.Error("init accepted a positional argument")
	}
	if _, err := runInitCommand(t, "--bogus"); err == nil {
		t.Error("init accepted an unknown option")
	}
}

func TestInitWritesStarterAndGuidance(t *testing.T) {
	resetInitSeams(t)
	dir := t.TempDir()
	initWorkingDir = func() (string, error) { return dir, nil }

	output, err := runInitCommand(t)
	if err != nil {
		t.Fatalf("init error: %v", err)
	}
	for _, want := range []string{
		"wrote Jailfile\n",
		"next: hp build -t <repository>:<tag> .\n",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output %q missing %q", output, want)
		}
	}
	written, err := os.ReadFile(filepath.Join(dir, "Jailfile"))
	if err != nil {
		t.Fatalf("read Jailfile: %v", err)
	}
	if string(written) != string(starterJailfile) {
		t.Errorf("written Jailfile does not match the embedded starter")
	}
	for _, directive := range []string{
		"FROM", "ENV", "RUN", "COPY", "ADD", "EXPOSE", "WORKDIR", "USER",
		"SHELL", "LABEL", "MAINTAINER", "ENTRYPOINT", "CMD",
		"--chown", "--chmod", "--exclude", "hp build -t <repository>:<tag> .",
	} {
		if !strings.Contains(string(written), directive) {
			t.Errorf("starter Jailfile missing %q", directive)
		}
	}
	if _, err := jailfile.Parse(written, jailfile.ModeBSD); err != nil {
		t.Errorf("starter Jailfile does not parse in BSD mode: %v", err)
	}
}

func TestInitRefusesAndReplacesCaseVariants(t *testing.T) {
	for _, variant := range []string{"Jailfile", "jailfile", "JailFile", "JAILFILE"} {
		t.Run(variant, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, variant)
			if err := os.WriteFile(path, []byte("keep\n"), 0o644); err != nil {
				t.Fatalf("write variant: %v", err)
			}
			if _, err := writeStarterJailfile(dir, false); err == nil ||
				!strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), variant) {
				t.Fatalf("refusal error = %v, want --force and %s", err, variant)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "keep\n" {
				t.Fatalf("variant changed after refusal: %q, %v", data, err)
			}
			name, err := writeStarterJailfile(dir, true)
			if err != nil {
				t.Fatalf("forced init error: %v", err)
			}
			if name != variant {
				t.Errorf("forced target = %q, want %q", name, variant)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != string(starterJailfile) {
				t.Errorf("variant not replaced: %q, %v", data, err)
			}
		})
	}
}

func TestInitForcePrefersCanonicalJailfile(t *testing.T) {
	resetInitSeams(t)
	initReadDir = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{
			fakeInitEntry{name: "jailfile"},
			fakeInitEntry{name: "Jailfile"},
		}, nil
	}
	written := ""
	initWriteFile = func(path string, _ []byte, _ os.FileMode) error {
		written = path
		return nil
	}
	name, err := writeStarterJailfile("/context", true)
	if err != nil || name != "Jailfile" {
		t.Fatalf("writeStarterJailfile = %q, %v; want Jailfile", name, err)
	}
	if written != filepath.Join("/context", "Jailfile") {
		t.Errorf("written target = %q, want canonical Jailfile", written)
	}
}

func TestInitErrors(t *testing.T) {
	t.Run("working directory error", func(t *testing.T) {
		resetInitSeams(t)
		initWorkingDir = func() (string, error) { return "", errors.New("getwd failed") }
		if _, err := runInitCommand(t); err == nil || !strings.Contains(err.Error(), "getwd failed") {
			t.Fatalf("init error = %v", err)
		}
	})
	t.Run("read directory error", func(t *testing.T) {
		_, err := writeStarterJailfile(filepath.Join(t.TempDir(), "missing"), false)
		if err == nil || !strings.Contains(err.Error(), "reading") {
			t.Fatalf("read error = %v", err)
		}
	})
	t.Run("write error", func(t *testing.T) {
		resetInitSeams(t)
		initWriteFile = func(string, []byte, os.FileMode) error { return errors.New("write failed") }
		if _, err := writeStarterJailfile(t.TempDir(), false); err == nil ||
			!strings.Contains(err.Error(), "write failed") {
			t.Fatalf("write error = %v", err)
		}
	})
	t.Run("positional args direct", func(t *testing.T) {
		if err := runInit(initCommand, []string{"extra"}); err == nil {
			t.Fatal("runInit accepted positional arguments")
		}
	})
	t.Run("directory named Jailfile cannot be replaced", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "Jailfile"), 0o755); err != nil {
			t.Fatalf("mkdir Jailfile: %v", err)
		}
		if _, err := writeStarterJailfile(dir, true); err == nil {
			t.Fatal("writeStarterJailfile replaced a directory")
		}
	})
}

func TestASCIIEqualFold(t *testing.T) {
	if !asciiEqualFold("Jailfile", "jailfile") || !asciiEqualFold("JAILFILE", "Jailfile") {
		t.Error("asciiEqualFold missed case-insensitive matches")
	}
	if asciiEqualFold("Jailfile", "Potfile") || asciiEqualFold("A", "AA") {
		t.Error("asciiEqualFold accepted different lengths")
	}
	if asciiEqualFold("A", "B") {
		t.Error("asciiEqualFold accepted a mismatch")
	}
}

func TestInitCommandRefusesAndForcesExistingJailfile(t *testing.T) {
	resetInitSeams(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "Jailfile")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatalf("write existing Jailfile: %v", err)
	}
	initWorkingDir = func() (string, error) { return dir, nil }

	if _, err := runInitCommand(t); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("init error = %v, want overwrite refusal naming --force", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing\n" {
		t.Fatalf("Jailfile changed after refusal: %q, %v", data, err)
	}
	output, err := runInitCommand(t, "--force")
	if err != nil {
		t.Fatalf("forced init error: %v", err)
	}
	if !strings.Contains(output, "wrote Jailfile") {
		t.Errorf("forced output = %q", output)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(starterJailfile) {
		t.Errorf("Jailfile was not replaced: %q, %v", data, err)
	}
}
