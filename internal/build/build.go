package build

import (
	"context"
	"io"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

// ProgressMode selects how build progress is rendered.
type ProgressMode string

const (
	ProgressModeAuto    ProgressMode = "auto"
	ProgressModePlain   ProgressMode = "plain"
	ProgressModeTTY     ProgressMode = "tty"
	ProgressModeRawJSON ProgressMode = "rawjson"
)

// Options is everything one local build invocation needs.
type Options struct {
	ContextDir   string
	FilePath     string
	FileSet      bool
	Tag          string
	NoCache      bool
	StrictDocker bool
	StrictBSD    bool
	DatasetRoot  string
	DataDir      string
	Subnet       string
	Loopback     string
	DevfsRuleset string
	Progress     io.Writer
	ProgressMode ProgressMode
	// ProgressTerminal reports whether stdout is a terminal for auto/tty modes.
	ProgressTerminal bool
	Quiet            bool
	// KeepRunOutput retains successful RUN lines in terminal scrollback.
	KeepRunOutput bool
}

// Result is the stable outcome of a successful build.
type Result struct {
	Selection jailfile.Selection
	Warnings  []jailfile.Warning
	Image     jail.Image
	Identity  string

	// ProgressStreamed reports that the build rendered its own result line.
	ProgressStreamed bool
}

// Service builds an image from a local build context.
type Service interface {
	Build(ctx context.Context, options Options) (Result, error)
}
