package build

import (
	"context"
	"io"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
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
}

// Result is the stable outcome of a successful build.
type Result struct {
	Selection jailfile.Selection
	Warnings  []jailfile.Warning
	Image     jail.Image
	Identity  string
}

// Service builds an image from a local build context.
type Service interface {
	Build(ctx context.Context, options Options) (Result, error)
}
