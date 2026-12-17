package image

import (
	"archive/tar"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestExtractReplacesDuplicateEntries(t *testing.T) {
	skipWindowsSymlinks(t)
	stream := buildTar(t,
		tarEntry{name: "a", content: "one"},
		tarEntry{name: "a", content: "two"},
		tarEntry{name: "b", content: "file"},
		tarEntry{name: "b", typeflag: tar.TypeSymlink, linkname: "c"},
		tarEntry{name: "d", typeflag: tar.TypeSymlink, linkname: "e"},
		tarEntry{name: "d", content: "regular"},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	dest := t.TempDir()

	if err := extractor.Extract(context.Background(), "base.txz", dest); err != nil {
		t.Fatalf("Extract error: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "a")); err != nil || string(contents) != "two" {
		t.Errorf("a = %q, %v", contents, err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "b")); err != nil || target != "c" {
		t.Errorf("b symlink = %q, %v", target, err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "d")); err != nil || string(contents) != "regular" {
		t.Errorf("d = %q, %v", contents, err)
	}
}

func TestExtractReportsADirectoryNameConflict(t *testing.T) {
	stream := buildTar(t,
		tarEntry{name: "a", content: "file"},
		tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	assertEmpty(t, dest)
}

func TestExtractReportsDirectoryFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		stream []byte
		inject func(*Extractor)
	}{
		{
			name:   "lstat",
			stream: buildTar(t, tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				extractor.ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
			},
		},
		{
			name:   "mkdir",
			stream: buildTar(t, tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				extractor.ops.mkdirAll = func(string, os.FileMode) error { return boom }
			},
		},
		{
			name:   "mkdir target",
			stream: buildTar(t, tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				calls := 0
				extractor.ops.mkdirAll = func(name string, mode os.FileMode) error {
					calls++
					if calls == 1 {
						return os.MkdirAll(name, mode)
					}
					return boom
				}
			},
		},
		{
			name:   "chown",
			stream: buildTar(t, tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				extractor.ops.chown = func(string, int, int) error { return boom }
			},
		},
		{
			name:   "root chown",
			stream: buildTar(t, tarEntry{name: ".", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				extractor.ops.chown = func(string, int, int) error { return boom }
			},
		},
		{
			name:   "chmod",
			stream: buildTar(t, tarEntry{name: "a", typeflag: tar.TypeDir, mode: 0o755}),
			inject: func(extractor *Extractor) {
				extractor.ops.chmod = func(string, os.FileMode) error { return boom }
			},
		},
		{
			name: "parent lstat",
			stream: buildTar(t,
				tarEntry{name: "dir", typeflag: tar.TypeDir, mode: 0o755},
				tarEntry{name: "dir/file", content: "x"},
			),
			inject: func(extractor *Extractor) {
				extractor.ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: testCase.stream})
			testCase.inject(extractor)
			dest := t.TempDir()
			if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
				t.Fatal("Extract returned no error")
			}
		})
	}
}

func TestExtractCreatesMissingParents(t *testing.T) {
	stream := buildTar(t, tarEntry{name: "a/b", content: "content"})
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	dest := t.TempDir()

	if err := extractor.Extract(context.Background(), "base.txz", dest); err != nil {
		t.Fatalf("Extract error: %v", err)
	}
	contents, err := os.ReadFile(filepath.Join(dest, "a", "b"))
	if err != nil || string(contents) != "content" {
		t.Errorf("a/b = %q, %v", contents, err)
	}
}

func TestExtractReportsAParentMkdirFailure(t *testing.T) {
	boom := errors.New("boom")
	stream := buildTar(t, tarEntry{name: "a/b", content: "content"})
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	extractor.ops.mkdirAll = func(string, os.FileMode) error { return boom }

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	assertEmpty(t, dest)
}

func TestExtractReportsAParentLstatFailure(t *testing.T) {
	boom := errors.New("boom")
	stream := buildTar(t, tarEntry{name: "a/b", content: "content"})
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	extractor.ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	assertEmpty(t, dest)
}

type fakeExtractFile struct {
	writeErr error
	closeErr error
}

func (f *fakeExtractFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}

func (f *fakeExtractFile) Close() error { return f.closeErr }

func TestExtractReportsFileFailures(t *testing.T) {
	boom := errors.New("boom")
	stream := buildTar(t, tarEntry{name: "a", content: "content"})
	cases := []struct {
		name   string
		inject func(*Extractor)
	}{
		{
			name: "remove",
			inject: func(extractor *Extractor) {
				extractor.ops.remove = func(string) error { return boom }
			},
		},
		{
			name: "open",
			inject: func(extractor *Extractor) {
				extractor.ops.openFile = func(string, int, os.FileMode) (extractFile, error) {
					return nil, boom
				}
			},
		},
		{
			name: "write",
			inject: func(extractor *Extractor) {
				extractor.ops.openFile = func(string, int, os.FileMode) (extractFile, error) {
					return &fakeExtractFile{writeErr: boom}, nil
				}
			},
		},
		{
			name: "chmod",
			inject: func(extractor *Extractor) {
				extractor.ops.chmod = func(string, os.FileMode) error { return boom }
			},
		},
		{
			name: "chown",
			inject: func(extractor *Extractor) {
				extractor.ops.chown = func(string, int, int) error { return boom }
			},
		},
		{
			name: "close",
			inject: func(extractor *Extractor) {
				extractor.ops.openFile = func(string, int, os.FileMode) (extractFile, error) {
					return &fakeExtractFile{closeErr: boom}, nil
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
			testCase.inject(extractor)
			dest := t.TempDir()
			if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
				t.Fatal("Extract returned no error")
			}
		})
	}
}

func TestExtractReportsSymlinkFailures(t *testing.T) {
	boom := errors.New("boom")
	stream := buildTar(t, tarEntry{name: "a", typeflag: tar.TypeSymlink, linkname: "b"})
	cases := []struct {
		name   string
		inject func(*Extractor)
	}{
		{
			name: "remove",
			inject: func(extractor *Extractor) {
				extractor.ops.remove = func(string) error { return boom }
			},
		},
		{
			name: "symlink",
			inject: func(extractor *Extractor) {
				extractor.ops.symlink = func(string, string) error { return boom }
			},
		},
		{
			name: "lchown",
			inject: func(extractor *Extractor) {
				extractor.ops.lchown = func(string, int, int) error { return boom }
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
			testCase.inject(extractor)
			dest := t.TempDir()
			if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
				t.Fatal("Extract returned no error")
			}
		})
	}
}

func TestExtractReportsHardLinkFailures(t *testing.T) {
	boom := errors.New("boom")
	stream := buildTar(t,
		tarEntry{name: "a", content: "x"},
		tarEntry{name: "b", typeflag: tar.TypeLink, linkname: "a"},
	)
	cases := []struct {
		name   string
		inject func(*Extractor)
	}{
		{
			name: "link",
			inject: func(extractor *Extractor) {
				extractor.ops.link = func(string, string) error { return boom }
			},
		},
		{
			name: "remove",
			inject: func(extractor *Extractor) {
				extractor.ops.remove = func(name string) error {
					if strings.HasSuffix(name, "b") {
						return boom
					}
					return os.Remove(name)
				}
			},
		},
		{
			name: "target lstat",
			inject: func(extractor *Extractor) {
				extractor.ops.lstat = func(name string) (os.FileInfo, error) {
					if strings.HasSuffix(name, string(os.PathSeparator)+"a") {
						return nil, boom
					}
					return os.Lstat(name)
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
			testCase.inject(extractor)
			dest := t.TempDir()
			if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
				t.Fatal("Extract returned no error")
			}
			assertEmpty(t, dest)
		})
	}
}
