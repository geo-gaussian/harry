package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func hostResponses(kernel, running, userland, machine, advisoryKernel, advisoryUserland string) []runner.Response {
	return []runner.Response{
		{Stdout: []byte(kernel + "\n")},
		{Stdout: []byte(running + "\n")},
		{Stdout: []byte(userland + "\n")},
		{Stdout: []byte(machine + "\n")},
		{Stdout: []byte(advisoryKernel + "\n")},
		{Stdout: []byte(advisoryUserland + "\n")},
	}
}

func TestProbeReadsTheHost(t *testing.T) {
	fake := runner.NewFake(hostResponses(
		"14.5-RELEASE-p5", "14.5-RELEASE-p5", "14.5-RELEASE-p5", "amd64", "1405000", "1405000")...)

	version, err := NewProber(fake).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe error: %v", err)
	}
	if version.InstalledKernel != "14.5-RELEASE-p5" {
		t.Errorf("InstalledKernel = %q", version.InstalledKernel)
	}
	if version.RunningKernel != "14.5-RELEASE-p5" {
		t.Errorf("RunningKernel = %q", version.RunningKernel)
	}
	if version.InstalledUserland != "14.5-RELEASE-p5" {
		t.Errorf("InstalledUserland = %q", version.InstalledUserland)
	}
	if version.Machine != "amd64" {
		t.Errorf("Machine = %q", version.Machine)
	}
	if len(version.Warnings) != 0 {
		t.Errorf("Warnings = %v, want none", version.Warnings)
	}

	calls := fake.Calls()
	if len(calls) != 6 {
		t.Fatalf("recorded %d calls, want 6", len(calls))
	}
	wantArgs := []string{"-i", "/bin/freebsd-version", "-k"}
	if strings.Join(calls[0].Args, " ") != strings.Join(wantArgs, " ") {
		t.Errorf("first call args = %v, want %v", calls[0].Args, wantArgs)
	}
	if calls[0].Name != "/usr/bin/env" {
		t.Errorf("first call name = %q, want %q", calls[0].Name, "/usr/bin/env")
	}
	wantUname := []string{"-i", "/usr/bin/uname", "-m"}
	if strings.Join(calls[3].Args, " ") != strings.Join(wantUname, " ") {
		t.Errorf("uname call args = %v, want %v", calls[3].Args, wantUname)
	}
}

func TestProbeStopsAtTheFirstFailedProbe(t *testing.T) {
	for failAt := 0; failAt < 6; failAt++ {
		responses := hostResponses(
			"14.5-RELEASE-p5", "14.5-RELEASE-p5", "14.5-RELEASE-p5", "amd64", "1405000", "1405000")
		responses[failAt] = runner.Response{Err: errors.New("boom")}

		if _, err := NewProber(runner.NewFake(responses...)).Probe(context.Background()); err == nil {
			t.Errorf("probe %d failed but Probe returned no error", failAt)
		}
	}
}

func TestProbeReportsNonZeroExit(t *testing.T) {
	responses := hostResponses(
		"14.5-RELEASE-p5", "14.5-RELEASE-p5", "14.5-RELEASE-p5", "amd64", "1405000", "1405000")
	responses[1] = runner.Response{ExitCode: 1, Stderr: []byte("permission denied\n")}

	_, err := NewProber(runner.NewFake(responses...)).Probe(context.Background())
	if err == nil {
		t.Fatal("Probe returned no error for a non-zero exit")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error %q does not include the probe's stderr", err)
	}
}

func TestProbeWarnsOnAdvisoryDisagreement(t *testing.T) {
	cases := []struct {
		name             string
		advisoryKernel   string
		advisoryUserland string
		warnings         int
	}{
		{name: "agree", advisoryKernel: "1405000", advisoryUserland: "1405000", warnings: 0},
		{name: "kernel differs", advisoryKernel: "1404999", advisoryUserland: "1405000", warnings: 1},
		{name: "userland differs", advisoryKernel: "1405000", advisoryUserland: "1404999", warnings: 1},
		{name: "kernel empty", advisoryKernel: "", advisoryUserland: "1405000", warnings: 1},
		{name: "userland empty", advisoryKernel: "1405000", advisoryUserland: "", warnings: 1},
		{name: "kernel cannot be parsed", advisoryKernel: "abc", advisoryUserland: "1405000", warnings: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(hostResponses(
				"14.5-RELEASE-p5", "14.5-RELEASE-p5", "14.5-RELEASE-p5", "amd64",
				testCase.advisoryKernel, testCase.advisoryUserland)...)

			version, err := NewProber(fake).Probe(context.Background())
			if err != nil {
				t.Fatalf("Probe error: %v", err)
			}
			if len(version.Warnings) != testCase.warnings {
				t.Errorf("Warnings = %v, want %d", version.Warnings, testCase.warnings)
			}
		})
	}
}

func TestProbeWarnsWhenTheAuthoritativeVersionCannotBeParsed(t *testing.T) {
	fake := runner.NewFake(hostResponses(
		"garbage", "14.5-RELEASE-p5", "14.5-RELEASE-p5", "amd64", "1405000", "1405000")...)

	version, err := NewProber(fake).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe error: %v", err)
	}
	if len(version.Warnings) != 1 {
		t.Fatalf("Warnings = %v, want one", version.Warnings)
	}
	if !strings.Contains(version.Warnings[0], "cannot cross-check") {
		t.Errorf("warning %q does not explain the failed cross-check", version.Warnings[0])
	}
}

func TestVersionNumber(t *testing.T) {
	cases := []struct {
		release string
		want    int
		ok      bool
	}{
		{release: "14.5-RELEASE-p5", want: 1405000, ok: true},
		{release: "14.5", want: 1405000, ok: true},
		{release: "15.0-RELEASE", want: 1500000, ok: true},
		{release: "14", ok: false},
		{release: "x.5", ok: false},
		{release: "14.x", ok: false},
	}
	for _, testCase := range cases {
		got, ok := versionNumber(testCase.release)
		if ok != testCase.ok {
			t.Errorf("versionNumber(%q) ok = %v, want %v", testCase.release, ok, testCase.ok)
			continue
		}
		if ok && got != testCase.want {
			t.Errorf("versionNumber(%q) = %d, want %d", testCase.release, got, testCase.want)
		}
	}
}

func loadHostCase(t *testing.T, relative string) []runner.Response {
	t.Helper()

	files := []string{
		"freebsd-version-k.txt",
		"freebsd-version-r.txt",
		"freebsd-version-u.txt",
		"uname-m.txt",
		"uname-K.txt",
		"uname-U.txt",
	}
	responses := make([]runner.Response, 0, len(files))
	for _, file := range files {
		path := filepath.Join("..", "..", "testdata", "host", relative, file)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture %s: %v", path, err)
		}
		responses = append(responses, runner.Response{Stdout: data})
	}
	return responses
}

func loadSyntheticCase(t *testing.T, name string) []runner.Response {
	t.Helper()
	return loadHostCase(t, filepath.Join("synthetic", name))
}

func TestCapturedHostFixtures(t *testing.T) {
	fake := runner.NewFake(loadHostCase(t, "14.5-RELEASE")...)

	version, err := NewProber(fake).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe error: %v", err)
	}
	if version.InstalledKernel != "14.5-RELEASE" {
		t.Errorf("InstalledKernel = %q", version.InstalledKernel)
	}
	if version.Machine != "amd64" {
		t.Errorf("Machine = %q", version.Machine)
	}

	assessment, err := Assess(version)
	if err != nil {
		t.Fatalf("Assess error: %v", err)
	}
	if warnings := append(version.Warnings, assessment.Warnings...); len(warnings) != 0 {
		t.Errorf("warnings = %v, want none", warnings)
	}
}

func TestSyntheticHostCases(t *testing.T) {
	cases := []struct {
		name     string
		wantErr  error
		warnings []string
	}{
		{name: "reboot-pending", warnings: []string{"reboot required"}},
		{name: "userland-only-patch"},
		{name: "unsupported-release", wantErr: ErrUnsupportedRelease},
		{name: "custom-kernel", warnings: []string{"uname -K"}},
		{name: "release-mismatch", wantErr: ErrVersionMismatch},
		{name: "unsupported-arch", wantErr: ErrUnsupportedPlatform},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(loadSyntheticCase(t, testCase.name)...)
			version, err := NewProber(fake).Probe(context.Background())
			if err != nil {
				t.Fatalf("Probe error: %v", err)
			}

			assessment, err := Assess(version)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("Assess error = %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Assess error: %v", err)
			}

			combined := strings.Join(append(version.Warnings, assessment.Warnings...), "\n")
			for _, warning := range testCase.warnings {
				if !strings.Contains(combined, warning) {
					t.Errorf("warnings %q do not contain %q", combined, warning)
				}
			}
			if len(testCase.warnings) == 0 && combined != "" {
				t.Errorf("unexpected warnings: %s", combined)
			}
		})
	}
}

func TestAssessEdgeCases(t *testing.T) {
	supported := Version{
		InstalledKernel:   "14.5-RELEASE-p5",
		RunningKernel:     "14.5-RELEASE-p5",
		InstalledUserland: "14.5-RELEASE-p5",
		Machine:           "amd64",
	}

	cases := []struct {
		name     string
		mutate   func(*Version)
		wantErr  error
		warnings []string
	}{
		{
			name:    "empty kernel",
			mutate:  func(v *Version) { v.InstalledKernel = "" },
			wantErr: ErrUnsupportedRelease,
		},
		{
			name:     "kernel cannot be parsed",
			mutate:   func(v *Version) { v.InstalledKernel = "garbage" },
			warnings: []string{"cannot parse the installed kernel"},
		},
		{
			name:     "running kernel cannot be parsed",
			mutate:   func(v *Version) { v.RunningKernel = "garbage" },
			warnings: []string{"cannot parse the running kernel"},
		},
		{
			name:     "userland cannot be parsed",
			mutate:   func(v *Version) { v.InstalledUserland = "garbage" },
			warnings: []string{"cannot parse the installed userland"},
		},
		{
			name:     "malformed patch",
			mutate:   func(v *Version) { v.InstalledKernel = "14.5-RELEASE-px" },
			warnings: []string{"cannot parse the installed kernel"},
		},
		{
			name:   "arm64",
			mutate: func(v *Version) { v.Machine = "arm64" },
		},
		{
			name:   "no patch level",
			mutate: func(v *Version) { v.InstalledKernel = "14.5-RELEASE" },
		},
		{
			name: "empty running and userland",
			mutate: func(v *Version) {
				v.RunningKernel = ""
				v.InstalledUserland = ""
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			version := supported
			testCase.mutate(&version)

			assessment, err := Assess(version)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("Assess error = %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Assess error: %v", err)
			}
			combined := strings.Join(assessment.Warnings, "\n")
			for _, warning := range testCase.warnings {
				if !strings.Contains(combined, warning) {
					t.Errorf("warnings %q do not contain %q", combined, warning)
				}
			}
		})
	}
}

func TestSplitRelease(t *testing.T) {
	cases := []struct {
		value   string
		release string
		patch   int
		ok      bool
	}{
		{value: "14.5-RELEASE-p5", release: "14.5-RELEASE", patch: 5, ok: true},
		{value: "14.5-RELEASE", release: "14.5-RELEASE", patch: 0, ok: true},
		{value: "15.0-RELEASE-p12", release: "15.0-RELEASE", patch: 12, ok: true},
		{value: "14.5-RELEASE-px", ok: false},
		{value: "garbage", ok: false},
		{value: "", ok: false},
	}
	for _, testCase := range cases {
		release, patch, ok := splitRelease(testCase.value)
		if ok != testCase.ok {
			t.Errorf("splitRelease(%q) ok = %v, want %v", testCase.value, ok, testCase.ok)
			continue
		}
		if ok && (release != testCase.release || patch != testCase.patch) {
			t.Errorf("splitRelease(%q) = %q, %d, want %q, %d",
				testCase.value, release, patch, testCase.release, testCase.patch)
		}
	}
}
