package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

// SourceKind identifies how a caller-supplied host source will be used.
type SourceKind string

const (
	SourceBind SourceKind = "bind"
	SourceCopy SourceKind = "copy"
)
const (
	probeChildArgument   = "__harry-helper-source-probe"
	probeExitOK          = 0
	probeExitDenied      = 10
	probeExitNotFound    = 11
	probeExitInvalidPath = 12
	probeExitUnsupported = 13
	probeExitFailed      = 14
)

type probeProcessRunner func(context.Context, PeerIdentity, string, []string) (int, error)

// SourceProber verifies sources in a credential-dropped subprocess.
type SourceProber struct {
	executable func() (string, error)
	run        probeProcessRunner
}

// NewSourceProber executes the current binary in its hidden probe child mode.
func NewSourceProber() *SourceProber {
	return &SourceProber{executable: os.Executable, run: runProbeProcess}
}

// Probe verifies path as the peer for bind directory or copy file/directory use.
func (p *SourceProber) Probe(ctx context.Context, peer PeerIdentity, kind SourceKind, path string) error {
	if ctx == nil || ctx.Err() != nil {
		return protocol.ErrorDetail{Code: protocol.CodeCancelled, Message: "source probe cancelled"}
	}
	if kind != SourceBind && kind != SourceCopy {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "source probe kind must be bind or copy"}
	}
	if err := validateSourcePath(path); err != nil {
		return protocol.ErrorDetail{Code: protocol.CodeInvalidPath, Message: err.Error()}
	}
	if p == nil || p.executable == nil || p.run == nil {
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "source probe is not configured"}
	}
	executable, err := p.executable()
	if err != nil {
		return fmt.Errorf("resolving helper executable: %w", err)
	}
	code, err := p.run(ctx, peer, executable, []string{probeChildArgument, string(kind), path})
	if err != nil {
		return fmt.Errorf("probing %s source: %w", kind, err)
	}
	return sourceProbeResult(code)
}

// RunSourceProbeChild handles the hidden source probe child entry point.
func RunSourceProbeChild(args []string) (int, bool) {
	if len(args) == 0 || args[0] != probeChildArgument {
		return 0, false
	}
	if len(args) != 3 {
		return probeExitInvalidPath, true
	}
	kind := SourceKind(args[1])
	if kind != SourceBind && kind != SourceCopy {
		return probeExitInvalidPath, true
	}
	return probeSourcePath(kind, args[2]), true
}

func validateSourcePath(value string) error {
	if _, err := validatePath("source path", value); err != nil {
		return err
	}
	if filepath.Dir(value) == value {
		return errors.New("source path must not be the filesystem root")
	}
	return nil
}

var probeResults = map[int]protocol.ErrorDetail{
	probeExitDenied:      {Code: protocol.CodeUnauthorized, Message: "peer cannot access source path"},
	probeExitNotFound:    {Code: protocol.CodeNotFound, Message: "source path does not exist"},
	probeExitInvalidPath: {Code: protocol.CodeInvalidPath, Message: "source path is invalid or unsupported"},
	probeExitUnsupported: {Code: protocol.CodeUnavailable, Message: "source probing is not supported on this platform"},
}

func sourceProbeResult(code int) error {
	if code == probeExitOK {
		return nil
	}
	if detail, ok := probeResults[code]; ok {
		return detail
	}
	return protocol.ErrorDetail{
		Code:    protocol.CodeInternal,
		Message: fmt.Sprintf("source probe failed with exit code %d", code),
	}
}

func executeProbeProcess(cmd *exec.Cmd) (int, error) {
	err := cmd.Run()
	if err == nil {
		return probeExitOK, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 0, err
}
