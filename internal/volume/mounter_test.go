package volume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

func TestHostMounterValidate(t *testing.T) {
	source := t.TempDir()
	file := filepath.Join(t.TempDir(), "file")
	pruneCheck(t, os.WriteFile(file, []byte("x"), 0o600) == nil, "write file")
	mounter := NewHostMounter(runner.NewFake())
	valid := []jail.Mount{
		{Source: source, Destination: "/data", Type: jail.MountTypeVolume},
		{Source: source, Destination: "/bind", Type: jail.MountTypeBind},
	}
	pruneCheck(t, mounter.Validate(context.Background(), valid) == nil &&
		mounter.Validate(context.Background(), nil) == nil, "valid mounts")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	pruneCheck(t, errors.Is(mounter.Validate(cancelled, nil), context.Canceled), "cancelled validation")
	for _, mount := range []jail.Mount{
		{Source: source, Destination: "/data", Type: "other"},
		{Source: "/", Destination: "/data", Type: jail.MountTypeBind},
		{Source: "/host/../data", Destination: "/data", Type: jail.MountTypeBind},
		{Source: source, Destination: "/", Type: jail.MountTypeBind},
		{Source: filepath.Join(t.TempDir(), "missing"), Destination: "/data", Type: jail.MountTypeBind},
		{Source: file, Destination: "/data", Type: jail.MountTypeBind},
	} {
		err := mounter.Validate(context.Background(), []jail.Mount{mount})
		pruneCheck(t, errors.Is(err, ErrInvalidMount), "invalid %+v error = %v", mount, err)
	}
}
func TestHostMounterMountsAndUnmounts(t *testing.T) {
	root := t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	fake := runner.NewFake()
	mounter := NewHostMounter(fake)
	mounts := []jail.Mount{
		{Source: first, Destination: "/data", Type: jail.MountTypeVolume, ReadOnly: true},
		{Source: second, Destination: "/bind", Type: jail.MountTypeBind},
	}
	pruneCheck(t, mounter.MountAll(context.Background(), root, mounts) == nil, "MountAll")
	pruneCheck(t, mounter.UnmountAll(context.Background(), root, mounts) == nil, "UnmountAll")
	calls := fake.Calls()
	wantArgs := []string{
		"-t nullfs -o ro " + first + " " + filepath.Join(root, "data"),
		"-t nullfs " + second + " " + filepath.Join(root, "bind"),
		"-f " + filepath.Join(root, "bind"), "-f " + filepath.Join(root, "data"),
	}
	pruneCheck(t, len(calls) == len(wantArgs), "calls = %+v", calls)
	for index, want := range wantArgs {
		pruneCheck(t, strings.Join(calls[index].Args, " ") == want, "call %d = %v, want %s", index, calls[index].Args, want)
	}
	pruneCheck(t, mounter.MountAll(context.Background(), root, nil) == nil &&
		mounter.UnmountAll(context.Background(), root, nil) == nil, "empty mounts")
	for _, bad := range []string{"", "/", "relative", "/root/../x", "/root\n"} {
		err := mounter.MountAll(context.Background(), bad, mounts)
		pruneCheck(t, errors.Is(err, ErrInvalidMount), "mount bad root %q error = %v", bad, err)
		err = mounter.UnmountAll(context.Background(), bad, mounts)
		pruneCheck(t, errors.Is(err, ErrInvalidMount), "unmount bad root %q error = %v", bad, err)
	}
}
func TestHostMounterFailuresAndCleanup(t *testing.T) {
	root := t.TempDir()
	source := t.TempDir()
	boom := errors.New("boom")
	mount := jail.Mount{Source: source, Destination: "/data", Type: jail.MountTypeBind}
	mounter := NewHostMounter(runner.NewFake())
	mounter.stat = func(string) (os.FileInfo, error) { return nil, boom }
	err := mounter.MountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, errors.Is(err, boom) && errors.Is(err, ErrInvalidMount), "validate error = %v", err)
	mounter = NewHostMounter(runner.NewFake())
	mounter.mkdirAll = func(string, os.FileMode) error { return boom }
	err = mounter.MountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, errors.Is(err, boom) && errors.Is(err, ErrInvalidMount), "mkdir error = %v", err)
	mounter = NewHostMounter(runner.NewFake(runner.Response{Err: boom}))
	err = mounter.MountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, errors.Is(err, boom), "runner mount error = %v", err)
	mounter = NewHostMounter(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("permission denied\n")}))
	err = mounter.MountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, err != nil && strings.Contains(err.Error(), "permission denied"), "mount exit error = %v", err)
	fake := runner.NewFake(runner.Response{}, runner.Response{ExitCode: 1, Stderr: []byte("second failed")},
		runner.Response{ExitCode: 1, Stderr: []byte("cleanup failed")})
	mounter = NewHostMounter(fake)
	err = mounter.MountAll(context.Background(), root, []jail.Mount{mount,
		{Source: source, Destination: "/other", Type: jail.MountTypeBind}})
	pruneCheck(t, err != nil && strings.Contains(err.Error(), "second failed") &&
		strings.Contains(err.Error(), "cleanup failed"), "partial mount error = %v", err)
	calls := fake.Calls()
	pruneCheck(t, len(calls) == 3 && strings.Join(calls[2].Args, " ") == "-f "+filepath.Join(root, "data"),
		"partial calls = %+v", calls)
	badMount := jail.Mount{Source: source, Destination: "/", Type: jail.MountTypeBind}
	pruneCheck(t, NewHostMounter(runner.NewFake()).UnmountAll(context.Background(), root,
		[]jail.Mount{badMount, mount}) != nil, "invalid destination unmount")
	mounter = NewHostMounter(runner.NewFake(runner.Response{Err: boom}))
	err = mounter.UnmountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, errors.Is(err, boom), "runner unmount error = %v", err)
	mounter = NewHostMounter(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("busy\n")}))
	err = mounter.UnmountAll(context.Background(), root, []jail.Mount{mount})
	pruneCheck(t, err != nil && strings.Contains(err.Error(), "busy"), "unmount exit error = %v", err)
	mounter = NewHostMounter(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("target: not mounted\n")}))
	pruneCheck(t, mounter.UnmountAll(context.Background(), root, []jail.Mount{mount}) == nil,
		"not-mounted unmount should be ignored")
}
