package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Managed host-file constants shared by host-setup and its adapters.
const (
	DefaultPFConfPath = "/etc/pf.conf"
	ManagedBegin      = "# BEGIN harry-potter"
	ManagedEnd        = "# END harry-potter"
	BackupSuffix      = ".pre-harry-potter"
	TempSuffix        = ".harry-potter.tmp"
)

// Managed-block action values returned by PFConfManager.Plan.
const (
	ActionUnchanged = "unchanged"
	ActionCreate    = "create"
	ActionUpdate    = "update"
)

// ManagedBlock describes a planned managed-file change.
type ManagedBlock struct {
	Path        string
	MarkerStart string
	MarkerEnd   string
	Content     []byte // complete candidate file content
	BackupPath  string // <path>.pre-harry-potter
}

// FileWriter reads and atomically replaces host-managed files. Tests inject a
// fake so they never touch /etc.
type FileWriter interface {
	Read(path string) ([]byte, bool, error) // content, existed, error
	WriteAtomic(path string, data []byte, mode os.FileMode) error
	CopyBackup(source, backup string) error // create once; preserve mode
	RestoreOrRemove(path, backup string, existed bool) error
}

// Confirmer displays the plan and asks for confirmation.
type Confirmer interface {
	Confirm(ctx context.Context, checks, changes, warnings []string) (bool, error)
	IsTerminal() bool
}

// Shared host-setup error classes.
var (
	ErrConfirmationRequired = errors.New("host-setup requires confirmation from a terminal")
	ErrDeclined             = errors.New("host-setup changes declined")
	ErrManagedConflict      = errors.New("host configuration conflicts with harry-potter")
)

type atomicTemp interface {
	Name() string
	Chmod(os.FileMode) error
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// OSFileWriter implements FileWriter on the real filesystem. Its unexported
// hooks are nil in production and injectable for failure-path tests.
type OSFileWriter struct {
	statFn       func(string) (os.FileInfo, error)
	readFileFn   func(string) ([]byte, error)
	createTempFn func(string, string) (atomicTemp, error)
	renameFn     func(string, string) error
	removeFn     func(string) error
}

var _ FileWriter = OSFileWriter{}

func (f OSFileWriter) statPath(path string) (os.FileInfo, error) {
	if f.statFn != nil {
		return f.statFn(path)
	}
	return os.Stat(path)
}

func (f OSFileWriter) readFile(path string) ([]byte, error) {
	if f.readFileFn != nil {
		return f.readFileFn(path)
	}
	return os.ReadFile(path)
}

func (f OSFileWriter) createTemp(dir, pattern string) (atomicTemp, error) {
	if f.createTempFn != nil {
		return f.createTempFn(dir, pattern)
	}
	return os.CreateTemp(dir, pattern)
}

func (f OSFileWriter) rename(oldPath, newPath string) error {
	if f.renameFn != nil {
		return f.renameFn(oldPath, newPath)
	}
	return os.Rename(oldPath, newPath)
}

func (f OSFileWriter) remove(path string) error {
	if f.removeFn != nil {
		return f.removeFn(path)
	}
	return os.Remove(path)
}

// Read returns the file contents and whether the file exists.
func (f OSFileWriter) Read(path string) ([]byte, bool, error) {
	data, err := f.readFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", path, err)
	}
	return data, true, nil
}

// WriteAtomic replaces path through a temporary file in the same directory.
// A zero mode preserves an existing file's mode and defaults new files to 0644.
func (f OSFileWriter) WriteAtomic(path string, data []byte, mode os.FileMode) error {
	if mode == 0 {
		if info, err := f.statPath(path); err == nil {
			mode = info.Mode().Perm()
		} else if errors.Is(err, os.ErrNotExist) {
			mode = 0o644
		} else {
			return fmt.Errorf("checking %s: %w", path, err)
		}
	}

	tmp, err := f.createTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temporary file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.remove(tmpName)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("setting mode on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("syncing %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmpName, err)
	}
	if err := f.rename(tmpName, path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// CopyBackup creates backup once, preserving source mode.
func (f OSFileWriter) CopyBackup(source, backup string) error {
	if _, err := f.statPath(backup); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking backup %s: %w", backup, err)
	}
	info, err := f.statPath(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking %s: %w", source, err)
	}
	data, err := f.readFile(source)
	if err != nil {
		return fmt.Errorf("reading %s for backup: %w", source, err)
	}
	return f.WriteAtomic(backup, data, info.Mode().Perm())
}

// RestoreOrRemove restores backup when it exists, otherwise removes a file
// that was created from absence. A missing backup for a pre-existing file is an
// explicit error rather than silently leaving a partial change.
func (f OSFileWriter) RestoreOrRemove(path, backup string, existed bool) error {
	if backup != "" {
		info, err := f.statPath(backup)
		if err == nil {
			data, readErr := f.readFile(backup)
			if readErr != nil {
				return fmt.Errorf("reading backup %s: %w", backup, readErr)
			}
			return f.WriteAtomic(path, data, info.Mode().Perm())
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("checking backup %s: %w", backup, err)
		}
	}
	if !existed {
		if err := f.remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing new file %s: %w", path, err)
		}
		return nil
	}
	return fmt.Errorf("restoring %s: backup %s is missing", path, backup)
}

// splitManagedLines splits contents into lines without a trailing empty line.
func splitManagedLines(contents string) []string {
	if contents == "" {
		return nil
	}
	lines := strings.Split(contents, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// joinManagedLines joins lines with a trailing newline when non-empty.
func joinManagedLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// managedBlockBounds finds the single BEGIN/END marker pair. It rejects
// orphaned, duplicated or reversed markers.
func managedBlockBounds(lines []string) (int, int, error) {
	begin, end := -1, -1
	for index, line := range lines {
		switch strings.TrimSpace(line) {
		case ManagedBegin:
			if begin != -1 {
				return -1, -1, fmt.Errorf("%w: duplicate %s marker", ErrManagedConflict, ManagedBegin)
			}
			begin = index
		case ManagedEnd:
			if end != -1 {
				return -1, -1, fmt.Errorf("%w: duplicate %s marker", ErrManagedConflict, ManagedEnd)
			}
			end = index
		}
	}
	if (begin == -1) != (end == -1) || (begin != -1 && end < begin) {
		return -1, -1, fmt.Errorf("%w: incomplete harry-potter managed block", ErrManagedConflict)
	}
	return begin, end, nil
}

// mergeManagedBlock replaces an existing managed block or inserts one. When
// appending, a blank separator line is added only if the existing file does not
// already end with one.
func mergeManagedBlock(lines []string, block []string, begin, end int) []string {
	if begin != -1 {
		merged := make([]string, 0, len(lines)-(end-begin+1)+len(block))
		merged = append(merged, lines[:begin]...)
		merged = append(merged, block...)
		merged = append(merged, lines[end+1:]...)
		return merged
	}
	merged := append([]string(nil), lines...)
	if len(merged) > 0 && merged[len(merged)-1] != "" {
		merged = append(merged, "")
	}
	merged = append(merged, block...)
	return merged
}
