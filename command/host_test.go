package command

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type stubSetupService struct {
	report  host.Report
	err     error
	options host.SetupOptions
}

func (s *stubSetupService) Setup(_ context.Context, options host.SetupOptions) (host.Report, error) {
	s.options = options
	return s.report, s.err
}

func resetHostSetup(t *testing.T) {
	t.Helper()

	oldFactory := hostSetupFactory
	oldClient, oldHostClient, oldSetupService :=
		newHelperClient, newHostHelperClient, newHostSetupService
	t.Cleanup(func() {
		hostSetupFactory = oldFactory
		newHelperClient, newHostHelperClient, newHostSetupService =
			oldClient, oldHostClient, oldSetupService
		_ = hostSetupCommand.Flags().Set("dry-run", "false")
		_ = hostSetupCommand.Flags().Set("force", "false")
		_ = hostSetupCommand.Flags().Set("yes", "false")
		hostSetupCommand.SetOut(nil)
		hostSetupCommand.SetIn(nil)
	})
}

func TestHostSetupIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "host-setup") {
		t.Fatal("host-setup is not registered on the root command")
	}
	for _, flag := range []string{"dry-run", "force", "yes"} {
		if !hasFlag(hostSetupCommand, flag) {
			t.Errorf("--%s is not registered on host-setup", flag)
		}
	}
	if shorthand := hostSetupCommand.Flags().ShorthandLookup("y"); shorthand == nil {
		t.Error("-y shorthand is not registered on host-setup")
	}
}

func TestHostSetupPrintsTheReport(t *testing.T) {
	resetHostSetup(t)
	service := &stubSetupService{report: host.Report{
		Checks:   []string{"host: FreeBSD 14.5-RELEASE-p5 on amd64"},
		Warnings: []string{"installed kernel is newer"},
		Changes:  []string{"create dataset zroot/harry"},
	}}
	hostSetupFactory = func(*cobra.Command) (host.SetupService, host.SetupOptions, error) {
		return service, host.SetupOptions{Yes: true, Force: true}, nil
	}

	buffer := &bytes.Buffer{}
	hostSetupCommand.SetOut(buffer)
	if err := hostSetupCommand.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set force: %v", err)
	}

	if err := runHostSetup(hostSetupCommand, nil); err != nil {
		t.Fatalf("runHostSetup error: %v", err)
	}

	want := "check: host: FreeBSD 14.5-RELEASE-p5 on amd64\n" +
		"warning: installed kernel is newer\n" +
		"change: create dataset zroot/harry\n"
	if buffer.String() != want {
		t.Errorf("output =\n%s\nwant\n%s", buffer.String(), want)
	}
	if !service.options.Force {
		t.Error("--force was not passed to the service")
	}
	if service.options.DryRun {
		t.Error("dry-run was set without the flag")
	}
}

func TestHostSetupDryRunWording(t *testing.T) {
	resetHostSetup(t)
	service := &stubSetupService{report: host.Report{Changes: []string{"create interface lo1"}}}
	hostSetupFactory = func(*cobra.Command) (host.SetupService, host.SetupOptions, error) {
		return service, host.SetupOptions{Yes: true, DryRun: true}, nil
	}

	buffer := &bytes.Buffer{}
	hostSetupCommand.SetOut(buffer)
	if err := hostSetupCommand.Flags().Set("dry-run", "true"); err != nil {
		t.Fatalf("set dry-run: %v", err)
	}

	if err := runHostSetup(hostSetupCommand, nil); err != nil {
		t.Fatalf("runHostSetup error: %v", err)
	}
	if !strings.Contains(buffer.String(), "would change: create interface lo1\n") {
		t.Errorf("output = %q, want the dry-run wording", buffer.String())
	}
	if !service.options.DryRun {
		t.Error("dry-run was not passed to the service")
	}
}

func TestHostSetupInteractiveReportIsRenderedByTheService(t *testing.T) {
	resetHostSetup(t)
	service := &stubSetupService{report: host.Report{Changes: []string{"create interface lo1"}}}
	hostSetupFactory = func(*cobra.Command) (host.SetupService, host.SetupOptions, error) {
		return service, host.SetupOptions{Yes: false}, nil
	}
	buffer := &bytes.Buffer{}
	hostSetupCommand.SetOut(buffer)
	if err := runHostSetup(hostSetupCommand, nil); err != nil {
		t.Fatalf("runHostSetup error: %v", err)
	}
	if buffer.Len() != 0 {
		t.Errorf("interactive command duplicated the confirmed report: %q", buffer.String())
	}
}

func TestHostSetupReportsFactoryAndServiceErrors(t *testing.T) {
	resetHostSetup(t)

	hostSetupFactory = func(*cobra.Command) (host.SetupService, host.SetupOptions, error) {
		return nil, host.SetupOptions{}, errors.New("factory failed")
	}
	if err := runHostSetup(hostSetupCommand, nil); err == nil {
		t.Fatal("runHostSetup returned no error for a factory failure")
	}

	hostSetupFactory = func(*cobra.Command) (host.SetupService, host.SetupOptions, error) {
		return &stubSetupService{err: errors.New("setup failed")}, host.SetupOptions{}, nil
	}
	if err := runHostSetup(hostSetupCommand, nil); err == nil {
		t.Fatal("runHostSetup returned no error for a service failure")
	}
}

func TestHostSetupFactoryUsesTheConfigurationAndFlags(t *testing.T) {
	resetHostSetup(t)
	viper.Reset()
	t.Cleanup(viper.Reset)

	if err := hostSetupCommand.Flags().Set("dry-run", "true"); err != nil {
		t.Fatalf("set dry-run: %v", err)
	}
	if err := hostSetupCommand.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set force: %v", err)
	}
	if err := hostSetupCommand.Flags().Set("yes", "true"); err != nil {
		t.Fatalf("set yes: %v", err)
	}

	service, options, err := hostSetupFactory(hostSetupCommand)
	if err != nil {
		t.Fatalf("hostSetupFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("hostSetupFactory returned no service")
	}
	if options.DatasetRoot != "zroot/harry" {
		t.Errorf("DatasetRoot = %q", options.DatasetRoot)
	}
	if options.Loopback != "lo1" || options.Subnet != "10.0.0.0/24" {
		t.Errorf("loopback = %q %q", options.Loopback, options.Subnet)
	}
	if options.Anchor != DefaultPFAnchor {
		t.Errorf("Anchor = %q", options.Anchor)
	}
	if options.PFConfPath != host.DefaultPFConfPath {
		t.Errorf("PFConfPath = %q", options.PFConfPath)
	}
	if options.DevfsRulesPath != host.DevfsRulesPath {
		t.Errorf("DevfsRulesPath = %q", options.DevfsRulesPath)
	}
	if !options.DryRun || !options.Force || !options.Yes {
		t.Errorf("flags not propagated: %+v", options)
	}
}

func TestRunningAsRootMatchesTheEffectiveUser(t *testing.T) {
	if got, want := runningAsRoot(), os.Geteuid() == 0; got != want {
		t.Errorf("runningAsRoot() = %v, want %v", got, want)
	}
}

func TestHostSetupFactoryReportsAnInvalidConfiguration(t *testing.T) {
	resetHostSetup(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, _, err := hostSetupFactory(hostSetupCommand); err == nil {
		t.Fatal("hostSetupFactory returned no error")
	}
}

func TestHostSetupFactoryReportsHelperErrors(t *testing.T) {
	resetHostSetup(t)
	newHelperClient = func() (*helper.Client, error) {
		return nil, errors.New("client")
	}
	if _, _, err := hostSetupFactory(hostSetupCommand); err == nil {
		t.Fatal("hostSetupFactory ignored helper client error")
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newHostHelperClient = func(*helper.Client) (*helper.HostClient, error) {
		return nil, errors.New("host client")
	}
	if _, _, err := hostSetupFactory(hostSetupCommand); err == nil {
		t.Fatal("hostSetupFactory ignored host client error")
	}
	newHostHelperClient = func(*helper.Client) (*helper.HostClient, error) {
		return &helper.HostClient{}, nil
	}
	newHostSetupService = func(*helper.HostClient, host.Confirmer) (host.SetupService, error) {
		return nil, errors.New("adapter")
	}
	if _, _, err := hostSetupFactory(hostSetupCommand); err == nil {
		t.Fatal("hostSetupFactory ignored setup service error")
	}
}
