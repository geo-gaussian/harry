package helper

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

func (s *Server) prepareSocket() (net.Listener, error) {
	if serverGeteuid() != 0 {
		return nil, errors.New("helper server must run as root")
	}
	if err := validateServerDir(filepath.Dir(s.policy.Socket.Path), "helper socket directory"); err != nil {
		return nil, err
	}
	if err := validateServerDir(s.policy.State.Dir, "helper state directory"); err != nil {
		return nil, err
	}
	path := s.policy.Socket.Path
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%w: existing path is not a Unix socket", ErrUnsafeSocketPath)
		}
		if err := checkActiveSocket(path); err != nil {
			return nil, err
		}
		if err := serverRemove(path); err != nil {
			return nil, fmt.Errorf("removing stale helper socket: %w", err)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("inspecting helper socket: %w", err)
	}
	restore := setRestrictiveUmask()
	listener, err := serverListen(path)
	restore()
	if err != nil {
		return nil, fmt.Errorf("binding helper socket: %w", err)
	}
	fail := func(cause error) (net.Listener, error) {
		_ = listener.Close()
		if removeErr := serverRemove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			cause = errors.Join(cause, fmt.Errorf("cleaning up helper socket: %w", removeErr))
		}
		return nil, cause
	}
	if err := serverChown(path, 0, int(s.policy.Socket.GroupID)); err != nil {
		return fail(fmt.Errorf("setting helper socket ownership: %w", err))
	}
	if err := serverChmod(path, s.policy.Socket.Mode); err != nil {
		return fail(fmt.Errorf("setting helper socket mode: %w", err))
	}
	return listener, nil
}

func validateServerDir(path, label string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s must be a real directory", label)
	}
	uid, ok := serverOwner(info)
	if !ok || uid != 0 {
		return fmt.Errorf("%s must be owned by root", label)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s must not be group or world writable", label)
	}
	return nil
}

func checkActiveSocket(path string) error {
	conn, err := serverDial(path)
	if err == nil {
		_ = conn.Close()
		return ErrAlreadyRunning
	}
	if !staleSocketError(err) {
		return fmt.Errorf("checking active helper socket: %w", err)
	}
	return nil
}

func (s *Server) cleanupSocket() error {
	path := s.policy.Socket.Path
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspecting helper socket for cleanup: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: helper socket path changed", ErrUnsafeSocketPath)
	}
	if err := serverRemove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing helper socket: %w", err)
	}
	return nil
}
