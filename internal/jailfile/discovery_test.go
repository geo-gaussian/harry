package jailfile

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverExplicitFile(t *testing.T) {
	files := &fakeDirectory{
		entries: map[string][]Entry{
			"ctx": {{Name: "Dockerfile"}},
		},
		files: map[string][]byte{
			filepath.Join("ctx", "Dockerfile"): []byte("FROM freebsd:14.5-RELEASE\n"),
		},
	}
	selection, err := Discover(files, "ctx", DiscoveryOptions{
		FileSet:  true,
		FilePath: "Dockerfile",
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if selection.Path != filepath.Join("ctx", "Dockerfile") || selection.Mode != ModeDocker {
		t.Errorf("selection = %+v", selection)
	}
	if len(selection.Cases) != 0 || len(selection.Warnings) != 0 {
		t.Errorf("unexpected explicit metadata: %+v", selection)
	}

	absDir := t.TempDir()
	absPath := filepath.Join(absDir, "Jailfile")
	files = &fakeDirectory{
		entries: map[string][]Entry{absDir: {{Name: "Jailfile"}}},
		files:   map[string][]byte{absPath: []byte("FROM x:1\n")},
	}
	selection, err = Discover(files, "", DiscoveryOptions{FileSet: true, FilePath: absPath})
	if err != nil || selection.Path != absPath || selection.Mode != ModeBSD {
		t.Fatalf("absolute selection = %+v, %v", selection, err)
	}
}

func TestDiscoverExplicitFileOverridesAndErrors(t *testing.T) {
	files := &fakeDirectory{
		entries: map[string][]Entry{".": {{Name: "Jailfile"}, {Name: "Dockerfile"}}},
		files:   map[string][]byte{"Jailfile": []byte("FROM x:1\n"), "Dockerfile": []byte("FROM x:1\n")},
	}
	mode, err := ResolveMode("Jailfile", true, false)
	if err != nil || mode != ModeDocker {
		t.Errorf("strict Docker override = %q, %v", mode, err)
	}
	mode, err = ResolveMode("Dockerfile", false, true)
	if err != nil || mode != ModeBSD {
		t.Errorf("strict BSD override = %q, %v", mode, err)
	}

	cases := []struct {
		name    string
		files   *fakeDirectory
		working string
		options DiscoveryOptions
		wantErr string
	}{
		{
			name:    "empty path",
			files:   files,
			options: DiscoveryOptions{FileSet: true},
			wantErr: "empty",
		},
		{
			name:    "missing file no fallback",
			files:   files,
			options: DiscoveryOptions{FileSet: true, FilePath: "MissingFile"},
			wantErr: "does not exist",
		},
		{
			name: "directory is not regular",
			files: &fakeDirectory{
				entries: map[string][]Entry{".": {{Name: "Dockerfile", IsDir: true}}},
			},
			options: DiscoveryOptions{FileSet: true, FilePath: "Dockerfile"},
			wantErr: "not a regular file",
		},
		{
			name: "read error",
			files: &fakeDirectory{
				entries: map[string][]Entry{".": {{Name: "Dockerfile"}}},
				files:   map[string][]byte{"Dockerfile": []byte("data")},
				fileErr: errors.New("permission denied"),
			},
			options: DiscoveryOptions{FileSet: true, FilePath: "Dockerfile"},
			wantErr: "reading build file",
		},
		{
			name: "directory read error",
			files: &fakeDirectory{
				dirErr: errors.New("io error"),
			},
			options: DiscoveryOptions{FileSet: true, FilePath: "Dockerfile"},
			wantErr: "reading build file directory",
		},
		{
			name:    "mode conflict",
			files:   files,
			options: DiscoveryOptions{FileSet: true, FilePath: "Dockerfile", StrictDocker: true, StrictBSD: true},
			wantErr: "cannot be combined",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Discover(testCase.files, testCase.working, testCase.options)
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("Discover error = %v, want %q", err, testCase.wantErr)
			}
		})
	}
	if _, err := Discover(files, "", DiscoveryOptions{StrictDocker: true, StrictBSD: true}); !errors.Is(err, ErrModeConflict) {
		t.Errorf("mode conflict error = %v, want ErrModeConflict", err)
	}
}

func TestDiscoverAutoPrecedenceAndModes(t *testing.T) {
	cases := []struct {
		name     string
		entries  []Entry
		options  DiscoveryOptions
		wantPath string
		wantMode Mode
	}{
		{
			name:     "jailfile wins",
			entries:  []Entry{{Name: "Dockerfile"}, {Name: "Potfile"}, {Name: "Potionfile"}, {Name: "Jailfile"}},
			wantPath: "ctx/Jailfile",
			wantMode: ModeBSD,
		},
		{
			name:     "potfile next",
			entries:  []Entry{{Name: "Dockerfile"}, {Name: "Potfile"}, {Name: "Potionfile"}},
			wantPath: "ctx/Potfile",
			wantMode: ModeBSD,
		},
		{
			name:     "potionfile next",
			entries:  []Entry{{Name: "Dockerfile"}, {Name: "Potionfile"}},
			wantPath: "ctx/Potionfile",
			wantMode: ModeBSD,
		},
		{
			name:     "dockerfile last",
			entries:  []Entry{{Name: "Dockerfile"}},
			wantPath: "ctx/Dockerfile",
			wantMode: ModeDocker,
		},
		{
			name:     "docker suffix",
			entries:  []Entry{{Name: "Dockerfile"}, {Name: "app.docker"}},
			wantPath: "ctx/Dockerfile",
			wantMode: ModeDocker,
		},
		{
			name:     "strict override BSD",
			entries:  []Entry{{Name: "Dockerfile"}},
			options:  DiscoveryOptions{StrictBSD: true},
			wantPath: "ctx/Dockerfile",
			wantMode: ModeBSD,
		},
		{
			name:     "strict override Docker",
			entries:  []Entry{{Name: "Jailfile"}},
			options:  DiscoveryOptions{StrictDocker: true},
			wantPath: "ctx/Jailfile",
			wantMode: ModeDocker,
		},
		{
			name:     "directories ignored",
			entries:  []Entry{{Name: "Jailfile", IsDir: true}, {Name: "unrelated"}},
			wantPath: "",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := &fakeDirectory{entries: map[string][]Entry{"ctx": testCase.entries}}
			options := testCase.options
			options.ContextDir = "ctx"
			selection, err := Discover(dir, "", options)
			if testCase.wantPath == "" {
				if err == nil || !strings.Contains(err.Error(), "Jailfile, Potfile, Potionfile, Dockerfile") {
					t.Fatalf("Discovery error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Discover error: %v", err)
			}
			if selection.Path != filepath.FromSlash(testCase.wantPath) || selection.Mode != testCase.wantMode {
				t.Errorf("selection = %+v, want %s (%s)", selection, testCase.wantPath, testCase.wantMode)
			}
		})
	}

	// Explicit -f never falls back to auto-discovery.
	files := &fakeDirectory{
		entries: map[string][]Entry{".": {{Name: "Jailfile"}}},
		files:   map[string][]byte{"Jailfile": []byte("FROM x:1\n")},
	}
	if _, err := Discover(files, "", DiscoveryOptions{FileSet: true, FilePath: "Dockerfile"}); err == nil ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing explicit file error = %v", err)
	}
}

func TestDiscoverCaseVariantsAndWarnings(t *testing.T) {
	dir := &fakeDirectory{
		entries: map[string][]Entry{
			"ctx": {
				{Name: "jailfile"},
				{Name: "JAILFILE"},
				{Name: "Jailfile"},
				{Name: "Dockerfile"},
			},
		},
	}
	selection, err := Discover(dir, "", DiscoveryOptions{ContextDir: "ctx"})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if selection.Path != filepath.FromSlash("ctx/Jailfile") || selection.Mode != ModeBSD {
		t.Errorf("canonical selection = %+v", selection)
	}
	wantCases := []string{"JAILFILE", "Jailfile", "jailfile"}
	if strings.Join(selection.Cases, ",") != strings.Join(wantCases, ",") {
		t.Errorf("Cases = %v, want %v", selection.Cases, wantCases)
	}
	if len(selection.Warnings) != 1 || selection.Warnings[0].Directive != "Jailfile" {
		t.Fatalf("Warnings = %+v", selection.Warnings)
	}
	for _, want := range []string{"JAILFILE", "Jailfile", "jailfile", "using Jailfile"} {
		if !strings.Contains(selection.Warnings[0].Message, want) {
			t.Errorf("warning %q missing %q", selection.Warnings[0].Message, want)
		}
	}

	noCanonical := &fakeDirectory{
		entries: map[string][]Entry{
			"ctx": {{Name: "jailfile"}, {Name: "JAILFILE"}},
		},
	}
	selection, err = Discover(noCanonical, "", DiscoveryOptions{ContextDir: "ctx"})
	if err != nil {
		t.Fatalf("Discover no-canonical error: %v", err)
	}
	if selection.Path != filepath.FromSlash("ctx/JAILFILE") {
		t.Errorf("byte-lexical selection = %q", selection.Path)
	}
	if len(selection.Cases) != 2 || len(selection.Warnings) != 1 {
		t.Errorf("selection = %+v", selection)
	}
}

func TestDiscoverContextDefaultAndErrors(t *testing.T) {
	dir := &fakeDirectory{entries: map[string][]Entry{".": {{Name: "Dockerfile"}}}}
	selection, err := Discover(dir, "", DiscoveryOptions{})
	if err != nil || selection.Path != "Dockerfile" || selection.Mode != ModeDocker {
		t.Fatalf("default context selection = %+v, %v", selection, err)
	}
	dir.dirErr = errors.New("list failed")
	if _, err := Discover(dir, "", DiscoveryOptions{ContextDir: "ctx"}); err == nil ||
		!strings.Contains(err.Error(), "list failed") {
		t.Fatalf("ReadDir error = %v", err)
	}
}

func TestClassifyModeRunSelectionAndFormat(t *testing.T) {
	cases := map[string]Mode{
		"Dockerfile":      ModeDocker,
		"DOCKERFILE":      ModeDocker,
		"app.docker":      ModeDocker,
		"app.DockerFiles": ModeDocker,
		"app.dockerfile":  ModeDocker,
		"Jailfile":        ModeBSD,
		"jailfile":        ModeBSD,
		"Potfile":         ModeBSD,
		"Potionfile":      ModeBSD,
		"app.jail":        ModeBSD,
		"app.pot":         ModeBSD,
		"app.potion":      ModeBSD,
		"app.jailfile":    ModeBSD,
		"app.potfile":     ModeBSD,
		"app.potionfile":  ModeBSD,
		"custom":          ModeBSD,
		"custom.txt":      ModeBSD,
		"dir/Dockerfile":  ModeDocker,
	}
	for name, want := range cases {
		if got := ClassifyMode(name); got != want {
			t.Errorf("ClassifyMode(%q) = %q, want %q", name, got, want)
		}
	}
	if err := ValidateFlags(true, true); !errors.Is(err, ErrModeConflict) {
		t.Errorf("ValidateFlags conflict = %v", err)
	}
	if _, err := ResolveMode("Jailfile", true, true); !errors.Is(err, ErrModeConflict) {
		t.Errorf("ResolveMode conflict = %v", err)
	}
	if err := ValidateFlags(false, false); err != nil {
		t.Errorf("ValidateFlags ok error = %v", err)
	}
	selection := Selection{Path: "ctx/App.docker", Mode: ModeDocker}
	if got := FormatSelection(selection); got != "using ctx/App.docker (docker mode)" {
		t.Errorf("FormatSelection = %q", got)
	}
	if !asciiEqualFold("AbC", "aBc") || asciiEqualFold("AbC", "aBd") || asciiEqualFold("A", "AA") {
		t.Error("asciiEqualFold behaviour is wrong")
	}
	if asciiLower("AbC-123") != "abc-123" {
		t.Error("asciiLower did not fold ASCII uppercase")
	}
}
