package jail

import (
	"context"
	"io"

	"github.com/geo-gaussian/harry/internal/runner"
)

// ConfigOwner reports that a jail manager owns helper runtime configuration.
type ConfigOwner interface {
	OwnsJailConfig() bool
}

// OwnsConfig reports whether manager owns jail configuration files.
func OwnsConfig(manager Manager) bool {
	owner, ok := manager.(ConfigOwner)
	return ok && owner.OwnsJailConfig()
}

// Attacher runs an interactive shell inside a running jail.
type Attacher interface {
	AttachShell(
		ctx context.Context, ref string, noStdin bool,
		stdin io.Reader, stdout, stderr io.Writer,
	) (int, error)
}

// TopManager runs the validated process listing inside a running jail.
type TopManager interface {
	Top(ctx context.Context, ref string, args []string, stdout io.Writer) (runner.Result, error)
}

// PauseManager suspends and resumes every process in a running jail.
type PauseManager interface {
	Pause(ctx context.Context, ref string) error
	Unpause(ctx context.Context, ref string) error
}

// Waiter waits for a stopped jail and reports its exit code.
type Waiter interface {
	Wait(ctx context.Context, ref, dataset string) (int, error)
}
