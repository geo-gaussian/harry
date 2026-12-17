package image

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func skipWindowsSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows symlink and file-mode semantics differ")
	}
}

type tarEntry struct {
	name     string
	typeflag byte
	mode     int64
	uid      int
	gid      int
	linkname string
	content  string
	flags    string
}

func buildTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()

	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
			if entry.typeflag == tar.TypeDir {
				mode = 0o755
			}
		}
		header := &tar.Header{
			Name:     entry.name,
			Typeflag: entry.typeflag,
			Mode:     mode,
			Uid:      entry.uid,
			Gid:      entry.gid,
			Linkname: entry.linkname,
		}
		if header.Typeflag == 0 {
			header.Typeflag = tar.TypeReg
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			header.Size = int64(len(entry.content))
		}
		if entry.flags != "" {
			header.Format = tar.FormatPAX
			header.PAXRecords = map[string]string{"SCHILY.fflags": entry.flags}
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatalf("write header %q: %v", entry.name, err)
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			if _, err := io.WriteString(writer, entry.content); err != nil {
				t.Fatalf("write content %q: %v", entry.name, err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buffer.Bytes()
}

type chownCall struct {
	path string
	uid  int
	gid  int
	link bool
}

func newTestExtractor(t *testing.T, responses ...runner.Response) (*Extractor, *runner.FakeRunner, *[]chownCall) {
	t.Helper()

	fake := runner.NewFake(responses...)
	extractor := NewExtractor(fake)
	calls := &[]chownCall{}
	extractor.ops.chown = func(path string, uid, gid int) error {
		*calls = append(*calls, chownCall{path: path, uid: uid, gid: gid})
		return nil
	}
	extractor.ops.lchown = func(path string, uid, gid int) error {
		*calls = append(*calls, chownCall{path: path, uid: uid, gid: gid, link: true})
		return nil
	}
	return extractor, fake, calls
}

func fixtureArchive(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "image", "14.5-RELEASE", "amd64", "base-subset.tar"))
	if err != nil {
		t.Fatalf("read base subset: %v", err)
	}
	return data
}

func TestNewExtractor(t *testing.T) {
	extractor := NewExtractor(runner.NewFake())
	if extractor.runner == nil {
		t.Error("runner is nil")
	}
	if extractor.xz != DefaultXZ {
		t.Errorf("xz = %q, want %q", extractor.xz, DefaultXZ)
	}
	if extractor.chflags != DefaultChflags {
		t.Errorf("chflags = %q, want %q", extractor.chflags, DefaultChflags)
	}
	if extractor.ops.readDir == nil || extractor.ops.openFile == nil {
		t.Error("filesystem operations are not wired")
	}
}

func TestExtractReplaysTheCapturedSubset(t *testing.T) {
	skipWindowsSymlinks(t)
	stream := fixtureArchive(t)
	extractor, fake, ownershipCalls := newTestExtractor(t,
		runner.Response{Stdout: stream},
		runner.Response{},
		runner.Response{},
	)
	dest := t.TempDir()

	if err := extractor.Extract(context.Background(), "base.txz", dest); err != nil {
		t.Fatalf("Extract error: %v", err)
	}

	profile, err := os.ReadFile(filepath.Join(dest, ".profile"))
	if err != nil || len(profile) == 0 {
		t.Fatalf("read .profile: %v", err)
	}
	hardLink, err := os.Stat(filepath.Join(dest, "root", ".profile"))
	if err != nil {
		t.Fatalf("stat hard link: %v", err)
	}
	original, err := os.Stat(filepath.Join(dest, ".profile"))
	if err != nil {
		t.Fatalf("stat original: %v", err)
	}
	if !os.SameFile(hardLink, original) {
		t.Error("root/.profile is not a hard link to .profile")
	}

	target, err := os.Readlink(filepath.Join(dest, "usr", "bin", "tar"))
	if err != nil {
		t.Fatalf("read symlink: %v", err)
	}
	if target != "bsdtar" {
		t.Errorf("symlink target = %q, want bsdtar", target)
	}

	cases := []struct {
		path string
		perm os.FileMode
	}{
		{path: "etc/master.passwd", perm: 0o600},
		{path: "bin/sh", perm: 0o555},
		{path: "usr/bin/passwd", perm: 0o555},
		{path: "root", perm: 0o750},
		{path: "var/empty", perm: 0o555},
	}
	for _, testCase := range cases {
		info, err := os.Stat(filepath.Join(dest, filepath.FromSlash(testCase.path)))
		if err != nil {
			t.Fatalf("stat %s: %v", testCase.path, err)
		}
		if got := info.Mode().Perm(); got != testCase.perm {
			t.Errorf("%s mode = %o, want %o", testCase.path, got, testCase.perm)
		}
	}
	info, err := os.Stat(filepath.Join(dest, "usr", "bin", "passwd"))
	if err != nil {
		t.Fatalf("stat setuid file: %v", err)
	}
	if info.Mode()&os.ModeSetuid == 0 {
		t.Error("usr/bin/passwd lost its setuid bit")
	}

	dev, err := os.ReadDir(filepath.Join(dest, "dev"))
	if err != nil {
		t.Fatalf("read dev: %v", err)
	}
	if len(dev) != 0 {
		t.Errorf("dev has %d entries, want none", len(dev))
	}

	if len(*ownershipCalls) == 0 {
		t.Fatal("no ownership changes recorded")
	}
	sawSymlink := false
	for _, call := range *ownershipCalls {
		if call.uid != 0 || call.gid != 0 {
			t.Errorf("%s ownership = %d:%d, want 0:0", call.path, call.uid, call.gid)
		}
		if call.link {
			sawSymlink = true
			if filepath.Base(call.path) != "tar" {
				t.Errorf("lchown path = %s, want the tar symlink", call.path)
			}
		}
	}
	if !sawSymlink {
		t.Error("no lchown was recorded for the symlink")
	}

	calls := fake.Calls()
	if len(calls) != 3 {
		t.Fatalf("recorded %d calls, want xz and two chflags", len(calls))
	}
	if calls[0].Name != DefaultXZ || strings.Join(calls[0].Args, " ") != "-dc -- base.txz" {
		t.Errorf("xz call = %+v", calls[0])
	}
	wantFlags := []string{
		"-h schg " + filepath.Join(dest, "var", "empty"),
		"-h schg " + filepath.Join(dest, "usr", "bin", "passwd"),
	}
	for i, want := range wantFlags {
		if got := calls[i+1]; got.Name != DefaultChflags || strings.Join(got.Args, " ") != want {
			t.Errorf("flag call %d = %+v, want %s", i, got, want)
		}
	}
}

func TestExtractRejectsANonEmptyDestination(t *testing.T) {
	dest := t.TempDir()
	if err := os.Mkdir(filepath.Join(dest, zfsControlDirectory), 0o755); err != nil {
		t.Fatalf("create .zfs: %v", err)
	}
	keep := filepath.Join(dest, "keep")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write keep: %v", err)
	}

	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: buildTar(t, tarEntry{name: "a", content: "a"})})
	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("keep file was removed: %v", err)
	}
}

func TestExtractIgnoresTheZFSControlDirectory(t *testing.T) {
	dest := t.TempDir()
	if err := os.Mkdir(filepath.Join(dest, zfsControlDirectory), 0o755); err != nil {
		t.Fatalf("create .zfs: %v", err)
	}

	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: buildTar(t, tarEntry{name: "a", content: "a"})})
	if err := extractor.Extract(context.Background(), "base.txz", dest); err != nil {
		t.Fatalf("Extract error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, zfsControlDirectory)); err != nil {
		t.Errorf(".zfs was removed: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "a")); err != nil || string(contents) != "a" {
		t.Errorf("a = %q, %v", contents, err)
	}
}

func TestExtractReportsAnUnreadableDestination(t *testing.T) {
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: buildTar(t)})

	if err := extractor.Extract(context.Background(), "base.txz", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("Extract returned no error")
	}
}

func TestExtractReportsAnXZFailure(t *testing.T) {
	boom := errors.New("xz failed")
	extractor, _, _ := newTestExtractor(t, runner.Response{Err: boom})

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); !errors.Is(err, boom) {
		t.Fatalf("Extract error = %v, want %v", err, boom)
	}
	assertEmpty(t, dest)
}

func TestExtractReportsAnXZExit(t *testing.T) {
	extractor, _, _ := newTestExtractor(t, runner.Response{ExitCode: 1, Stderr: []byte("corrupt archive")})

	dest := t.TempDir()
	err := extractor.Extract(context.Background(), "base.txz", dest)
	if err == nil || !strings.Contains(err.Error(), "exit 1") || !strings.Contains(err.Error(), "corrupt archive") {
		t.Fatalf("Extract error = %v, want the xz exit and stderr", err)
	}
	assertEmpty(t, dest)
}

func TestExtractReportsABadTar(t *testing.T) {
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: []byte("not a tar archive")})

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	assertEmpty(t, dest)
}

func TestExtractReportsAStreamErrorAfterAValidArchive(t *testing.T) {
	boom := errors.New("xz failed at the end")
	stream := buildTar(t, tarEntry{name: "a", content: "a"})
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream, Err: boom})

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); !errors.Is(err, boom) {
		t.Fatalf("Extract error = %v, want %v", err, boom)
	}
	assertEmpty(t, dest)
}

func TestArchivePath(t *testing.T) {
	valid := map[string]string{
		"a":     "a",
		"./a":   "a",
		"a/":    "a",
		"a//b":  "a/b",
		"a/./b": "a/b",
		".":     ".",
		"dev":   "dev",
		"dev/x": "dev/x",
	}
	for name, want := range valid {
		got, err := archivePath(name)
		if err != nil {
			t.Errorf("archivePath(%q) error: %v", name, err)
			continue
		}
		if got != want {
			t.Errorf("archivePath(%q) = %q, want %q", name, got, want)
		}
	}

	invalid := []string{"", "/a", "../a", "a/../b", "a/..", "..", "a\x00b"}
	for _, name := range invalid {
		if _, err := archivePath(name); !errors.Is(err, ErrUnsafeArchive) {
			t.Errorf("archivePath(%q) error = %v, want ErrUnsafeArchive", name, err)
		}
	}
}

func TestExtractRejectsUnsafeEntries(t *testing.T) {
	skipWindowsSymlinks(t)
	cases := []struct {
		name       string
		entries    []tarEntry
		wantUnsafe bool
	}{
		{
			name:       "absolute path",
			entries:    []tarEntry{{name: "/etc/passwd", content: "x"}},
			wantUnsafe: true,
		},
		{
			name:       "parent traversal",
			entries:    []tarEntry{{name: "../escape", content: "x"}},
			wantUnsafe: true,
		},
		{
			name:       "nested parent traversal",
			entries:    []tarEntry{{name: "a/../../escape", content: "x"}},
			wantUnsafe: true,
		},
		{
			name:       "root entry that is not a directory",
			entries:    []tarEntry{{name: ".", content: "x"}},
			wantUnsafe: true,
		},
		{
			name:       "dev entry that is not a directory",
			entries:    []tarEntry{{name: "dev", content: "x"}},
			wantUnsafe: true,
		},
		{
			name:       "character device",
			entries:    []tarEntry{{name: "null", typeflag: tar.TypeChar}},
			wantUnsafe: true,
		},
		{
			name:       "block device",
			entries:    []tarEntry{{name: "disk", typeflag: tar.TypeBlock}},
			wantUnsafe: true,
		},
		{
			name:       "fifo",
			entries:    []tarEntry{{name: "pipe", typeflag: tar.TypeFifo}},
			wantUnsafe: true,
		},
		{
			name:       "hard link to a parent",
			entries:    []tarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "../escape"}},
			wantUnsafe: true,
		},
		{
			name:       "hard link to the root",
			entries:    []tarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "."}},
			wantUnsafe: true,
		},
		{
			name:       "hard link into dev",
			entries:    []tarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "dev/x"}},
			wantUnsafe: true,
		},
		{
			name: "hard link to a symlink",
			entries: []tarEntry{
				{name: "target", typeflag: tar.TypeSymlink, linkname: "elsewhere"},
				{name: "link", typeflag: tar.TypeLink, linkname: "target"},
			},
			wantUnsafe: true,
		},
		{
			name:       "hard link to a missing target",
			entries:    []tarEntry{{name: "link", typeflag: tar.TypeLink, linkname: "missing"}},
			wantUnsafe: false,
		},
		{
			name: "hard link through a symlinked parent",
			entries: []tarEntry{
				{name: "dir", typeflag: tar.TypeSymlink, linkname: "/tmp"},
				{name: "link", typeflag: tar.TypeLink, linkname: "dir/file"},
			},
			wantUnsafe: true,
		},
		{
			name: "symlinked parent",
			entries: []tarEntry{
				{name: "link", typeflag: tar.TypeSymlink, linkname: "/tmp"},
				{name: "link/evil", content: "x"},
			},
			wantUnsafe: true,
		},
		{
			name: "file as a parent",
			entries: []tarEntry{
				{name: "a", content: "x"},
				{name: "a/b", content: "y"},
			},
			wantUnsafe: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: buildTar(t, testCase.entries...)})
			dest := t.TempDir()
			err := extractor.Extract(context.Background(), "base.txz", dest)
			if err == nil {
				t.Fatal("Extract returned no error")
			}
			if testCase.wantUnsafe && !errors.Is(err, ErrUnsafeArchive) {
				t.Errorf("Extract error = %v, want ErrUnsafeArchive", err)
			}
			assertEmpty(t, dest)
		})
	}
}

func TestExtractSkipsDevfsContents(t *testing.T) {
	skipWindowsSymlinks(t)
	stream := buildTar(t,
		tarEntry{name: "etc", typeflag: tar.TypeDir, mode: 0o755},
		tarEntry{name: "etc/hosts", typeflag: tar.TypeSymlink, linkname: "/etc/hosts"},
		tarEntry{name: "dev", typeflag: tar.TypeDir, mode: 0o555},
		tarEntry{name: "dev/evil", content: "x"},
		tarEntry{name: "dev/sub", typeflag: tar.TypeDir, mode: 0o755},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	dest := t.TempDir()

	if err := extractor.Extract(context.Background(), "base.txz", dest); err != nil {
		t.Fatalf("Extract error: %v", err)
	}
	dev, err := os.ReadDir(filepath.Join(dest, "dev"))
	if err != nil {
		t.Fatalf("read dev: %v", err)
	}
	if len(dev) != 0 {
		t.Errorf("dev has %d entries, want none", len(dev))
	}
	if target, err := os.Readlink(filepath.Join(dest, "etc", "hosts")); err != nil || target != "/etc/hosts" {
		t.Errorf("etc/hosts symlink = %q, %v", target, err)
	}
}

func TestExtractReportsFlagFailures(t *testing.T) {
	stream := buildTar(t, tarEntry{name: "a", content: "x", flags: "schg"})
	boom := errors.New("boom")

	cases := []struct {
		name      string
		responses []runner.Response
		want      string
	}{
		{
			name:      "runner error",
			responses: []runner.Response{{Err: boom}},
			want:      boom.Error(),
		},
		{
			name:      "exit status",
			responses: []runner.Response{{ExitCode: 1, Stderr: []byte("denied")}},
			want:      "denied",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			responses := append([]runner.Response{{Stdout: stream}}, testCase.responses...)
			responses = append(responses, runner.Response{})
			extractor, fake, _ := newTestExtractor(t, responses...)
			dest := t.TempDir()
			err := extractor.Extract(context.Background(), "base.txz", dest)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("Extract error = %v, want %q", err, testCase.want)
			}
			assertEmpty(t, dest)

			cleared := false
			for _, call := range fake.Calls() {
				if call.Name == DefaultChflags && len(call.Args) == 4 && call.Args[0] == "-R" && call.Args[1] == "-h" && call.Args[2] == "0" {
					cleared = true
				}
			}
			if !cleared {
				t.Error("flags were not cleared before cleanup")
			}
		})
	}
}

func TestExtractReportsACleaningReadDirFailure(t *testing.T) {
	boom := errors.New("cleaning read")
	stream := buildTar(t,
		tarEntry{name: "a", content: "x"},
		tarEntry{name: "../escape", content: "y"},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	reads := 0
	extractor.ops.readDir = func(name string) ([]os.DirEntry, error) {
		reads++
		if reads > 1 {
			return nil, boom
		}
		return os.ReadDir(name)
	}

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); !errors.Is(err, boom) {
		t.Fatalf("Extract error = %v, want %v", err, boom)
	}
}

func TestExtractReportsACleaningRemoveAllFailure(t *testing.T) {
	boom := errors.New("cleaning remove")
	stream := buildTar(t,
		tarEntry{name: "a", content: "x"},
		tarEntry{name: "../escape", content: "y"},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	extractor.ops.removeAll = func(string) error { return boom }

	dest := t.TempDir()
	if err := extractor.Extract(context.Background(), "base.txz", dest); !errors.Is(err, boom) {
		t.Fatalf("Extract error = %v, want %v", err, boom)
	}
}

func TestExtractLeavesTheZFSControlDirectoryDuringCleanup(t *testing.T) {
	stream := buildTar(t,
		tarEntry{name: "a", content: "x"},
		tarEntry{name: "../escape", content: "y"},
	)
	extractor, _, _ := newTestExtractor(t, runner.Response{Stdout: stream})
	dest := t.TempDir()
	if err := os.Mkdir(filepath.Join(dest, zfsControlDirectory), 0o755); err != nil {
		t.Fatalf("create .zfs: %v", err)
	}

	if err := extractor.Extract(context.Background(), "base.txz", dest); err == nil {
		t.Fatal("Extract returned no error")
	}
	if _, err := os.Stat(filepath.Join(dest, zfsControlDirectory)); err != nil {
		t.Errorf(".zfs was removed: %v", err)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != zfsControlDirectory {
		t.Errorf("dest entries = %v, want only .zfs", entries)
	}
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Errorf("%s has %d entries, want none: %v", dir, len(entries), entries)
	}
}
