package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// CopyOptions controls one host/jail copy.
type CopyOptions struct {
	Archive    bool
	FollowLink bool
	Quiet      bool
	Stdin      io.Reader
	Stdout     io.Writer
}

type copyEndpoint struct {
	ref, path string
	isJail    bool
	stream    bool
}

type copyOps struct {
	abs       func(string) (string, error)
	lstat     func(string) (os.FileInfo, error)
	readLink  func(string) (string, error)
	open      func(string) (io.ReadCloser, error)
	create    func(string, os.FileMode) (io.WriteCloser, error)
	mkdirAll  func(string, os.FileMode) error
	remove    func(string) error
	removeAll func(string) error
	symlink   func(string, string) error
	chmod     func(string, os.FileMode) error
	chown     func(string, int, int) error
	lchown    func(string, int, int) error
	readDir   func(string) ([]os.DirEntry, error)
}

func defaultCopyOps() *copyOps {
	return &copyOps{
		abs: filepath.Abs, lstat: os.Lstat, readLink: os.Readlink,
		open: func(name string) (io.ReadCloser, error) { return os.Open(name) },
		create: func(name string, mode os.FileMode) (io.WriteCloser, error) {
			return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		},
		mkdirAll: os.MkdirAll, remove: os.Remove, removeAll: os.RemoveAll,
		symlink: os.Symlink, chmod: os.Chmod, chown: os.Chown, lchown: os.Lchown,
		readDir: os.ReadDir,
	}
}

// CopyService copies files and directories between the host and a jail.
type CopyService struct {
	reconciler ReconcileService
	datasets   zfs.Manager
	store      state.Store
	ops        *copyOps
	remote     CopyRemote
}

// NewCopy returns a copy service over reconciled state and the dataset adapter.
func NewCopy(reconciler ReconcileService, datasets zfs.Manager, store state.Store) *CopyService {
	return &CopyService{reconciler: reconciler, datasets: datasets, store: store, ops: defaultCopyOps()}
}

// WithRemote configures a helper-backed jail transfer implementation. A nil
// remote keeps local host filesystem copying.
func (s *CopyService) WithRemote(remote CopyRemote) *CopyService {
	s.remote = remote
	return s
}

// Copy copies between exactly one jail endpoint and one host endpoint.
func (s *CopyService) Copy(ctx context.Context, src, dst string, options CopyOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := parseCopyEndpoint(src, "source")
	if err != nil {
		return err
	}
	dest, err := parseCopyEndpoint(dst, "destination")
	if err != nil {
		return err
	}
	if source.isJail == dest.isJail {
		return fmt.Errorf("%w: cp needs exactly one host or jail endpoint", ErrInvalidOptions)
	}
	records, err := s.reconciler.Reconcile(ctx)
	if err != nil {
		return err
	}
	jailEnd := source
	if dest.isJail {
		jailEnd = dest
	}
	target, err := resolveJail(records, jailEnd.ref)
	if err != nil {
		return err
	}
	switch target.State {
	case jail.StateRunning, jail.StatePaused, jail.StateStopped:
	default:
		return fmt.Errorf("%w: %s is %s", ErrInvalidOptions, jailEnd.ref, target.State)
	}
	jailPath, err := cleanJailPath(jailEnd.path)
	if err != nil {
		return err
	}
	detail := map[string]any{"jail_path": jailPath, "archive": options.Archive, "follow_link": options.FollowLink}
	if source.stream || dest.stream {
		if source.stream {
			detail["stream"] = "in"
		} else {
			detail["stream"] = "out"
		}
		if s.remote != nil {
			streamErr := s.copyRemote(ctx, target, jailPath, source, dest, options)
			if streamErr != nil {
				return errors.Join(streamErr, s.recordCopy(ctx, target.ID, state.OutcomeFailure, detail))
			}
			return s.recordCopy(ctx, target.ID, state.OutcomeSuccess, detail)
		}
	}
	if s.remote != nil {
		copyErr := s.copyRemote(ctx, target, jailPath, source, dest, options)
		if copyErr != nil {
			return errors.Join(copyErr, s.recordCopy(ctx, target.ID, state.OutcomeFailure, detail))
		}
		return s.recordCopy(ctx, target.ID, state.OutcomeSuccess, detail)
	}
	root, err := s.jailRoot(ctx, target)
	if err != nil {
		return err
	}
	jailAbs := joinJailPath(root, jailPath)
	if source.stream || dest.stream {
		var streamErr error
		if source.stream {
			streamErr = s.copyStreamIn(jailAbs, root, options)
		} else {
			streamErr = s.copyStreamOut(jailAbs, jailPath, root, options)
		}
		if streamErr != nil {
			return errors.Join(streamErr, s.recordCopy(ctx, target.ID, state.OutcomeFailure, detail))
		}
		return s.recordCopy(ctx, target.ID, state.OutcomeSuccess, detail)
	}
	var copyErr error
	if source.isJail {
		entries, err := collectCopyTree(s.ops, jailAbs, root, true, options.FollowLink)
		if err == nil {
			hostAbs, absErr := s.ops.abs(dest.path)
			if absErr != nil {
				err = fmt.Errorf("resolving destination %s: %w", dest.path, absErr)
			} else {
				err = writeCopyTree(s.ops, entries, jailAbs, hostAbs, "", false, options.Archive)
			}
		}
		copyErr = err
	} else {
		hostAbs, absErr := s.ops.abs(source.path)
		var entries []copyTreeEntry
		if absErr != nil {
			copyErr = fmt.Errorf("resolving source %s: %w", source.path, absErr)
		} else {
			entries, copyErr = collectCopyTree(s.ops, hostAbs, "/", false, options.FollowLink)
		}
		if copyErr == nil {
			copyErr = writeCopyTree(s.ops, entries, hostAbs, jailAbs, root, true, options.Archive)
		}
	}
	if copyErr != nil {
		return errors.Join(copyErr, s.recordCopy(ctx, target.ID, state.OutcomeFailure, detail))
	}
	return s.recordCopy(ctx, target.ID, state.OutcomeSuccess, detail)
}

func (s *CopyService) jailRoot(ctx context.Context, target jail.Jail) (string, error) {
	if target.Dataset == "" {
		return "", fmt.Errorf("%w: jail %s has no dataset", ErrInvalidOptions, target.Name)
	}
	mounted, err := s.datasets.GetProperty(ctx, target.Dataset, "mounted")
	if err != nil {
		return "", fmt.Errorf("checking mount of %s: %w", target.Dataset, err)
	}
	if mounted != "yes" {
		return "", fmt.Errorf("dataset %s is not mounted", target.Dataset)
	}
	root, err := s.datasets.GetProperty(ctx, target.Dataset, "mountpoint")
	if err != nil {
		return "", fmt.Errorf("reading mountpoint of %s: %w", target.Dataset, err)
	}
	if !usableMountpoint(root) {
		return "", fmt.Errorf("dataset %s has an unusable mountpoint %q", target.Dataset, root)
	}
	return filepath.Clean(root), nil
}

func (s *CopyService) recordCopy(ctx context.Context, id, outcome string, detail map[string]any) error {
	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state to record jail.copy: %w", err)
	}
	defer func() { _ = unlock() }()
	if err := s.store.AppendEvent(ctx, state.Event{
		Action: "jail.copy", Subject: id, Outcome: outcome, Detail: state.SafeDetail(detail),
	}); err != nil {
		return fmt.Errorf("recording jail.copy for %s: %w", id, err)
	}
	return nil
}

func parseCopyEndpoint(value, label string) (copyEndpoint, error) {
	if value == "" || copyHasControl(value) {
		return copyEndpoint{}, fmt.Errorf("%w: %s path is empty or contains control characters", ErrInvalidOptions, label)
	}
	if value == "-" {
		return copyEndpoint{stream: true}, nil
	}
	ref, rest, found := strings.Cut(value, ":")
	if found {
		if !jail.ValidName(ref) || rest == "" {
			return copyEndpoint{}, fmt.Errorf("%w: malformed jail %s %q", ErrInvalidOptions, label, value)
		}
		return copyEndpoint{ref: ref, path: rest, isJail: true}, nil
	}
	return copyEndpoint{path: value}, nil
}

func cleanJailPath(value string) (string, error) {
	if value == "" || !strings.HasPrefix(value, "/") || copyHasControl(value) {
		return "", fmt.Errorf("%w: jail path %q must be an absolute path", ErrInvalidOptions, value)
	}
	if path.Clean(value) != value {
		return "", fmt.Errorf("%w: jail path %q must not contain traversal", ErrInvalidOptions, value)
	}
	return value, nil
}

func joinJailPath(root, jailPath string) string {
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(jailPath, "/")))
}

func copyHasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}
