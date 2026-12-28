package helper

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// ManagedRoot confines file operations with os.Root openat semantics.
type ManagedRoot struct {
	root *os.Root
}

// OpenManagedRoot validates and opens path as a managed root directory.
func OpenManagedRoot(path string) (*ManagedRoot, error) {
	if _, err := validatePath("managed root", path); err != nil {
		return nil, protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: err.Error()}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, mapManagedError(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, protocol.ErrorDetail{
			Code:    protocol.CodeInvalidPath,
			Message: "managed root must be a directory, not a symbolic link",
		}
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, mapManagedError(err)
	}
	return &ManagedRoot{root: root}, nil
}

// Close releases the managed root handle.
func (r *ManagedRoot) Close() error { return r.root.Close() }

// OpenRegular opens a relative regular file, rejecting symlinks and special files.
func (r *ManagedRoot) OpenRegular(name string) (*os.File, error) {
	if err := validateRelativePath(name); err != nil {
		return nil, err
	}
	info, err := r.root.Lstat(name)
	if err != nil {
		return nil, mapManagedError(err)
	}
	if err := requireRegular(info); err != nil {
		return nil, err
	}
	file, err := r.root.Open(name)
	if err != nil {
		return nil, mapManagedError(err)
	}
	return file, nil
}

// WriteRegular writes a relative regular file after rejecting other file types.
func (r *ManagedRoot) WriteRegular(name string, data []byte, mode os.FileMode) error {
	if err := validateRelativePath(name); err != nil {
		return err
	}
	if err := validateFileMode(mode); err != nil {
		return err
	}
	info, err := r.root.Lstat(name)
	if err == nil {
		if err := requireRegular(info); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return mapManagedError(err)
	}
	if err := r.root.WriteFile(name, data, mode); err != nil {
		return mapManagedError(err)
	}
	return nil
}

func validateRelativePath(name string) error {
	if name == "" || name == "." || hasControl(name) || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return protocol.ErrorDetail{
			Code:    protocol.CodeInvalidPath,
			Message: "managed path must be a non-empty relative path",
		}
	}
	clean := filepath.Clean(name)
	if clean != name || clean == "." || clean == ".." ||
		strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return protocol.ErrorDetail{
			Code:    protocol.CodeInvalidPath,
			Message: "managed path must not contain traversal or non-canonical segments",
		}
	}
	return nil
}

func requireRegular(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "managed path must not be a symbolic link"}
	}
	if !info.Mode().IsRegular() {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "managed path must be a regular file"}
	}
	return nil
}

func validateFileMode(mode os.FileMode) error {
	if mode&^os.ModePerm != 0 {
		return protocol.ErrorDetail{
			Code:    protocol.CodeInvalidArgument,
			Message: "managed file mode must contain only permission bits",
		}
	}
	return nil
}

func mapManagedError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "managed path does not exist"}
	case errors.Is(err, fs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: "managed path is not accessible"}
	case strings.Contains(err.Error(), "path escapes from parent"):
		return protocol.ErrorDetail{Code: protocol.CodePathEscape, Message: "managed path escapes from root"}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "managed path operation failed"}
	}
}
