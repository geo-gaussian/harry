package jailfile

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

var buildFileOrder = []string{"Jailfile", "Potfile", "Potionfile", "Dockerfile"}

// ErrModeConflict reports mutually exclusive strict mode flags.
var ErrModeConflict = errors.New("--strict-docker-mode and --strict-bsd-mode cannot be combined")

// ValidateFlags rejects mutually exclusive strict profile flags before any
// file-system read or mutation.
func ValidateFlags(strictDocker, strictBSD bool) error {
	if strictDocker && strictBSD {
		return ErrModeConflict
	}
	return nil
}

// ResolveMode applies strict flag overrides or classifies name.
func ResolveMode(name string, strictDocker, strictBSD bool) (Mode, error) {
	if err := ValidateFlags(strictDocker, strictBSD); err != nil {
		return "", err
	}
	return modeForFlags(name, strictDocker, strictBSD), nil
}

func modeForFlags(name string, strictDocker, strictBSD bool) Mode {
	if strictDocker {
		return ModeDocker
	}
	if strictBSD {
		return ModeBSD
	}
	return ClassifyMode(name)
}

// ClassifyMode selects strict Docker mode for Dockerfile-family names and BSD
// mode for the Jailfile family, suffixes and unknown names.
func ClassifyMode(name string) Mode {
	base := asciiLower(filepath.Base(name))
	if base == "dockerfile" ||
		strings.HasSuffix(base, ".docker") ||
		strings.HasSuffix(base, ".dockerfiles") ||
		strings.HasSuffix(base, ".dockerfile") {
		return ModeDocker
	}
	return ModeBSD
}

// Discover resolves an explicit -f file or scans one directory for the first
// deterministic build-file candidate. The working directory is the base for
// relative explicit paths; ContextDir is scanned when no explicit path is set.
func Discover(directory Directory, workingDir string, options DiscoveryOptions) (Selection, error) {
	if err := ValidateFlags(options.StrictDocker, options.StrictBSD); err != nil {
		return Selection{}, fmt.Errorf("discovering build file: %w", err)
	}
	if options.FileSet {
		path, err := resolveExplicitPath(workingDir, options.FilePath)
		if err != nil {
			return Selection{}, err
		}
		if err := verifyExplicitFile(directory, path); err != nil {
			return Selection{}, err
		}
		return Selection{
			Path: path,
			Mode: modeForFlags(filepath.Base(path), options.StrictDocker, options.StrictBSD),
		}, nil
	}

	contextDir := options.ContextDir
	if contextDir == "" {
		contextDir = "."
	}
	entries, err := directory.ReadDir(contextDir)
	if err != nil {
		return Selection{}, fmt.Errorf("discovering build file in %s: %w", contextDir, err)
	}
	groups := make(map[string][]string, len(buildFileOrder))
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		for _, logical := range buildFileOrder {
			if asciiEqualFold(entry.Name, logical) {
				groups[logical] = append(groups[logical], entry.Name)
				break
			}
		}
	}
	for _, logical := range buildFileOrder {
		matches := groups[logical]
		if len(matches) == 0 {
			continue
		}
		sort.Strings(matches)
		chosen := matches[0]
		for _, match := range matches {
			if match == logical {
				chosen = match
				break
			}
		}
		selection := Selection{
			Path: filepath.Join(contextDir, chosen),
			Mode: modeForFlags(chosen, options.StrictDocker, options.StrictBSD),
		}
		if len(matches) > 1 {
			selection.Cases = append([]string(nil), matches...)
			selection.Warnings = append(selection.Warnings, Warning{
				Directive: logical,
				Message: fmt.Sprintf("multiple case variants found: %s; using %s",
					strings.Join(matches, ", "), chosen),
			})
		}
		return selection, nil
	}
	return Selection{}, fmt.Errorf("no build file found in %s; searched for %s",
		contextDir, strings.Join(buildFileOrder, ", "))
}

// FormatSelection renders the stable selected-path and mode line for build output.
func FormatSelection(selection Selection) string {
	return fmt.Sprintf("using %s (%s mode)", selection.Path, selection.Mode)
}

func resolveExplicitPath(workingDir, filePath string) (string, error) {
	if filePath == "" {
		return "", fmt.Errorf("explicit build file path is empty")
	}
	if !filepath.IsAbs(filePath) {
		if workingDir == "" {
			workingDir = "."
		}
		filePath = filepath.Join(workingDir, filePath)
	}
	return filepath.Clean(filePath), nil
}

func verifyExplicitFile(directory Directory, path string) error {
	parent := filepath.Dir(path)
	base := filepath.Base(path)
	entries, err := directory.ReadDir(parent)
	if err != nil {
		return fmt.Errorf("reading build file directory %s: %w", parent, err)
	}
	found := false
	for _, entry := range entries {
		if entry.Name != base {
			continue
		}
		found = true
		if entry.IsDir {
			return fmt.Errorf("build file %s is not a regular file", path)
		}
		break
	}
	if !found {
		return fmt.Errorf("build file %s does not exist", path)
	}
	if _, err := directory.ReadFile(path); err != nil {
		return fmt.Errorf("reading build file %s: %w", path, err)
	}
	return nil
}

func asciiLower(value string) string {
	bytes := []byte(value)
	for index, ch := range bytes {
		if ch >= 'A' && ch <= 'Z' {
			bytes[index] = ch + ('a' - 'A')
		}
	}
	return string(bytes)
}

func asciiEqualFold(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := 0; index < len(left); index++ {
		a, b := asciiLowerByte(left[index]), asciiLowerByte(right[index])
		if a != b {
			return false
		}
	}
	return true
}

func asciiLowerByte(ch byte) byte {
	if ch >= 'A' && ch <= 'Z' {
		return ch + ('a' - 'A')
	}
	return ch
}
