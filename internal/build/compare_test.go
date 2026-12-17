package build

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeDirEntry struct {
	name string
	dir  bool
}

func (e fakeDirEntry) Name() string               { return e.name }
func (e fakeDirEntry) IsDir() bool                { return e.dir }
func (e fakeDirEntry) Type() os.FileMode          { return 0 }
func (e fakeDirEntry) Info() (os.FileInfo, error) { return nil, nil }

func compareRealTrees(t *testing.T) (string, string) {
	t.Helper()
	left := t.TempDir()
	right := t.TempDir()
	for _, root := range []string{left, right} {
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "nested.txt"), []byte("nested"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return left, right
}

func TestCompareTreeContentsRealTrees(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	equal, err := compareTreeContents(ctx, left, right)
	if err != nil || !equal {
		t.Fatalf("compare equal = %v, %v", equal, err)
	}
	if err := os.WriteFile(filepath.Join(right, "file.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	equal, err = compareTreeContents(ctx, left, right)
	if err != nil || equal {
		t.Fatalf("compare changed = %v, %v", equal, err)
	}
	if err := os.Chmod(filepath.Join(right, "file.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	equal, err = compareTreeContents(ctx, left, right)
	if err != nil || equal {
		t.Fatalf("compare mode changed = %v, %v", equal, err)
	}
}

func TestCompareTreeContentsErrors(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	if _, err := compareTreeContents(ctx, filepath.Join(left, "missing"), right); err == nil ||
		!strings.Contains(err.Error(), "digesting") {
		t.Errorf("left error = %v", err)
	}
	if _, err := compareTreeContents(ctx, left, filepath.Join(right, "missing")); err == nil ||
		!strings.Contains(err.Error(), "digesting") {
		t.Errorf("right error = %v", err)
	}
	file := filepath.Join(left, "file.txt")
	if _, err := treeDigest(ctx, file, defaultFileOps()); err == nil ||
		!strings.Contains(err.Error(), "not a directory") {
		t.Errorf("file root error = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := treeDigest(cancelled, left, defaultFileOps()); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled treeDigest error = %v", err)
	}
	if _, err := compareTreeContents(cancelled, left, right); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled compare error = %v", err)
	}
}

func TestTreeDigestSymlinkAndSpecialEntries(t *testing.T) {
	ctx := context.Background()
	root := "root"
	ops := defaultFileOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		switch name {
		case root:
			return fakeInfo{name: "root", mode: os.ModeDir | 0o755, dir: true}, nil
		case filepath.Join(root, "link"):
			return fakeInfo{name: "link", mode: os.ModeSymlink | 0o777}, nil
		case filepath.Join(root, "pipe"):
			return fakeInfo{name: "pipe", mode: os.ModeNamedPipe | 0o600}, nil
		case filepath.Join(root, "file"):
			return fakeInfo{name: "file", mode: 0o644, size: 4}, nil
		}
		return nil, os.ErrNotExist
	}
	ops.readDir = func(name string) ([]os.DirEntry, error) {
		return []os.DirEntry{
			fakeDirEntry{name: "file"}, fakeDirEntry{name: "link"}, fakeDirEntry{name: "pipe"},
		}, nil
	}
	ops.readLink = func(string) (string, error) { return "target", nil }
	ops.open = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("data")), nil }
	digest, err := treeDigest(ctx, root, ops)
	if err != nil || !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("treeDigest symlink/special = %q, %v", digest, err)
	}
}

func TestTreeDigestEntryErrors(t *testing.T) {
	ctx := context.Background()
	root := "root"
	boom := errors.New("boom")
	baseOps := func() *fileOps {
		ops := defaultFileOps()
		ops.lstat = func(name string) (os.FileInfo, error) {
			if name == root {
				return fakeInfo{name: "root", mode: os.ModeDir | 0o755, dir: true}, nil
			}
			return nil, boom
		}
		return ops
	}

	ops := baseOps()
	ops.readDir = func(string) ([]os.DirEntry, error) { return nil, boom }
	if _, err := treeDigest(ctx, root, ops); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading directory") {
		t.Errorf("readDir error = %v", err)
	}

	ops = baseOps()
	ops.readDir = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{fakeDirEntry{name: "child"}}, nil
	}
	if _, err := treeDigest(ctx, root, ops); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading child") {
		t.Errorf("child lstat error = %v", err)
	}

	ops = baseOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		if name == root {
			return fakeInfo{name: "root", mode: os.ModeDir | 0o755, dir: true}, nil
		}
		if name == filepath.Join(root, "file") {
			return fakeInfo{name: "file", mode: 0o644, size: 1}, nil
		}
		return nil, boom
	}
	ops.readDir = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{fakeDirEntry{name: "file"}}, nil
	}
	ops.open = func(string) (io.ReadCloser, error) { return nil, boom }
	if _, err := treeDigest(ctx, root, ops); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading file") {
		t.Errorf("file open error = %v", err)
	}

	ops = baseOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		switch name {
		case root:
			return fakeInfo{name: "root", mode: os.ModeDir | 0o755, dir: true}, nil
		case filepath.Join(root, "sub"):
			return fakeInfo{name: "sub", mode: os.ModeDir | 0o755, dir: true}, nil
		}
		return nil, boom
	}
	ops.readDir = func(name string) ([]os.DirEntry, error) {
		if name == root {
			return []os.DirEntry{fakeDirEntry{name: "sub", dir: true}}, nil
		}
		return nil, boom
	}
	if _, err := treeDigest(ctx, root, ops); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading directory sub") {
		t.Errorf("nested readDir error = %v", err)
	}

	ops = baseOps()
	ops.lstat = func(name string) (os.FileInfo, error) {
		if name == root {
			return fakeInfo{name: "root", mode: os.ModeDir | 0o755, dir: true}, nil
		}
		return fakeInfo{name: "link", mode: os.ModeSymlink | 0o777}, nil
	}
	ops.readDir = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{fakeDirEntry{name: "link"}}, nil
	}
	ops.readLink = func(string) (string, error) { return "", boom }
	if _, err := treeDigest(ctx, root, ops); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading symlink") {
		t.Errorf("symlink readLink error = %v", err)
	}
}

func TestTreeDigestRealSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require privileges on Windows")
	}
	root := t.TempDir()
	if err := os.Symlink("target", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	digest, err := treeDigest(context.Background(), root, defaultFileOps())
	if err != nil || !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("real symlink digest = %q, %v", digest, err)
	}
}
