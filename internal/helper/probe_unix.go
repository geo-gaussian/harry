//go:build unix

// cspell:ignore ELOOP EMLINK

package helper

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func newProbeCommand(ctx context.Context, peer PeerIdentity, executable string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{
		Uid: peer.UID, Gid: peer.GID, Groups: append([]uint32(nil), peer.Groups...),
	}}
	return cmd
}

func runProbeProcess(ctx context.Context, peer PeerIdentity, executable string, args []string) (int, error) {
	return executeProbeProcess(newProbeCommand(ctx, peer, executable, args))
}

func probeSourcePath(kind SourceKind, path string) int {
	if kind != SourceBind && kind != SourceCopy {
		return probeExitInvalidPath
	}
	if validateSourcePath(path) != nil {
		return probeExitInvalidPath
	}
	info, err := os.Lstat(path)
	if err != nil {
		return classifyProbeError(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) ||
		(kind == SourceBind && !info.IsDir()) {
		return probeExitInvalidPath
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if kind == SourceBind || info.IsDir() {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Open(path, flags, 0)
	if err != nil {
		return classifyProbeError(err)
	}
	_ = unix.Close(fd)
	if kind == SourceBind || info.IsDir() {
		if err := unix.Access(path, unix.R_OK|unix.X_OK); err != nil {
			return classifyProbeError(err)
		}
	}
	return probeExitOK
}

func classifyProbeError(err error) int {
	switch {
	case errors.Is(err, unix.ENOENT):
		return probeExitNotFound
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return probeExitDenied
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EMLINK), errors.Is(err, unix.ENOTDIR):
		return probeExitInvalidPath
	default:
		return probeExitFailed
	}
}
