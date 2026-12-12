// Package host inspects and prepares the FreeBSD host.
package host

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

// SupportedRelease is the FreeBSD release branch this binary accepts. Any
// -pN patch level is accepted.
const SupportedRelease = "14.5-RELEASE"

// Error classes reported by the host checks.
var (
	// ErrUnsupportedPlatform reports a CPU architecture outside amd64 and arm64.
	ErrUnsupportedPlatform = errors.New("unsupported host architecture")
	// ErrUnsupportedRelease reports a release outside the pinned branch.
	ErrUnsupportedRelease = errors.New("unsupported FreeBSD release")
	// ErrVersionMismatch reports a running kernel and installed userland on
	// different releases.
	ErrVersionMismatch = errors.New("kernel and userland releases differ")
)

// Assessment is the outcome of the version policy.
type Assessment struct {
	Warnings []string
}

// Assess applies the pinned-release policy to a probed version. A release or
// branch mismatch between the running kernel and installed userland is an
// error; a newer installed kernel is a reboot-pending warning; a value that
// cannot be parsed is a best-effort warning.
func Assess(version Version) (Assessment, error) {
	if version.Machine != "amd64" && version.Machine != "arm64" {
		return Assessment{}, fmt.Errorf("%w: %q is not amd64 or arm64",
			ErrUnsupportedPlatform, version.Machine)
	}

	assessment := Assessment{}
	kernel, kernelPatch, kernelOK := splitRelease(version.InstalledKernel)
	running, runningPatch, runningOK := splitRelease(version.RunningKernel)
	userland, _, userlandOK := splitRelease(version.InstalledUserland)

	if version.InstalledKernel == "" {
		return Assessment{}, fmt.Errorf("%w: the installed kernel version is empty",
			ErrUnsupportedRelease)
	}
	if !kernelOK {
		assessment.Warnings = append(assessment.Warnings,
			fmt.Sprintf("cannot parse the installed kernel %q; the release check was skipped",
				version.InstalledKernel))
	} else if kernel != SupportedRelease {
		return Assessment{}, fmt.Errorf("%w: found %q, require %s with any -pN patch level",
			ErrUnsupportedRelease, version.InstalledKernel, SupportedRelease)
	}

	if !runningOK && version.RunningKernel != "" {
		assessment.Warnings = append(assessment.Warnings,
			fmt.Sprintf("cannot parse the running kernel %q", version.RunningKernel))
	}
	if !userlandOK && version.InstalledUserland != "" {
		assessment.Warnings = append(assessment.Warnings,
			fmt.Sprintf("cannot parse the installed userland %q", version.InstalledUserland))
	}

	if runningOK && userlandOK && running != userland {
		return Assessment{}, fmt.Errorf("%w: running kernel %q, installed userland %q",
			ErrVersionMismatch, version.RunningKernel, version.InstalledUserland)
	}
	if kernelOK && runningOK && kernel == running && kernelPatch > runningPatch {
		assessment.Warnings = append(assessment.Warnings,
			fmt.Sprintf("installed kernel %q is newer than the running kernel %q; reboot required",
				version.InstalledKernel, version.RunningKernel))
	}
	return assessment, nil
}

// splitRelease parses 14.5-RELEASE-p5 into its branch and patch level.
func splitRelease(value string) (string, int, bool) {
	base := value
	patch := 0
	if index := strings.Index(base, "-p"); index >= 0 {
		number := base[index+2:]
		base = base[:index]
		parsed, err := strconv.Atoi(number)
		if err != nil {
			return "", 0, false
		}
		patch = parsed
	}
	if _, ok := versionNumber(base); !ok {
		return "", 0, false
	}
	return base, patch, true
}

// Fixed binary paths. The probes never rely on PATH.
const (
	envBinary            = "/usr/bin/env"
	freebsdVersionBinary = "/bin/freebsd-version"
	unameBinary          = "/usr/bin/uname"
)

// Version is the host version evidence gathered by the prober.
type Version struct {
	InstalledKernel   string
	RunningKernel     string
	InstalledUserland string
	Machine           string
	Warnings          []string
}

// Prober reports the host version.
type Prober interface {
	Probe(ctx context.Context) (Version, error)
}

type prober struct {
	runner runner.CommandRunner
}

var _ Prober = prober{}

// NewProber returns a prober that runs the host probes through r.
func NewProber(r runner.CommandRunner) Prober {
	return prober{runner: r}
}

// Probe reads freebsd-version -k, -r and -u, then uname -m, -K and -U.
// Only freebsd-version is authoritative; uname honours ROOT and UNAME_*, so
// every probe runs through env -i and the uname values are advisories.
func (p prober) Probe(ctx context.Context) (Version, error) {
	installedKernel, err := p.probe(ctx, freebsdVersionBinary, "-k")
	if err != nil {
		return Version{}, err
	}
	runningKernel, err := p.probe(ctx, freebsdVersionBinary, "-r")
	if err != nil {
		return Version{}, err
	}
	installedUserland, err := p.probe(ctx, freebsdVersionBinary, "-u")
	if err != nil {
		return Version{}, err
	}
	machine, err := p.probe(ctx, unameBinary, "-m")
	if err != nil {
		return Version{}, err
	}
	advisoryKernel, err := p.probe(ctx, unameBinary, "-K")
	if err != nil {
		return Version{}, err
	}
	advisoryUserland, err := p.probe(ctx, unameBinary, "-U")
	if err != nil {
		return Version{}, err
	}

	version := Version{
		InstalledKernel:   installedKernel,
		RunningKernel:     runningKernel,
		InstalledUserland: installedUserland,
		Machine:           machine,
	}
	version.Warnings = crossCheck(version, advisoryKernel, advisoryUserland)
	return version, nil
}

func (p prober) probe(ctx context.Context, binary string, args ...string) (string, error) {
	argv := append([]string{"-i", binary}, args...)
	result, err := p.runner.Run(ctx, envBinary, argv...)
	if err != nil {
		return "", fmt.Errorf("running %s: %w", binary, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s exited with status %d: %s",
			binary, result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

// crossCheck compares the advisory uname values with the authoritative
// freebsd-version values and returns a warning for every disagreement.
func crossCheck(version Version, advisoryKernel, advisoryUserland string) []string {
	var warnings []string
	warnings = appendWarning(warnings, "uname -K", advisoryKernel, version.InstalledKernel)
	warnings = appendWarning(warnings, "uname -U", advisoryUserland, version.InstalledUserland)
	return warnings
}

func appendWarning(warnings []string, advisoryName, advisory, authoritative string) []string {
	if advisory == "" {
		return append(warnings, fmt.Sprintf("%s returned no value", advisoryName))
	}
	expected, ok := versionNumber(authoritative)
	if !ok {
		return append(warnings,
			fmt.Sprintf("cannot cross-check %s: %q is not parseable", advisoryName, authoritative))
	}
	if advisory != strconv.Itoa(expected) {
		return append(warnings, fmt.Sprintf("%s reports %q but freebsd-version reports %q",
			advisoryName, advisory, authoritative))
	}
	return warnings
}

// versionNumber converts a release such as 14.5-RELEASE-p5 into the numeric
// form uname reports, 1405000. The patch level does not change the number.
func versionNumber(release string) (int, bool) {
	base := release
	if index := strings.IndexByte(base, '-'); index >= 0 {
		base = base[:index]
	}
	majorText, minorText, found := strings.Cut(base, ".")
	if !found {
		return 0, false
	}
	major, err := strconv.Atoi(majorText)
	if err != nil {
		return 0, false
	}
	minor, err := strconv.Atoi(minorText)
	if err != nil {
		return 0, false
	}
	return major*100000 + minor*1000, true
}
