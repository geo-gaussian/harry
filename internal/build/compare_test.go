package build

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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

func requireErrContains(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Fatalf("error = %v, want %q", err, part)
	}
}
func requireErrorIs(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
func compareRealTrees(t *testing.T) (string, string) {
	t.Helper()
	left, right := t.TempDir(), t.TempDir()
	for _, root := range []string{left, right} {
		if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(root, "file.txt"), "data")
		if err := os.WriteFile(filepath.Join(root, "large.bin"),
			[]byte(strings.Repeat("0123456789abcdef", 5000)), 0o640); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(root, "sub", "nested.txt"), "nested")
	}
	return left, right
}
func TestCompareTreeContentsRealTrees(t *testing.T) {
	ctx := context.Background()
	mutations := map[string]func(t *testing.T, right string){
		"content": func(t *testing.T, root string) { mustWrite(t, filepath.Join(root, "file.txt"), "changed") },
		"mode": func(t *testing.T, root string) {
			if err := os.Chmod(filepath.Join(root, "file.txt"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"extra entry": func(t *testing.T, root string) { mustWrite(t, filepath.Join(root, "extra"), "extra") },
		"size":        func(t *testing.T, root string) { mustWrite(t, filepath.Join(root, "file.txt"), "longer") },
		"missing directory": func(t *testing.T, root string) {
			if err := os.RemoveAll(filepath.Join(root, "sub")); err != nil {
				t.Fatal(err)
			}
		},
		"name mismatch": func(t *testing.T, root string) {
			if err := os.Rename(filepath.Join(root, "file.txt"), filepath.Join(root, "other.txt")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			left, right := compareRealTrees(t)
			mutate(t, right)
			equal, err := compareTreeContents(ctx, left, right)
			if err != nil || equal {
				t.Fatalf("compare = %v, %v; want false, nil", equal, err)
			}
		})
	}
	t.Run("equal", func(t *testing.T) {
		left, right := compareRealTrees(t)
		if equal, err := compareTreeContents(ctx, left, right); err != nil || !equal {
			t.Fatalf("compare = %v, %v; want true, nil", equal, err)
		}
	})
}
func TestCompareTreeContentsErrors(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	for _, testCase := range []struct {
		name, want  string
		left, right string
	}{
		{"left root", "reading left root", filepath.Join(left, "missing"), right},
		{"right root", "reading right root", left, filepath.Join(right, "missing")},
		{"file root", "not a directory", filepath.Join(left, "file.txt"), right},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := compareTreeContents(ctx, testCase.left, testCase.right)
			requireErrContains(t, err, testCase.want)
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := compareTreeContents(cancelled, left, right)
	requireErrorIs(t, err, context.Canceled)
}
func TestCompareDirectoryErrorsAndMismatches(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	for _, side := range []struct{ root, want string }{
		{left, "reading left directory"}, {right, "reading right directory"},
	} {
		t.Run(side.want, func(t *testing.T) {
			ops := defaultFileOps()
			ops.readDir = func(name string) ([]os.DirEntry, error) {
				if name == side.root {
					return nil, errors.New(side.want)
				}
				return os.ReadDir(name)
			}
			_, err := compareTreeContentsWithOps(ctx, left, right, ops)
			requireErrContains(t, err, side.want)
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	ops := defaultFileOps()
	ops.readDir = func(name string) ([]os.DirEntry, error) {
		if name == left {
			cancel()
		}
		return os.ReadDir(name)
	}
	_, err := compareTreeContentsWithOps(cancelled, left, right, ops)
	requireErrorIs(t, err, context.Canceled)
}
func TestCompareTreeContentsSymlinksSpecialAndOwnership(t *testing.T) {
	ctx := context.Background()
	root := "root"
	modes := map[string]os.FileMode{
		"dir": os.ModeDir | 0o755, "file": 0o644, "link": os.ModeSymlink | 0o777, "pipe": os.ModeNamedPipe | 0o600,
	}
	makeOps := func(rightTarget string, ownership func(os.FileInfo) (uint32, uint32)) *fileOps {
		ops := defaultFileOps()
		ops.ownership = ownership
		ops.readDir = func(name string) ([]os.DirEntry, error) {
			if filepath.Base(name) == "dir" {
				return nil, nil
			}
			return []os.DirEntry{fakeDirEntry{name: "dir", dir: true}, fakeDirEntry{name: "file"},
				fakeDirEntry{name: "link"}, fakeDirEntry{name: "pipe"}}, nil
		}
		ops.lstat = func(name string) (os.FileInfo, error) {
			base := filepath.Base(name)
			if base == "left" || base == "right" || base == root {
				base = "dir"
			}
			mode, ok := modes[base]
			if !ok {
				return nil, os.ErrNotExist
			}
			info := fakeInfo{name: base, mode: mode, dir: mode.IsDir()}
			if mode.IsRegular() {
				info.size = 4
			}
			return info, nil
		}
		ops.readLink = func(string) (string, error) { return "target", nil }
		ops.open = func(name string) (io.ReadCloser, error) {
			if strings.Contains(name, "right") {
				return io.NopCloser(strings.NewReader(rightTarget)), nil
			}
			return io.NopCloser(strings.NewReader("data")), nil
		}
		return ops
	}
	sameOwner := func(os.FileInfo) (uint32, uint32) { return 1, 2 }
	check := func(ops *fileOps, want bool) {
		t.Helper()
		equal, err := compareTreeContentsWithOps(ctx, root+"/left", root+"/right", ops)
		if err != nil || equal != want {
			t.Fatalf("compare = %v, %v; want %v", equal, err, want)
		}
	}
	check(makeOps("data", sameOwner), true)
	check(makeOps("other", sameOwner), false)
	var calls int
	check(makeOps("data", func(os.FileInfo) (uint32, uint32) {
		calls++
		if calls%4 == 0 {
			return 9, 9
		}
		return 1, 2
	}), false)
	boom := errors.New("readlink")
	ops := makeOps("data", sameOwner)
	ops.readDir = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{fakeDirEntry{name: "link"}}, nil
	}
	for _, side := range []string{"left", "right"} {
		ops.readLink = func(name string) (string, error) {
			if strings.Contains(name, side) {
				return "", boom
			}
			return "target", nil
		}
		_, err := compareTreeContentsWithOps(ctx, root+"/left", root+"/right", ops)
		requireErrorIs(t, err, boom)
	}
	if uid, gid := treeOwnership(fakeInfo{}); uid != 0 || gid != 0 {
		t.Fatalf("treeOwnership fallback = %d, %d", uid, gid)
	}
}
func TestCompareEntryFileErrors(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	boom := errors.New("boom")
	targets := []struct {
		name string
		open func(string) (io.ReadCloser, error)
		part string
	}{
		{"left open", func(name string) (io.ReadCloser, error) {
			if name == filepath.Join(left, "file.txt") {
				return nil, boom
			}
			return openOSFile(name)
		}, "opening left"},
		{"right open", func(name string) (io.ReadCloser, error) {
			if name == filepath.Join(right, "file.txt") {
				return nil, boom
			}
			return openOSFile(name)
		}, "opening right"},
		{"read", func(name string) (io.ReadCloser, error) {
			if strings.HasSuffix(name, "file.txt") {
				return &failingReader{data: []byte("data"), readErr: boom}, nil
			}
			return openOSFile(name)
		}, "comparing"},
		{"close", func(name string) (io.ReadCloser, error) {
			if strings.HasSuffix(name, "file.txt") {
				return &failingReader{data: []byte("data"), closeErr: boom}, nil
			}
			return openOSFile(name)
		}, "closing"},
	}
	for _, testCase := range targets {
		t.Run(testCase.name, func(t *testing.T) {
			ops := defaultFileOps()
			ops.open = testCase.open
			_, err := compareTreeContentsWithOps(ctx, left, right, ops)
			requireErrorIs(t, err, boom)
			requireErrContains(t, err, testCase.part)
		})
	}
}
func TestCompareReadersEdges(t *testing.T) {
	ctx := context.Background()
	for _, testCase := range []struct {
		name, left, right string
		want              bool
	}{{"empty", "", "", true}, {"short equal", "abc", "abc", true}, {"different", "abc", "abd", false}} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := compareReaders(ctx, strings.NewReader(testCase.left), strings.NewReader(testCase.right))
			if err != nil || got != testCase.want {
				t.Fatalf("compareReaders = %v, %v; want %v", got, err, testCase.want)
			}
		})
	}
	boom := errors.New("read")
	_, err := compareReaders(ctx, &failingReader{readErr: boom}, strings.NewReader("x"))
	requireErrorIs(t, err, boom)
	_, err = compareReaders(ctx, strings.NewReader("x"), &failingReader{readErr: boom})
	requireErrorIs(t, err, boom)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = compareReaders(cancelled, strings.NewReader(""), strings.NewReader(""))
	requireErrorIs(t, err, context.Canceled)
}
func TestCompareTreePathsAndChangedPathMapping(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	ops := defaultFileOps()
	check := func(paths []string, want bool) {
		t.Helper()
		equal, err := compareTreePaths(ctx, left, right, paths, ops)
		if err != nil || equal != want {
			t.Fatalf("compareTreePaths = %v, %v; want %v", equal, err, want)
		}
	}
	check([]string{"/", ".", "./.", "file.txt", "file.txt", "missing", "only", "sub"}, true)
	check([]string{"missing"}, true)
	mustWrite(t, filepath.Join(right, "file.txt"), "changed")
	check([]string{"file.txt"}, false)
	for _, raw := range []string{"../escape", "//absolute"} {
		_, err := compareTreePaths(ctx, left, right, []string{raw}, ops)
		requireErrContains(t, err, "escapes")
	}
	_, err := compareTreePaths(ctx, filepath.Join(left, "missing"), right, []string{"file.txt"}, ops)
	requireErrContains(t, err, "reading left root")
	cancelled, cancel := context.WithCancel(ctx)
	opsCancel, calls := defaultFileOps(), 0
	opsCancel.lstat = func(name string) (os.FileInfo, error) {
		calls++
		if calls == 2 {
			cancel()
		}
		return os.Lstat(name)
	}
	_, err = compareTreePaths(cancelled, left, right, []string{"missing"}, opsCancel)
	requireErrorIs(t, err, context.Canceled)
	_, err = compareEntry(cancelled, left, right, "missing", defaultFileOps(), true, false)
	requireErrorIs(t, err, context.Canceled)
	if _, err := mergeChangedPaths("/mnt/layer", "/tmp/work/",
		[]string{"/mnt/layer/", "/mnt/layer/a", "/mnt/other"}, nil); err == nil {
		t.Error("mergeChangedPaths accepted a path outside the mountpoint")
	}
	paths, err := mergeChangedPaths("/", "/tmp/work/", []string{"/", "/a"}, []string{"/tmp/work/b", "/tmp/work"})
	if err != nil || strings.Join(paths, ",") != "a,b" {
		t.Fatalf("root merged paths = %v, %v", paths, err)
	}
	paths, err = mergeChangedPaths(
		"/mnt/layer",
		"/tmp/work",
		[]string{"/mnt/layer", "/mnt/layer/a"},
		[]string{"/tmp/work/b"},
	)
	if err != nil || strings.Join(paths, ",") != "a,b" {
		t.Fatalf("non-root merged paths = %v, %v", paths, err)
	}
	if _, err := mergeChangedPaths("/mnt/layer", "/tmp/work", []string{"relative"}, nil); err == nil {
		t.Error("mergeChangedPaths accepted a relative path")
	}
	if _, err := mergeChangedPaths("/", "/tmp/work", []string{"relative"}, nil); err == nil {
		t.Error("mergeChangedPaths accepted a relative root-mountpoint path")
	}
}
func TestCompareEntryPermissionErrors(t *testing.T) {
	ctx := context.Background()
	left, right := compareRealTrees(t)
	boom := errors.New("permission")
	for _, testCase := range []struct {
		name      string
		path      string
		allowMiss bool
	}{
		{"left missing", filepath.Join(left, "file.txt"), true},
		{"right missing", filepath.Join(right, "file.txt"), true},
		{"left full", filepath.Join(left, "file.txt"), false},
		{"right full", filepath.Join(right, "file.txt"), false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ops := defaultFileOps()
			ops.lstat = func(name string) (os.FileInfo, error) {
				if name == testCase.path {
					return nil, boom
				}
				return os.Lstat(name)
			}
			var err error
			if testCase.allowMiss {
				_, err = compareTreePaths(ctx, left, right, []string{"file.txt"}, ops)
			} else {
				_, err = compareEntry(ctx, left, right, "file.txt", ops, false, false)
			}
			requireErrorIs(t, err, boom)
		})
	}
}
