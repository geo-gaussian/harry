package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrLegacyState reports legacy v0.2.0 state paths, ownership or permissions
// that require explicit migration before the store can be used.
var ErrLegacyState = errors.New("legacy v0.2.0 state requires migration")

const stateMigrationGuide = "docs/migration-v0.2-to-v0.3.md"

var (
	stateOwnedByUser = ownedByCurrentUser
	stateLstat       = os.Lstat
	stateReadFile    = os.ReadFile
)

func isLegacyStateDir(path string) bool {
	clean := filepath.Clean(path)
	for _, legacy := range []string{"/var/db/harry", "/var/log/harry"} {
		if clean == legacy || strings.HasPrefix(clean, legacy+"/") {
			return true
		}
	}
	return false
}

func (s *FileStore) validatePrivatePath(target string) error {
	if _, ok := s.fs.(osFileSystem); !ok {
		return nil
	}
	if isLegacyStateDir(s.dir) {
		return fmt.Errorf(
			"%w: legacy state directory %s is not supported; "+
				"move state to a user-private path under ~/.harry/state; see %s",
			ErrLegacyState, s.dir, stateMigrationGuide,
		)
	}
	info, err := stateLstat(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspecting state directory %s: %w", s.dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: state directory %s must be a real directory; see %s",
			ErrLegacyState, s.dir, stateMigrationGuide)
	}
	if !stateOwnedByUser(info) {
		return fmt.Errorf("%w: state directory %s is owned by another user; back it up and move it as described in %s",
			ErrLegacyState, s.dir, stateMigrationGuide)
	}
	if target == "" {
		return nil
	}
	fileInfo, err := stateLstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspecting state file %s: %w", target, err)
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
		return fmt.Errorf("reading state file %s: %w: state file must be a regular file; see %s",
			target, ErrLegacyState, stateMigrationGuide)
	}
	if !stateOwnedByUser(fileInfo) {
		return fmt.Errorf("%w: state file %s is owned by another user; back it up and remove it as described in %s",
			ErrLegacyState, target, stateMigrationGuide)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		return fmt.Errorf("%w: state file %s must have mode 0600 (found %04o); see %s",
			ErrLegacyState, target, fileInfo.Mode().Perm(), stateMigrationGuide)
	}
	return nil
}
