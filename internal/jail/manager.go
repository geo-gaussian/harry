package jail

import (
	"context"
	"io"
	"time"

	"github.com/geo-gaussian/harry/internal/runner"
)

// Params is everything the jail adapter needs to start one jail.
type Params struct {
	ID               string
	Name             string
	Path             string
	Hostname         string
	IP4Addr          string
	NetworkMode      NetworkMode
	Networks         []NetworkEndpoint
	PublishedPorts   bool
	PrimaryNetworkID string
	DevfsRuleset     string
	Capabilities     []Capability
	RuntimeMode      RuntimeMode
	Command          []string
	Env              map[string]string
	WorkDir          string
	UserID           *int
	GroupID          *int
	Dataset          string
	ConfigPath       string
	LogPath          string
	// LogWriter receives captured jail output instead of LogPath when set.
	LogWriter io.Writer
	// Attach selects the placeholder launcher for an attached entry-point run.
	Attach bool
	// Allow lists jail allow.* parameters without the "allow." prefix.
	Allow []string
}

// Runtime is one running jail as reported by the host.
type Runtime struct {
	JID  int    `json:"jid"`
	Name string `json:"name"`
	Path string `json:"path"`
	IP   string `json:"ip"`
}

// Manager starts, lists and stops jails.
//
// The adapter renders the per-jail configuration file, starts with
// jail -f <file> -c, reads jls --libxo json for status and runs jexec for
// Exec. It does not allocate addresses, choose names or write state.
type Manager interface {
	Start(ctx context.Context, params Params) (jid int, err error)
	List(ctx context.Context) ([]Runtime, error)
	Exec(ctx context.Context, ref string, command []string, attached bool) (runner.Result, error)
	Stop(ctx context.Context, ref string, signal string, timeout time.Duration) error
	Remove(ctx context.Context, ref string) error
	Unmount(ctx context.Context, path string) error
}
