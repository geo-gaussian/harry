package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

type fakeCopyRemote struct {
	inCalls  int
	outCalls int
	inReq    CopyRemoteRequest
	outReq   CopyRemoteRequest
	in       func(CopyRemoteRequest, io.Reader) error
	out      func(CopyRemoteRequest, io.Writer) error
}

func (r *fakeCopyRemote) CopyIntoJail(
	_ context.Context, request CopyRemoteRequest, archive io.Reader,
) error {
	r.inCalls++
	r.inReq = request
	if r.in != nil {
		return r.in(request, archive)
	}
	return nil
}

func (r *fakeCopyRemote) CopyOutOfJail(
	_ context.Context, request CopyRemoteRequest, archive io.Writer,
) error {
	r.outCalls++
	r.outReq = request
	if r.out != nil {
		return r.out(request, archive)
	}
	return nil
}

func TestCopyRemoteHostToJailAndJailToHost(t *testing.T) {
	ctx := context.Background()
	f := newCopyFixture(t, jail.StateRunning)
	host := t.TempDir()
	hostFile := filepath.Join(host, "app.conf")
	writeCopyFile(t, hostFile, "hello", 0o640)
	remote := &fakeCopyRemote{}
	remote.in = func(request CopyRemoteRequest, archive io.Reader) error {
		dest := joinJailPath(f.root, request.Path)
		return readTreeArchive(defaultCopyOps(), f.root, dest, request.BaseName,
			true, request.Archive, -1, -1, archive)
	}
	f.service.WithRemote(remote)
	if err := f.service.Copy(ctx, hostFile, "demo:/etc/app.conf", CopyOptions{Archive: false}); err != nil {
		t.Fatalf("remote host->jail error: %v", err)
	}
	if remote.inCalls != 1 || remote.inReq.ID != f.record.ID || remote.inReq.Ref != f.record.Name ||
		remote.inReq.Dataset != f.record.Dataset || remote.inReq.Path != "/etc/app.conf" ||
		remote.inReq.BaseName != "app.conf" || remote.inReq.Stream ||
		remote.inReq.Archive || remote.inReq.FollowLink {
		t.Fatalf("request = %+v", remote.inReq)
	}
	if data, err := os.ReadFile(f.path(t, "etc/app.conf")); err != nil || string(data) != "hello" {
		t.Fatalf("jail file = %q, %v", data, err)
	}
	remote.out = func(request CopyRemoteRequest, archive io.Writer) error {
		return writeTreeArchive(defaultCopyOps(), f.root, joinJailPath(f.root, request.Path),
			true, request.FollowLink, archive)
	}
	if err := f.service.Copy(ctx, "demo:/etc/app.conf", host, CopyOptions{FollowLink: true}); err != nil {
		t.Fatalf("remote jail->host error: %v", err)
	}
	if remote.outCalls != 1 || remote.outReq.Path != "/etc/app.conf" ||
		remote.outReq.BaseName != "app.conf" || !remote.outReq.FollowLink || remote.outReq.Stream {
		t.Fatalf("out request = %+v", remote.outReq)
	}
	if data, err := os.ReadFile(filepath.Join(host, "app.conf")); err != nil || string(data) != "hello" {
		t.Fatalf("host file = %q, %v", data, err)
	}
	newDest := filepath.Join(host, "renamed")
	if err := f.service.Copy(ctx, "demo:/etc/app.conf", newDest, CopyOptions{}); err != nil {
		t.Fatalf("remote jail->host new destination error: %v", err)
	}
	if data, err := os.ReadFile(newDest); err != nil || string(data) != "hello" {
		t.Fatalf("renamed host file = %q, %v", data, err)
	}
	if len(f.store.events) == 0 || f.store.events[len(f.store.events)-1].Action != "jail.copy" {
		t.Fatalf("copy events = %+v", f.store.events)
	}
	f.service.WithRemote(nil)
}

func TestCopyRemoteStreamsAndDefaults(t *testing.T) {
	ctx := context.Background()
	f := newCopyFixture(t, jail.StateStopped)
	remote := &fakeCopyRemote{}
	f.service.WithRemote(remote)
	remote.in = func(request CopyRemoteRequest, archive io.Reader) error {
		if !request.Stream || request.Path != "/input" {
			return errors.New("unexpected request")
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return err
		}
		if string(data) != "input" {
			return errors.New("missing input")
		}
		return nil
	}
	if err := f.service.Copy(ctx, "-", "demo:/input", CopyOptions{
		Stdin: strings.NewReader("input"),
	}); err != nil {
		t.Fatalf("stream in error: %v", err)
	}
	oldIn := os.Stdin
	temp, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := temp.WriteString("input"); err != nil {
		t.Fatal(err)
	}
	if _, err := temp.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	os.Stdin = temp
	err = f.service.Copy(ctx, "-", "demo:/input", CopyOptions{})
	os.Stdin = oldIn
	_ = temp.Close()
	if err != nil {
		t.Fatalf("default stream in error: %v", err)
	}
	remote.out = func(request CopyRemoteRequest, archive io.Writer) error {
		if !request.Stream || request.Path != "/output" {
			return errors.New("unexpected request")
		}
		_, err := io.WriteString(archive, "output")
		return err
	}
	var out bytes.Buffer
	if err := f.service.Copy(ctx, "demo:/output", "-", CopyOptions{Stdout: &out}); err != nil ||
		out.String() != "output" {
		t.Fatalf("stream out = %q, %v", out.String(), err)
	}
	oldOut := os.Stdout
	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writePipe
	err = f.service.Copy(ctx, "demo:/output", "-", CopyOptions{})
	_ = writePipe.Close()
	data, _ := io.ReadAll(readPipe)
	_ = readPipe.Close()
	os.Stdout = oldOut
	if err != nil || string(data) != "output" {
		t.Fatalf("default stream out = %q, %v", data, err)
	}
	remote.out = func(CopyRemoteRequest, io.Writer) error { return errors.New("remote stream") }
	if err := f.service.Copy(ctx, "demo:/output", "-", CopyOptions{Stdout: &out}); err == nil {
		t.Fatal("stream out remote error ignored")
	}
}

func TestCopyRemoteErrorsAndBaseNames(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	f := newCopyFixture(t, jail.StateRunning)
	host := t.TempDir()
	hostFile := filepath.Join(host, "file")
	writeCopyFile(t, hostFile, "data", 0o600)
	remote := &fakeCopyRemote{}
	f.service.WithRemote(remote)
	remote.in = func(CopyRemoteRequest, io.Reader) error { return boom }
	if err := f.service.Copy(ctx, hostFile, "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("remote in error = %v", err)
	}
	if err := f.service.Copy(ctx, filepath.Join(host, "missing"), "demo:/x", CopyOptions{}); err == nil {
		t.Fatal("missing host source accepted")
	}
	remote.in = func(_ CopyRemoteRequest, archive io.Reader) error {
		_, readErr := io.ReadAll(archive)
		return readErr
	}
	f.service.ops.abs = func(string) (string, error) { return "", boom }
	if err := f.service.Copy(ctx, hostFile, "demo:/x", CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("host source abs error = %v", err)
	}
	f.service.ops.abs = func(string) (string, error) { return host, nil }
	remote.out = func(CopyRemoteRequest, io.Writer) error { return boom }
	if err := f.service.Copy(ctx, "demo:/x", filepath.Join(host, "out"), CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("remote out error = %v", err)
	}
	f.service.ops.abs = func(string) (string, error) { return "", boom }
	if err := f.service.Copy(ctx, "demo:/x", filepath.Join(host, "out"), CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("host destination abs error = %v", err)
	}
	f.service.ops.abs = func(string) (string, error) { return host, nil }
	remote.out = func(_ CopyRemoteRequest, archive io.Writer) error {
		_, writeErr := io.WriteString(archive, "invalid")
		return writeErr
	}
	if err := f.service.Copy(ctx, "demo:/x", filepath.Join(host, "badout"), CopyOptions{}); err == nil {
		t.Fatal("invalid remote archive accepted")
	}
	remote.out = func(request CopyRemoteRequest, archive io.Writer) error {
		if request.BaseName != "root" && request.Path == "/" {
			return errors.New("base")
		}
		if err := writeTreeArchive(defaultCopyOps(), f.root, f.path(t, "file"), true, false, archive); err != nil {
			return err
		}
		return boom
	}
	writeCopyFile(t, f.path(t, "file"), "data", 0o600)
	if err := f.service.Copy(ctx, "demo:/file", filepath.Join(host, "joined"), CopyOptions{}); !errors.Is(err, boom) {
		t.Fatalf("remote out joined error = %v", err)
	}
	if copyRemoteBase("/", "id") != "id" || copyRemoteBase("/", "") != "root" ||
		copyRemoteBase("/a", "id") != "a" || copyRemoteBase("x", "id") != "x" {
		t.Fatal("copyRemoteBase results are unexpected")
	}
}
