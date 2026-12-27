package build

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type errorWriteCloser struct {
	writeErr error
	closeErr error
}

func (w errorWriteCloser) Write(buffer []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(buffer), nil
}
func (w errorWriteCloser) Close() error { return w.closeErr }

func TestResolveDestinationErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := resolveDestination("", "/app"); err == nil {
		t.Error("empty root accepted")
	}
	for _, path := range []string{"", "app", "/bad\x00path"} {
		if _, err := resolveDestination(root, path); err == nil {
			t.Errorf("destination %q accepted", path)
		}
	}
	if _, err := resolveDestination(root, "/app/file"); err != nil {
		t.Fatalf("valid destination error: %v", err)
	}
}

func TestDestinationDirectoryErrors(t *testing.T) {
	root := t.TempDir()
	created := make([]string, 0)
	ops := defaultFileOps()
	// Root itself must be an existing directory.
	if err := ensureExistingDirectory(ops, filepath.Join(root, "missing")); err == nil {
		t.Error("missing root accepted")
	}
	if err := ensureExistingDirectory(ops, filepath.Join(root, "file")); err == nil {
		t.Error("regular file root accepted")
	}
	if err := ensureParentDirectories(ops, root, filepath.Join(root, "a", "b"), &created); err != nil {
		t.Fatalf("ensureParentDirectories error: %v", err)
	}
	if len(created) == 1 {
		// mkdirAll creates the nested parent in one call; only the final path is tracked.
	}
	// Escape check.
	if err := ensureParentDirectories(ops, root, filepath.Join(filepath.Dir(root), "escape"), &created); err == nil {
		t.Error("escaping parent accepted")
	}
	// Symlink parent is rejected.
	link := filepath.Join(root, "symlink-parent")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureParentDirectories(ops, root, filepath.Join(link, "child"), &created); err == nil {
		t.Error("symlink parent accepted")
	}
	fileParent := filepath.Join(root, "file-parent")
	if err := os.WriteFile(fileParent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureParentDirectories(ops, root, filepath.Join(fileParent, "child"), &created); err == nil {
		t.Error("file parent accepted")
	}
	// Injected failures in parent walk.
	bad := defaultFileOps()
	bad.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat") }
	if err := ensureParentDirectories(bad, root, filepath.Join(root, "x"), &created); err == nil {
		t.Error("lstat failure ignored")
	}
	bad = defaultFileOps()
	bad.mkdirAll = func(string, os.FileMode) error { return errors.New("mkdir") }
	if err := ensureParentDirectories(bad, root, filepath.Join(root, "new"), &created); err == nil {
		t.Error("mkdirAll failure ignored")
	}
	// ensureDestinationDirectory paths.
	dirTarget := filepath.Join(root, "target-dir")
	if err := ensureDestinationDirectory(ops, root, dirTarget, &created); err != nil {
		t.Fatalf("ensureDestinationDirectory new error: %v", err)
	}
	if err := ensureDestinationDirectory(ops, root, dirTarget, &created); err != nil {
		t.Fatalf("ensureDestinationDirectory existing error: %v", err)
	}
	replaceFile := filepath.Join(root, "replace-file")
	if err := os.WriteFile(replaceFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureDestinationDirectory(ops, root, replaceFile, &created); err != nil {
		t.Fatalf("ensureDestinationDirectory replace error: %v", err)
	}
	targetLink := filepath.Join(root, "target-link")
	if err := os.Symlink(root, targetLink); err != nil {
		t.Fatal(err)
	}
	if err := ensureDestinationDirectory(ops, root, targetLink, &created); err == nil {
		t.Error("symlink directory target accepted")
	}
	bad = defaultFileOps()
	bad.mkdirAll = func(string, os.FileMode) error { return errors.New("mkdir") }
	if err := ensureDestinationDirectory(bad, root, filepath.Join(root, "newer"), &created); err == nil {
		t.Error("mkdir failure ignored")
	}
	if err := os.RemoveAll(replaceFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replaceFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad = defaultFileOps()
	bad.remove = func(string) error { return errors.New("remove") }
	if err := ensureDestinationDirectory(bad, root, replaceFile, &created); err == nil {
		t.Error("remove failure ignored")
	}
	bad = defaultFileOps()
	bad.mkdirAll = func(string, os.FileMode) error { return errors.New("mkdir") }
	if err := ensureDestinationDirectory(bad, root, replaceFile, &created); err == nil {
		t.Error("replacement mkdir failure ignored")
	}
}

func TestDestinationWriteAndSymlinkErrors(t *testing.T) {
	root := t.TempDir()
	created := make([]string, 0)
	ops := defaultFileOps()
	existingDir := filepath.Join(root, "dir")
	if err := os.Mkdir(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareDestinationFile(ops, root, existingDir, &created); err == nil ||
		!strings.Contains(err.Error(), "directory") {
		t.Errorf("prepare over directory error = %v", err)
	}
	existingFile := filepath.Join(root, "file")
	if err := os.WriteFile(existingFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareDestinationFile(ops, root, existingFile, &created); err != nil {
		t.Fatalf("prepare overwrite error: %v", err)
	}
	bad := defaultFileOps()
	bad.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat") }
	if err := prepareDestinationFile(bad, root, filepath.Join(root, "x"), &created); err == nil {
		t.Error("prepare lstat error ignored")
	}
	if err := os.WriteFile(existingFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad = defaultFileOps()
	bad.remove = func(string) error { return errors.New("remove") }
	if err := prepareDestinationFile(bad, root, existingFile, &created); err == nil {
		t.Error("prepare remove error ignored")
	}
	// writeDestinationFile create, copy and close failures.
	bad = defaultFileOps()
	bad.create = func(string, os.FileMode) (io.WriteCloser, error) { return nil, errors.New("create") }
	if err := writeDestinationFile(bad, root, filepath.Join(root, "newfile"),
		strings.NewReader("data"), &created); err == nil {
		t.Error("create failure ignored")
	}
	bad = defaultFileOps()
	bad.create = func(string, os.FileMode) (io.WriteCloser, error) {
		return errorWriteCloser{writeErr: errors.New("write")}, nil
	}
	if err := writeDestinationFile(bad, root, filepath.Join(root, "newfile"),
		strings.NewReader("data"), &created); err == nil {
		t.Error("write failure ignored")
	}
	bad = defaultFileOps()
	bad.create = func(string, os.FileMode) (io.WriteCloser, error) {
		return errorWriteCloser{closeErr: errors.New("close")}, nil
	}
	if err := writeDestinationFile(bad, root, filepath.Join(root, "newfile"),
		strings.NewReader("data"), &created); err == nil {
		t.Error("close failure ignored")
	}
	if err := writeDestinationFile(ops, root, filepath.Join(root, "good"),
		strings.NewReader("data"), &created); err != nil {
		t.Fatalf("writeDestinationFile error: %v", err)
	}
	// Symlink creation errors.
	if err := createDestinationSymlink(ops, root, filepath.Join(root, "l1"), "", &created); err == nil {
		t.Error("empty symlink target accepted")
	}
	if err := createDestinationSymlink(ops, root, existingDir, "target", &created); err == nil {
		t.Error("symlink over directory accepted")
	}
	linkPath := filepath.Join(root, "existing-link")
	if err := os.Symlink("old", linkPath); err != nil {
		t.Fatal(err)
	}
	if err := createDestinationSymlink(ops, root, linkPath, "new", &created); err != nil {
		t.Fatalf("replace symlink error: %v", err)
	}
	bad = defaultFileOps()
	bad.symlink = func(string, string) error { return errors.New("symlink") }
	if err := createDestinationSymlink(bad, root, filepath.Join(root, "l2"), "target", &created); err == nil {
		t.Error("symlink failure ignored")
	}
	bad = defaultFileOps()
	bad.lstat = func(string) (os.FileInfo, error) { return nil, errors.New("lstat") }
	if err := createDestinationSymlink(bad, root, filepath.Join(root, "l3"), "target", &created); err == nil {
		t.Error("symlink lstat failure ignored")
	}
	bad = defaultFileOps()
	bad.remove = func(string) error { return errors.New("remove") }
	if err := createDestinationSymlink(bad, root, linkPath, "new", &created); err == nil {
		t.Error("symlink remove failure ignored")
	}
}

func TestCleanupCreatedPaths(t *testing.T) {
	root := t.TempDir()
	paths := []string{filepath.Join(root, "a"), filepath.Join(root, "b")}
	if err := os.MkdirAll(paths[1], 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupCreatedPaths(defaultFileOps(), paths)
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("created path %s still exists: %v", path, err)
		}
	}
}

func TestDestinationAdditionalFailureBranches(t *testing.T) {
	root := t.TempDir()
	ops := defaultFileOps()
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "symlink")
		if err := os.Symlink(root, link); err != nil {
			t.Fatal(err)
		}
		if err := ensureExistingDirectory(ops, link); err == nil ||
			!strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("ensureExistingDirectory symlink error = %v", err)
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := make([]string, 0)
	if err := ensureDestinationDirectory(ops, root, filepath.Join(file, "child"), &created); err == nil {
		t.Error("ensureDestinationDirectory parent error was ignored")
	}
	conditional := defaultFileOps()
	conditional.lstat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "target") {
			return nil, errors.New("lstat target")
		}
		return os.Lstat(name)
	}
	if err := ensureDestinationDirectory(conditional, root, filepath.Join(root, "target"), &created); err == nil {
		t.Error("ensureDestinationDirectory lstat error was ignored")
	}
	if err := prepareDestinationFile(conditional, root, filepath.Join(root, "target"), &created); err == nil {
		t.Error("prepareDestinationFile lstat error was ignored")
	}
	if err := createDestinationSymlink(conditional, root, filepath.Join(root, "target"), "target", &created); err == nil {
		t.Error("createDestinationSymlink lstat error was ignored")
	}
}
