package lifecycle

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func tarArchive(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	for _, header := range entries {
		entry := header
		if entry.Typeflag == 0 {
			entry.Typeflag = tar.TypeReg
		}
		if err := writer.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
		if entry.Typeflag == tar.TypeReg || entry.Typeflag == tar.TypeRegA {
			data := strings.Repeat("x", int(entry.Size))
			if _, err := writer.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

type failingCopyReader struct{ err error }

func (r failingCopyReader) Read([]byte) (int, error) { return 0, r.err }

type failingCopyWriter struct {
	limit int
	wrote int
	err   error
}

func (w *failingCopyWriter) Write(p []byte) (int, error) {
	if w.wrote+len(p) > w.limit {
		return 0, w.err
	}
	w.wrote += len(p)
	return len(p), nil
}

func TestCopyStreamRoundTripAndDefaults(t *testing.T) {
	f := newCopyFixture(t, jail.StateRunning)
	writeCopyFile(t, f.path(t, "etc/a"), "a", 0o640)
	writeCopyFile(t, f.path(t, "etc/dir/b"), "b", 0o600)
	if err := os.Symlink("a", f.path(t, "etc/link")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := f.service.Copy(context.Background(), "demo:/etc", "-", CopyOptions{Stdout: &out}); err != nil {
		t.Fatalf("stream out error: %v", err)
	}
	if out.Len() == 0 {
		t.Fatal("stream out produced no archive")
	}
	if err := f.service.Copy(context.Background(), "-", "demo:/restored",
		CopyOptions{Stdin: bytes.NewReader(out.Bytes())}); err != nil {
		t.Fatalf("stream in error: %v", err)
	}
	if data, err := os.ReadFile(f.path(t, "restored/etc/a")); err != nil || string(data) != "a" {
		t.Fatalf("restored file = %q, %v", data, err)
	}
	if link, err := os.Readlink(f.path(t, "restored/etc/link")); err != nil || link != "a" {
		t.Fatalf("restored link = %q, %v", link, err)
	}
	var single bytes.Buffer
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-", CopyOptions{Stdout: &single}); err != nil {
		t.Fatalf("single stream out error: %v", err)
	}
	if err := f.service.Copy(context.Background(), "-", "demo:/single",
		CopyOptions{Stdin: bytes.NewReader(single.Bytes())}); err != nil {
		t.Fatalf("single stream in error: %v", err)
	}
	if _, err := os.Stat(f.path(t, "single/a")); err != nil {
		t.Fatalf("single restored file: %v", err)
	}
	var rootArchive bytes.Buffer
	if err := f.service.Copy(context.Background(), "demo:/", "-",
		CopyOptions{Stdout: &rootArchive, FollowLink: true}); err != nil {
		t.Fatalf("root stream out error: %v", err)
	}

	// Archive ownership for stream-in entries.
	ops := *defaultCopyOps()
	chownCalls, lchownCalls := 0, 0
	ops.chown = func(string, int, int) error { chownCalls++; return nil }
	ops.lchown = func(string, int, int) error { lchownCalls++; return nil }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "-", "demo:/owned",
		CopyOptions{Stdin: bytes.NewReader(out.Bytes()), Archive: true}); err != nil {
		t.Fatalf("owned stream in error: %v", err)
	}
	if chownCalls == 0 || lchownCalls == 0 {
		t.Fatalf("stream ownership calls chown=%d lchown=%d", chownCalls, lchownCalls)
	}
	ops.chown = func(string, int, int) error { return errors.New("chown") }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "-", "demo:/owned2",
		CopyOptions{Stdin: bytes.NewReader(single.Bytes()), Archive: true}); err == nil {
		t.Fatal("stream chown failure ignored")
	}
	ops.chown = func(string, int, int) error { return nil }
	ops.lchown = func(string, int, int) error { return errors.New("lchown") }
	f.service.ops = &ops
	symlinkTar := tarArchive(t, tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777})
	if err := f.service.Copy(context.Background(), "-", "demo:/owned3",
		CopyOptions{Stdin: bytes.NewReader(symlinkTar), Archive: true}); err == nil {
		t.Fatal("stream lchown failure ignored")
	}

	// Nil streams fall back to process standard streams.
	f.service.ops = defaultCopyOps()
	tmp, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.Write(single.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut := os.Stdin, os.Stdout
	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin, os.Stdout = tmp, writePipe
	err = f.service.Copy(context.Background(), "-", "demo:/stdin-default", CopyOptions{})
	if err == nil {
		err = f.service.Copy(context.Background(), "demo:/etc/a", "-", CopyOptions{})
	}
	_ = writePipe.Close()
	_, _ = io.ReadAll(readPipe)
	os.Stdin, os.Stdout = oldIn, oldOut
	_ = tmp.Close()
	_ = readPipe.Close()
	if err != nil {
		t.Fatalf("default stream copy error: %v", err)
	}
}

func TestCopyStreamValidationAndErrors(t *testing.T) {
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	writeCopyFile(t, f.path(t, "etc/a"), "a", 0o600)
	if err := f.service.Copy(context.Background(), "-", "demo:/x",
		CopyOptions{Stdin: failingCopyReader{err: boom}}); !errors.Is(err, boom) {
		t.Fatalf("read input error = %v", err)
	}
	if err := f.service.Copy(context.Background(), "-", "demo:/x",
		CopyOptions{Stdin: strings.NewReader("not a tar")}); err == nil {
		t.Fatal("malformed archive accepted")
	}
	truncated := tarArchive(t, tar.Header{Name: "a", Size: 3, Mode: 0o600})
	if err := f.service.Copy(context.Background(), "-", "demo:/x",
		CopyOptions{Stdin: bytes.NewReader(truncated[:514])}); err == nil {
		t.Fatal("truncated archive accepted")
	}
	badArchives := [][]byte{
		tarArchive(t, tar.Header{Name: "/abs", Size: 0, Mode: 0o600}),
		tarArchive(t, tar.Header{Name: "../escape", Size: 0, Mode: 0o600}),
		tarArchive(t, tar.Header{Name: "a//b", Size: 0, Mode: 0o600}),
		tarArchive(t, tar.Header{Name: "bad\nname", Size: 0, Mode: 0o600}),
		tarArchive(t, tar.Header{Name: "dup", Size: 0}, tar.Header{Name: "dup", Size: 0}),
		tarArchive(t, tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "", Mode: 0o777}),
		tarArchive(t, tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/abs", Mode: 0o777}),
		tarArchive(t, tar.Header{Name: "a/link", Typeflag: tar.TypeSymlink, Linkname: "../..", Mode: 0o777}),
		tarArchive(t, tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "a", Mode: 0o600}),
		tarArchive(t, tar.Header{Name: "dev", Typeflag: tar.TypeChar, Mode: 0o600}),
	}
	for index, archive := range badArchives {
		if err := f.service.Copy(context.Background(), "-", "demo:/bad",
			CopyOptions{Stdin: bytes.NewReader(archive)}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("bad archive %d error = %v", index, err)
		}
	}

	// Stream-out source failures.
	if err := f.service.Copy(context.Background(), "demo:/missing", "-",
		CopyOptions{Stdout: &bytes.Buffer{}}); err == nil {
		t.Fatal("missing stream source accepted")
	}
	ops := *defaultCopyOps()
	ops.open = func(string) (io.ReadCloser, error) { return nil, boom }
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-",
		CopyOptions{Stdout: &bytes.Buffer{}}); !errors.Is(err, boom) {
		t.Fatalf("stream open error = %v", err)
	}
	ops.open = func(string) (io.ReadCloser, error) {
		return struct {
			io.Reader
			io.Closer
		}{failingCopyReader{err: boom}, io.NopCloser(strings.NewReader(""))}, nil
	}
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-",
		CopyOptions{Stdout: &bytes.Buffer{}}); !errors.Is(err, boom) {
		t.Fatalf("stream copy error = %v", err)
	}
	ops.open = func(string) (io.ReadCloser, error) {
		return struct {
			io.Reader
			io.Closer
		}{strings.NewReader("x"), fakeCopyReader{err: boom}}, nil
	}
	f.service.ops = &ops
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-",
		CopyOptions{Stdout: &bytes.Buffer{}}); !errors.Is(err, boom) {
		t.Fatalf("stream close error = %v", err)
	}
	f.service.ops = defaultCopyOps()
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-",
		CopyOptions{Stdout: &failingCopyWriter{limit: 0, err: boom}}); !errors.Is(err, boom) {
		t.Fatalf("stream header write error = %v", err)
	}
	if err := f.service.Copy(context.Background(), "demo:/etc/a", "-",
		CopyOptions{Stdout: &failingCopyWriter{limit: 1024, err: boom}}); !errors.Is(err, boom) {
		t.Fatalf("stream close write error = %v", err)
	}

	// Stream-in destination and mutation failures.
	if err := os.Symlink(t.TempDir(), f.path(t, "linkparent")); err != nil {
		t.Fatal(err)
	}
	emptyTar := tarArchive(t)
	if err := f.service.Copy(context.Background(), "-", "demo:/linkparent/out",
		CopyOptions{Stdin: bytes.NewReader(emptyTar)}); err == nil {
		t.Fatal("stream destination through symlink succeeded")
	}
	writeCopyFile(t, f.path(t, "existing-file"), "x", 0o600)
	if err := f.service.Copy(context.Background(), "-", "demo:/existing-file",
		CopyOptions{Stdin: bytes.NewReader(emptyTar)}); err == nil {
		t.Fatal("stream destination over file succeeded")
	}
	writeCopyFile(t, f.path(t, "outparent/bad"), "x", 0o600)
	childTar := tarArchive(t, tar.Header{Name: "bad/child", Size: 0, Mode: 0o600})
	if err := f.service.Copy(context.Background(), "-", "demo:/outparent",
		CopyOptions{Stdin: bytes.NewReader(childTar)}); err == nil {
		t.Fatal("stream child through file parent succeeded")
	}
	dirConflictTar := tarArchive(t, tar.Header{Name: "conflict", Typeflag: tar.TypeDir, Mode: 0o755})
	if err := os.MkdirAll(f.path(t, "out-conflict"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCopyFile(t, f.path(t, "out-conflict/conflict"), "x", 0o600)
	if err := f.service.Copy(context.Background(), "-", "demo:/out-conflict",
		CopyOptions{Stdin: bytes.NewReader(dirConflictTar)}); err == nil {
		t.Fatal("archive directory over file succeeded")
	}
	fileTar := tarArchive(t, tar.Header{Name: "item", Size: 1, Mode: 0o600})
	if err := os.MkdirAll(f.path(t, "out-dir/item"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Copy(context.Background(), "-", "demo:/out-dir",
		CopyOptions{Stdin: bytes.NewReader(fileTar)}); err == nil {
		t.Fatal("archive file over directory succeeded")
	}
	if err := os.MkdirAll(f.path(t, "out-symlink/item"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkItemTar := tarArchive(t, tar.Header{Name: "item", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777})
	if err := f.service.Copy(context.Background(), "-", "demo:/out-symlink",
		CopyOptions{Stdin: bytes.NewReader(symlinkItemTar)}); err == nil {
		t.Fatal("archive symlink over directory succeeded")
	}
	symlinkTar := tarArchive(t, tar.Header{Name: "sl", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777})
	mutationCases := []struct {
		name        string
		archive     []byte
		ops         func(*copyOps)
		archiveMode bool
	}{
		{name: "symlink", archive: symlinkTar,
			ops: func(o *copyOps) { o.symlink = func(string, string) error { return boom } }},
		{name: "create", archive: fileTar, ops: func(o *copyOps) {
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return nil, boom }
		}},
		{name: "write", archive: fileTar, ops: func(o *copyOps) {
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return fakeCopyWriter{writeErr: boom}, nil }
		}},
		{name: "close", archive: fileTar, ops: func(o *copyOps) {
			o.create = func(string, os.FileMode) (io.WriteCloser, error) { return fakeCopyWriter{closeErr: boom}, nil }
		}},
		{name: "chmod", archive: fileTar,
			ops: func(o *copyOps) { o.chmod = func(string, os.FileMode) error { return boom } }},
		{name: "dir chmod", archive: dirConflictTar,
			ops: func(o *copyOps) { o.chmod = func(string, os.FileMode) error { return boom } }},
	}
	for _, testCase := range mutationCases {
		t.Run(testCase.name, func(t *testing.T) {
			f.service.ops = defaultCopyOps()
			testCase.ops(f.service.ops)
			dest := "demo:/mut-" + testCase.name + "/x"
			if testCase.name == "dir chmod" {
				dest = "demo:/mut-dir"
			}
			if err := f.service.Copy(context.Background(), "-", dest,
				CopyOptions{Stdin: bytes.NewReader(testCase.archive), Archive: testCase.archiveMode}); err == nil {
				t.Fatal("mutation failure ignored")
			}
		})
	}
}
