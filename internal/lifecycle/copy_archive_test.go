// cspell:ignore gname
package lifecycle

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type archiveFailInfo struct {
	os.FileInfo
}

func (archiveFailInfo) Uname() (string, error) { return "", errors.New("uname") }
func (archiveFailInfo) Gname() (string, error) { return "", errors.New("gname") }

type archiveErrReadCloser struct {
	readErr  error
	closeErr error
}

func (r archiveErrReadCloser) Read([]byte) (int, error) {
	if r.readErr != nil {
		return 0, r.readErr
	}
	return 0, io.EOF
}
func (r archiveErrReadCloser) Close() error { return r.closeErr }

type archiveFailWriteCloser struct {
	writeErr error
	closeErr error
}

func (w archiveFailWriteCloser) Write(data []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(data), nil
}
func (w archiveFailWriteCloser) Close() error { return w.closeErr }

type archiveZeroFailWriter struct{ err error }

func (w archiveZeroFailWriter) Write(data []byte) (int, error) {
	zero := len(data) > 0
	for _, value := range data {
		if value != 0 {
			zero = false
			break
		}
	}
	if zero {
		return 0, w.err
	}
	return len(data), nil
}

func TestCopyArchiveWrappersRoundTrip(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "src")
	writeCopyFile(t, filepath.Join(source, "a", "b"), "content", 0o640)
	if err := os.MkdirAll(filepath.Join(source, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/b", filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if err := WriteTreeArchive(root, source, true, false, &raw); err != nil {
		t.Fatalf("WriteTreeArchive = %v", err)
	}
	dest := filepath.Join(root, "dest")
	if err := ReadTreeArchive(root, dest, "src", true, false, -1, -1, bytes.NewReader(raw.Bytes())); err != nil {
		t.Fatalf("ReadTreeArchive new destination = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "a", "b")); err != nil || string(data) != "content" {
		t.Fatalf("tree file = %q, %v", data, err)
	}
	if link, err := os.Readlink(filepath.Join(dest, "link")); err != nil || link != "a/b" {
		t.Fatalf("tree link = %q, %v", link, err)
	}
	existing := t.TempDir()
	if err := ReadTreeArchive(root, existing, "copy", false, false, -1, -1, bytes.NewReader(raw.Bytes())); err != nil {
		t.Fatalf("ReadTreeArchive existing destination = %v", err)
	}
	if _, err := os.Stat(filepath.Join(existing, "copy", "a", "b")); err != nil {
		t.Fatalf("existing destination target = %v", err)
	}
	var stream bytes.Buffer
	if err := WriteStreamArchive(root, source, "/jail/src", false, &stream); err != nil {
		t.Fatalf("WriteStreamArchive = %v", err)
	}
	streamRoot := t.TempDir()
	streamDest := filepath.Join(streamRoot, "restored")
	if err := ReadStreamArchive(streamRoot, streamDest, false, -1, -1, bytes.NewReader(stream.Bytes())); err != nil {
		t.Fatalf("ReadStreamArchive = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(streamDest, "src", "a", "b")); err != nil || string(data) != "content" {
		t.Fatalf("stream file = %q, %v", data, err)
	}

	for _, base := range []string{"", ".", "..", "a/b", "bad\nname"} {
		if err := ReadTreeArchive(root, dest, base, true, false, -1, -1, bytes.NewReader(raw.Bytes())); !errors.Is(
			err, ErrInvalidOptions,
		) {
			t.Fatalf("invalid base %q error = %v", base, err)
		}
	}
	if err := ReadTreeArchive(root, dest, "src", true, false, -1, -1, strings.NewReader("bad")); err == nil {
		t.Fatal("malformed tree root accepted")
	}
	notRoot := tarArchive(t, tar.Header{Name: "other", Typeflag: tar.TypeDir, Mode: 0o755})
	if err := ReadTreeArchive(root, dest, "src", true, false, -1, -1, bytes.NewReader(notRoot)); !errors.Is(
		err, ErrInvalidOptions,
	) {
		t.Fatalf("non-root archive error = %v", err)
	}
	writeCopyFile(t, filepath.Join(root, "file-dest"), "x", 0o600)
	if err := ReadTreeArchive(root, filepath.Join(root, "file-dest"), "src", true, false, -1, -1,
		bytes.NewReader(raw.Bytes())); err == nil {
		t.Fatal("directory archive over file destination accepted")
	}
}

func TestWriteTreeArchiveErrors(t *testing.T) {
	boom := errors.New("boom")
	root := t.TempDir()
	source := filepath.Join(root, "file")
	writeCopyFile(t, source, "x", 0o600)
	ops := *defaultCopyOps()
	if err := writeTreeArchive(&ops, root, filepath.Join(root, "missing"), false, false, &bytes.Buffer{}); err == nil {
		t.Fatal("missing tree source accepted")
	}
	ops.lstat = func(string) (os.FileInfo, error) {
		info, err := os.Stat(source)
		return archiveFailInfo{info}, err
	}
	if err := writeTreeArchive(&ops, root, source, false, false, &bytes.Buffer{}); err == nil ||
		!strings.Contains(err.Error(), "archiving") {
		t.Fatalf("header info error = %v", err)
	}
	ops = *defaultCopyOps()
	if err := writeTreeArchive(&ops, root, source, false, false, &failingCopyWriter{limit: 0, err: boom}); err == nil ||
		!strings.Contains(err.Error(), "header") {
		t.Fatalf("header write error = %v", err)
	}
	ops.open = func(string) (io.ReadCloser, error) { return nil, boom }
	if err := writeTreeArchive(&ops, root, source, false, false, &bytes.Buffer{}); !errors.Is(err, boom) {
		t.Fatalf("open error = %v", err)
	}
	for _, closer := range []archiveErrReadCloser{
		{readErr: boom}, {closeErr: boom},
	} {
		ops = *defaultCopyOps()
		ops.open = func(string) (io.ReadCloser, error) { return closer, nil }
		if err := writeTreeArchive(&ops, root, source, false, false, &bytes.Buffer{}); err == nil {
			t.Fatal("stream copy error ignored")
		}
	}
	ops = *defaultCopyOps()
	if err := writeTreeArchive(&ops, root, source, false, false, &failingCopyWriter{limit: 0, err: boom}); err == nil {
		t.Fatal("header write failure ignored")
	}
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTreeArchive(&ops, root, dir, false, false, archiveZeroFailWriter{err: boom}); err == nil ||
		!strings.Contains(err.Error(), "closing archive output") {
		t.Fatalf("close write error = %v", err)
	}
}

func TestReadTreeArchiveValidationAndErrors(t *testing.T) {
	boom := errors.New("boom")
	root := t.TempDir()
	dirArchive := tarArchive(t, tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755})
	dest := filepath.Join(root, "dest")
	ops := *defaultCopyOps()
	ops.lstat = func(string) (os.FileInfo, error) { return nil, boom }
	if err := readTreeArchive(&ops, root, dest, "src", true, false, -1, -1,
		bytes.NewReader(dirArchive)); !errors.Is(err, boom) {
		t.Fatalf("root destination stat error = %v", err)
	}
	ops = *defaultCopyOps()
	blockedDest := filepath.Join(root, "blocked", "dest")
	ops.lstat = func(path string) (os.FileInfo, error) {
		if path == blockedDest {
			return nil, os.ErrNotExist
		}
		if path == filepath.Join(root, "blocked") {
			return nil, boom
		}
		return defaultCopyOps().lstat(path)
	}
	if err := readTreeArchive(&ops, root, blockedDest, "src", true, false, -1, -1,
		bytes.NewReader(dirArchive)); !errors.Is(err, boom) {
		t.Fatalf("jail parent error = %v", err)
	}
	ops = *defaultCopyOps()
	ops.mkdirAll = func(string, os.FileMode) error { return boom }
	if err := readTreeArchive(&ops, root, filepath.Join(root, "out"), "src", false, false, -1, -1,
		bytes.NewReader(dirArchive)); !errors.Is(err, boom) {
		t.Fatalf("host parent mkdir error = %v", err)
	}
	existing := t.TempDir()
	writeCopyFile(t, filepath.Join(existing, "x", "child"), "file", 0o600)
	conflict := tarArchive(t,
		tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "child", Typeflag: tar.TypeDir, Mode: 0o755},
	)
	if err := readTreeArchive(defaultCopyOps(), existing, existing, "x", true, false, -1, -1,
		bytes.NewReader(conflict)); err == nil {
		t.Fatal("dir over file accepted")
	}
	var ownerOps = *defaultCopyOps()
	ownerCalls := 0
	ownerOps.chown = func(string, int, int) error { ownerCalls++; return boom }
	if err := readTreeArchive(&ownerOps, root, dest, "src", true, true, -1, -1,
		bytes.NewReader(dirArchive)); !errors.Is(err, boom) || ownerCalls == 0 {
		t.Fatalf("directory owner error = %v calls=%d", err, ownerCalls)
	}
	ownerOps = *defaultCopyOps()
	ownerOps.chown = func(string, int, int) error { return boom }
	if err := readTreeArchive(&ownerOps, root, dest, "src", true, true, -1, -1,
		bytes.NewReader(tarArchive(t, tar.Header{Name: ".", Size: 1, Mode: 0o600}))); !errors.Is(err, boom) {
		t.Fatalf("file owner error = %v", err)
	}
	chmodOps := *defaultCopyOps()
	chmodOps.chmod = func(string, os.FileMode) error { return boom }
	if err := readTreeArchive(&chmodOps, root, dest, "src", true, false, -1, -1,
		bytes.NewReader(dirArchive)); !errors.Is(err, boom) {
		t.Fatalf("directory chmod error = %v", err)
	}
	if err := readTreeArchive(&chmodOps, root, dest, "src", true, false, -1, -1,
		bytes.NewReader(tarArchive(t, tar.Header{Name: ".", Size: 1, Mode: 0o600}))); !errors.Is(err, boom) {
		t.Fatalf("file chmod error = %v", err)
	}
	badEntries := [][]byte{
		tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "dup", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "dup", Typeflag: tar.TypeDir, Mode: 0o755}),
		tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../escape", Mode: 0o777}),
		tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "dev", Typeflag: tar.TypeChar, Mode: 0o600}),
	}
	for index, raw := range badEntries {
		if err := readTreeArchive(defaultCopyOps(), root, filepath.Join(root, "bad-dest"),
			"src", true, false, -1, -1, bytes.NewReader(raw)); err == nil {
			t.Fatalf("bad tree archive %d accepted", index)
		}
	}
	writeCopyFile(t, filepath.Join(root, "symlink-parent", "link"), "x", 0o600)
	regularEntry := tarArchive(t,
		tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "link", Size: 1, Mode: 0o600},
	)
	if err := readTreeArchive(defaultCopyOps(), root, filepath.Join(root, "symlink-parent"),
		"link", true, false, -1, -1, bytes.NewReader(regularEntry)); err == nil {
		t.Fatal("file over directory accepted")
	}
	if err := os.MkdirAll(filepath.Join(root, "dirs", "dir", "link"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := readTreeArchive(defaultCopyOps(), root, filepath.Join(root, "dirs"),
		"dir", true, false, -1, -1, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "x", Mode: 0o777},
		))); err == nil {
		t.Fatal("symlink over directory accepted")
	}
	writeCopyFile(t, filepath.Join(root, "dirs", "dir", "x"), "file", 0o600)
	if err := readTreeArchive(defaultCopyOps(), root, filepath.Join(root, "dirs"),
		"dir", true, false, -1, -1, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "x", Typeflag: tar.TypeDir, Mode: 0o755},
		))); err == nil {
		t.Fatal("directory over file accepted")
	}
	if err := os.MkdirAll(filepath.Join(root, "file-over", "x", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := readTreeArchive(defaultCopyOps(), root, filepath.Join(root, "file-over"),
		"x", true, false, -1, -1, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "a", Size: 1, Mode: 0o600},
		))); err == nil {
		t.Fatal("regular file over directory accepted")
	}
	// Truncated archive between entries and failed writers.
	valid := tarArchive(t,
		tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "file", Size: 8, Mode: 0o600},
	)
	if err := readTreeArchive(defaultCopyOps(), root, dest, "src", true, false, -1, -1,
		bytes.NewReader(valid[:1024+2])); err == nil {
		t.Fatal("truncated archive accepted")
	}
	if err := readTreeArchive(defaultCopyOps(), root, dest, "src", true, false, -1, -1,
		bytes.NewReader(valid[:512+100])); err == nil {
		t.Fatal("truncated archive header accepted")
	}
	mutationOps := *defaultCopyOps()
	mutationOps.symlink = func(string, string) error { return boom }
	if err := readTreeArchive(&mutationOps, root, filepath.Join(root, "sym"),
		"src", true, false, -1, -1, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "x", Typeflag: tar.TypeSymlink, Linkname: "y", Mode: 0o777},
		))); !errors.Is(err, boom) {
		t.Fatalf("symlink create error = %v", err)
	}
	createOps := *defaultCopyOps()
	createOps.create = func(string, os.FileMode) (io.WriteCloser, error) { return nil, boom }
	if err := readTreeArchive(&createOps, root, filepath.Join(root, "create"),
		"src", true, false, -1, -1, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "x", Size: 1, Mode: 0o600},
		))); !errors.Is(err, boom) {
		t.Fatalf("create error = %v", err)
	}
	for _, closer := range []archiveFailWriteCloser{
		{writeErr: boom}, {closeErr: boom},
	} {
		createOps = *defaultCopyOps()
		createOps.create = func(string, os.FileMode) (io.WriteCloser, error) { return closer, nil }
		if err := readTreeArchive(&createOps, root, filepath.Join(root, "write"),
			"src", true, false, -1, -1, bytes.NewReader(tarArchive(t,
				tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
				tar.Header{Name: "x", Size: 1, Mode: 0o600},
			))); err == nil {
			t.Fatal("file write error ignored")
		}
	}
	fallbackOps := *defaultCopyOps()
	chown, lchown := 0, 0
	fallbackOps.chown = func(string, int, int) error { chown++; return nil }
	fallbackOps.lchown = func(string, int, int) error { lchown++; return nil }
	if err := readTreeArchive(&fallbackOps, root, filepath.Join(root, "fallback"),
		"src", true, false, 1000, 1000, bytes.NewReader(tarArchive(t,
			tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "file", Size: 1, Mode: 0o600},
			tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "file", Mode: 0o777},
		))); err != nil || chown == 0 || lchown == 0 {
		t.Fatalf("fallback ownership = %v chown=%d lchown=%d", err, chown, lchown)
	}
	// Direct entry validation branches.
	seen := map[string]bool{}
	dirs := []treeArchiveDir{}
	created := []string{}
	for _, name := range []string{"", "/abs", "../x", "a//b", "bad\nname", ".."} {
		if err := extractTreeEntry(defaultCopyOps(), root, dest, true, false, -1, -1,
			tar.NewReader(bytes.NewReader(nil)), &tar.Header{Name: name, Uid: 0, Gid: 0,
				Typeflag: tar.TypeDir, Mode: 0o755}, seen, &created, &dirs); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("unsafe entry %q error = %v", name, err)
		}
	}
	seen = map[string]bool{"x": true}
	if err := extractTreeEntry(defaultCopyOps(), root, dest, true, false, -1, -1,
		tar.NewReader(bytes.NewReader(nil)), &tar.Header{Name: "x", Uid: 0, Gid: 0,
			Typeflag: tar.TypeDir, Mode: 0o755}, seen, &created, &dirs); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("duplicate entry error = %v", err)
	}
	for _, uid := range []int{-1, int(^uint32(0)) + 1} {
		if err := extractTreeEntry(defaultCopyOps(), root, dest, true, false, -1, -1,
			tar.NewReader(bytes.NewReader(nil)), &tar.Header{Name: "x", Uid: uid, Gid: 0,
				Typeflag: tar.TypeDir, Mode: 0o755}, map[string]bool{}, &created, &dirs); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("invalid owner %d error = %v", uid, err)
		}
	}
	if err := applyTreeOwner(defaultCopyOps(), "x", false, false, 0, 0, -1, -1); err != nil {
		t.Fatalf("default owner = %v", err)
	}
	ownerOps = *defaultCopyOps()
	ownerOps.chown = func(string, int, int) error { return boom }
	ownerOps.lchown = func(string, int, int) error { return boom }
	if err := applyTreeOwner(&ownerOps, "x", true, true, 0, 0, -1, -1); !errors.Is(err, boom) {
		t.Fatalf("archive link owner error = %v", err)
	}
	if err := applyTreeOwner(&ownerOps, "x", false, false, 0, 0, 1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("fallback owner error = %v", err)
	}
}

func TestStreamArchiveFallbackOwnership(t *testing.T) {
	boom := errors.New("boom")
	root := t.TempDir()
	dest := filepath.Join(root, "out")
	ops := *defaultCopyOps()
	ops.chown = func(string, int, int) error { return boom }
	if err := readStreamArchive(&ops, root, dest, CopyOptions{Stdin: bytes.NewReader(tarArchive(t))},
		1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("root fallback chown error = %v", err)
	}
	parentOps := *defaultCopyOps()
	parentOps.chown = func(path string, _, _ int) error {
		if strings.Contains(path, "nested") {
			return boom
		}
		return nil
	}
	if err := readStreamArchive(&parentOps, root, dest, CopyOptions{
		Stdin: bytes.NewReader(tarArchive(t, tar.Header{Name: "nested/file", Size: 1, Mode: 0o600})),
	}, 1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("parent fallback chown error = %v", err)
	}
	dirOps := *defaultCopyOps()
	dirOps.chown = func(path string, _, _ int) error {
		if strings.HasSuffix(path, "dir") {
			return boom
		}
		return nil
	}
	if err := readStreamArchive(&dirOps, root, dest, CopyOptions{
		Stdin: bytes.NewReader(tarArchive(t, tar.Header{Name: "dir", Typeflag: tar.TypeDir, Mode: 0o755})),
	}, 1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("directory fallback chown error = %v", err)
	}
	linkOps := *defaultCopyOps()
	linkOps.chown = func(string, int, int) error { return nil }
	linkOps.lchown = func(string, int, int) error { return boom }
	if err := readStreamArchive(&linkOps, root, dest, CopyOptions{
		Stdin: bytes.NewReader(tarArchive(t, tar.Header{
			Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777,
		})),
	}, 1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("symlink fallback lchown error = %v", err)
	}
	fileOps := *defaultCopyOps()
	fileOps.chown = func(path string, _, _ int) error {
		if strings.HasSuffix(path, "file") {
			return boom
		}
		return nil
	}
	if err := readStreamArchive(&fileOps, root, dest, CopyOptions{
		Stdin: bytes.NewReader(tarArchive(t, tar.Header{Name: "file", Size: 1, Mode: 0o600})),
	}, 1000, 1000); !errors.Is(err, boom) {
		t.Fatalf("file fallback chown error = %v", err)
	}
	okOps := *defaultCopyOps()
	chown, lchown := 0, 0
	okOps.chown = func(string, int, int) error { chown++; return nil }
	okOps.lchown = func(string, int, int) error { lchown++; return nil }
	if err := readStreamArchive(&okOps, root, filepath.Join(root, "owned"), CopyOptions{
		Stdin: bytes.NewReader(tarArchive(t,
			tar.Header{Name: "file", Size: 1, Mode: 0o600},
			tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "file", Mode: 0o777},
		)),
	}, 1000, 1000); err != nil || chown == 0 || lchown == 0 {
		t.Fatalf("fallback stream success = %v chown=%d lchown=%d", err, chown, lchown)
	}
}
