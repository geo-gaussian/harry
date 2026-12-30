package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/config"
	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type stubPullService struct {
	record  jail.Image
	err     error
	ref     string
	options image.PullOptions
	calls   int
}

func (s *stubPullService) Pull(_ context.Context, ref string, options image.PullOptions) (jail.Image, error) {
	s.calls++
	s.ref = ref
	s.options = options
	return s.record, s.err
}

func resetPull(t *testing.T) {
	t.Helper()

	oldFactory := pullFactory
	oldReconcile := reconcileFactory
	oldClient, oldMaterializer := newHelperClient, newImageHelperMaterializer
	t.Cleanup(func() {
		pullFactory = oldFactory
		reconcileFactory = oldReconcile
		newHelperClient, newImageHelperMaterializer = oldClient, oldMaterializer
		for _, command := range []*cobra.Command{imagePullCommand, pullCommand} {
			for _, name := range []string{"all-tags", "disable-content-trust", "platform", "quiet"} {
				if flag := command.Flags().Lookup(name); flag != nil {
					_ = command.Flags().Set(name, flag.DefValue)
					flag.Changed = false
				}
			}
			command.SetOut(nil)
			command.SetErr(nil)
		}
	})
	reconcileFactory = func() (reconcileService, error) {
		return &stubReconciler{}, nil
	}
	pullCommand.SetOut(&bytes.Buffer{})
	imagePullCommand.SetOut(&bytes.Buffer{})
}

func TestPullIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "pull") {
		t.Fatal("pull is not registered on the root command")
	}
	if !hasSubcommand(imageCommand, "pull") {
		t.Fatal("pull is not registered on the image command")
	}
	for _, flag := range []string{"all-tags", "disable-content-trust", "platform", "quiet"} {
		if !hasFlag(pullCommand, flag) || !hasFlag(imagePullCommand, flag) {
			t.Errorf("--%s is not registered on both pull commands", flag)
		}
	}
}

func TestPullPrintsTheImageAndDataset(t *testing.T) {
	resetPull(t)
	service := &stubPullService{record: jail.Image{
		Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Dataset:  "zroot/harry/images/freebsd_3A14.5-RELEASE_40sha256_3Aaaaa",
	}}
	pullFactory = func() (pullService, image.PullOptions, error) {
		return service, image.PullOptions{
			Mirror:      "https://download.freebsd.org/releases",
			DatasetRoot: "zroot/harry",
			DataDir:     "/var/db/harry",
		}, nil
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	imagePullCommand.SetOut(stdout)
	imagePullCommand.SetErr(stderr)

	if err := runPull(imagePullCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runPull error: %v", err)
	}

	want := "freebsd:14.5-RELEASE@sha256:aaaaaaaaaaaa\n" +
		"zroot/harry/images/freebsd_3A14.5-RELEASE_40sha256_3Aaaaa\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}
	if service.ref != "freebsd:14.5-RELEASE" {
		t.Errorf("ref = %q", service.ref)
	}
	if service.options.Mirror != "https://download.freebsd.org/releases" {
		t.Errorf("Mirror = %q", service.options.Mirror)
	}
	if service.options.DatasetRoot != "zroot/harry" || service.options.DataDir != "/var/db/harry" {
		t.Errorf("options = %+v", service.options)
	}
	if service.options.Progress != stderr {
		t.Error("progress was not sent to standard error")
	}
}

func TestPullTopLevelShorthandUsesTheHandler(t *testing.T) {
	resetPull(t)
	service := &stubPullService{record: jail.Image{
		Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Dataset:  "zroot/harry/images/image",
	}}
	pullFactory = func() (pullService, image.PullOptions, error) {
		return service, image.PullOptions{}, nil
	}

	stdout := &bytes.Buffer{}
	pullCommand.SetOut(stdout)
	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runPull error: %v", err)
	}
	if !strings.Contains(stdout.String(), "freebsd:14.5-RELEASE@sha256:bbbbbbbbbbbb") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestPullReportsFactoryAndServiceErrors(t *testing.T) {
	resetPull(t)

	pullFactory = func() (pullService, image.PullOptions, error) {
		return nil, image.PullOptions{}, errors.New("factory failed")
	}
	if err := runPull(imagePullCommand, []string{"freebsd:14.5-RELEASE"}); err == nil {
		t.Fatal("runPull returned no error for a factory failure")
	}

	pullFactory = func() (pullService, image.PullOptions, error) {
		return &stubPullService{err: errors.New("pull failed")}, image.PullOptions{}, nil
	}
	if err := runPull(imagePullCommand, []string{"freebsd:14.5-RELEASE"}); err == nil {
		t.Fatal("runPull returned no error for a service failure")
	}
}

func TestPullRequiresOneArgument(t *testing.T) {
	resetPull(t)
	pullFactory = func() (pullService, image.PullOptions, error) {
		return &stubPullService{}, image.PullOptions{}, nil
	}

	if err := runPull(imagePullCommand, nil); err == nil {
		t.Fatal("runPull returned no error for no arguments")
	}
}

func TestPullRejectsUnsupportedFlags(t *testing.T) {
	cases := []struct {
		flag  string
		value string
	}{
		{flag: "all-tags", value: "true"},
		{flag: "disable-content-trust", value: "false"},
		{flag: "platform", value: "amd64"},
		{flag: "quiet", value: "true"},
	}

	for _, testCase := range cases {
		t.Run(testCase.flag, func(t *testing.T) {
			resetPull(t)
			service := &stubPullService{}
			pullFactory = func() (pullService, image.PullOptions, error) {
				return service, image.PullOptions{}, nil
			}
			if err := pullCommand.Flags().Set(testCase.flag, testCase.value); err != nil {
				t.Fatalf("set --%s: %v", testCase.flag, err)
			}

			err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"})
			if err == nil || !strings.Contains(err.Error(), testCase.flag) {
				t.Fatalf("runPull error = %v, want an unsupported --%s error", err, testCase.flag)
			}
			if service.calls != 0 {
				t.Error("an unsupported flag reached the pull service")
			}
		})
	}
}

func TestShortIdentity(t *testing.T) {
	long := strings.Repeat("a", 64)
	cases := map[string]string{
		"freebsd:14.5-RELEASE@sha256:" + long: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 12),
		"freebsd:14.5-RELEASE@sha256:abc":     "freebsd:14.5-RELEASE@sha256:abc",
		"freebsd:14.5-RELEASE":                "freebsd:14.5-RELEASE",
		"weird@md5:abcdef":                    "weird@md5:abcdef",
	}
	for identity, want := range cases {
		if got := shortIdentity(identity); got != want {
			t.Errorf("shortIdentity(%q) = %q, want %q", identity, got, want)
		}
	}
}

func TestPullFactoryUsesTheConfiguration(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	service, options, err := pullFactory()
	if err != nil {
		t.Fatalf("pullFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("pullFactory returned no service")
	}
	if options.Mirror != "https://download.freebsd.org/releases" {
		t.Errorf("Mirror = %q", options.Mirror)
	}
	if options.DatasetRoot != "zroot/harry" {
		t.Errorf("DatasetRoot = %q", options.DatasetRoot)
	}
	if options.DataDir != config.Default().DataDir {
		t.Errorf("DataDir = %q", options.DataDir)
	}
}

func TestPullFactoryReportsAnInvalidConfiguration(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, _, err := pullFactory(); err == nil {
		t.Fatal("pullFactory returned no error")
	}
}

func TestPullFactoryReportsHelperErrors(t *testing.T) {
	resetPull(t)
	newHelperClient = func() (*helper.Client, error) {
		return nil, errors.New("client")
	}
	if _, _, err := pullFactory(); err == nil {
		t.Fatal("pullFactory ignored helper client error")
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newImageHelperMaterializer = func(*helper.Client) (image.Materializer, error) {
		return nil, errors.New("materializer")
	}
	if _, _, err := pullFactory(); err == nil {
		t.Fatal("pullFactory ignored materializer error")
	}
}

func TestPullReconcilesBeforePulling(t *testing.T) {
	resetPull(t)
	reconciler := &stubReconciler{}
	reconcileFactory = func() (reconcileService, error) { return reconciler, nil }
	service := &stubPullService{
		record: jail.Image{Identity: "freebsd:14.5-RELEASE", Dataset: "zroot/harry/images/freebsd"},
	}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runPull error: %v", err)
	}
	if reconciler.calls != 1 || service.calls != 1 {
		t.Errorf("reconcile calls=%d pull calls=%d", reconciler.calls, service.calls)
	}
}

func TestPullReportsReconcileFailure(t *testing.T) {
	resetPull(t)
	boom := errors.New("reconcile")
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{err: boom}, nil }
	service := &stubPullService{}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runPull error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("pull calls = %d, want 0", service.calls)
	}
}

func TestPullReportsReconcileFactoryFailure(t *testing.T) {
	resetPull(t)
	boom := errors.New("factory")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	service := &stubPullService{}
	pullFactory = func() (pullService, image.PullOptions, error) { return service, image.PullOptions{}, nil }

	if err := runPull(pullCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runPull error = %v, want boom", err)
	}
	if service.calls != 0 {
		t.Errorf("pull calls = %d, want 0", service.calls)
	}
}
