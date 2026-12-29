package ops

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
)

type fakeHostProber struct {
	version host.Version
	err     error
}

func (p *fakeHostProber) Probe(context.Context) (host.Version, error) {
	return p.version, p.err
}

type fakeHostSetup struct {
	report  host.Report
	err     error
	options host.SetupOptions
	calls   int
}

func (s *fakeHostSetup) Setup(_ context.Context, options host.SetupOptions) (host.Report, error) {
	s.calls++
	s.options = options
	return s.report, s.err
}

func hostTestRegistry(t *testing.T, policy *helper.Policy, prober host.Prober, setup host.SetupService) *Registry {
	t.Helper()
	framework, _, _ := testFramework(t)
	framework.policy = policy
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &HostHandler{prober: prober, newSetup: func() host.SetupService { return setup }}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry
}

func hostPolicy() *helper.Policy {
	return &helper.Policy{
		Version: helper.PolicyVersion,
		State:   helper.StatePolicy{Dir: "/var/db/potter"},
		Managed: helper.ManagedRoots{
			Datasets: []string{"zroot/harry"},
			HostFiles: []string{
				"/etc/pf.conf", "/etc/devfs.rules", network.DefaultNetifPath,
			},
			RuntimeDirs:  []string{"/var/run/harry", "/var/run/harry/jails"},
			NetworkCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		},
	}
}

func TestHostHandlerRegistrationAndOperations(t *testing.T) {
	if _, err := NewHostHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	if !hostSetupRoot() {
		t.Fatal("host setup root seam is false")
	}
	handler, err := NewHostHandler(runner.NewFake())
	if err != nil || handler.newSetup() == nil {
		t.Fatalf("NewHostHandler = %v, %v", handler, err)
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
	var nilHandler *HostHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&HostHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	prober := &fakeHostProber{version: host.Version{
		InstalledKernel: "14.5-RELEASE-p5", RunningKernel: "14.5-RELEASE",
		InstalledUserland: "14.5-RELEASE", Machine: "amd64", Warnings: []string{"warn"},
	}}
	setup := &fakeHostSetup{report: host.Report{
		Checks: []string{"check"}, Changes: []string{"change"}, Warnings: []string{"warn"},
	}}
	registry := hostTestRegistry(t, hostPolicy(), prober, setup)
	if err := (&HostHandler{prober: prober, newSetup: func() host.SetupService { return setup }}).
		Register(registry); err == nil {
		t.Fatal("duplicate host registration accepted")
	}
	result, err := dispatchZFS(t, registry, "host.probe", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	probe := result.(helper.HostProbeResult)
	if probe.InstalledKernel != "14.5-RELEASE-p5" || probe.Machine != "amd64" || len(probe.Warnings) != 1 {
		t.Fatalf("probe = %+v", probe)
	}
	params := `{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24",` +
		`"data_dir":"/var/db/potter/sub","anchor":"harry","pf_conf_path":"/etc/pf.conf",` +
		`"devfs_rules_path":"/etc/devfs.rules","force":true}`
	if _, err := dispatchZFS(t, registry, "host.setup.plan", params); err != nil {
		t.Fatal(err)
	}
	if setup.calls != 1 || !setup.options.DryRun || !setup.options.Yes || !setup.options.Force ||
		setup.options.DataDir != "/var/db/potter/sub" || setup.options.Anchor != "harry" ||
		setup.options.PFConfPath != "/etc/pf.conf" || setup.options.DevfsRulesPath != "/etc/devfs.rules" {
		t.Fatalf("plan options = %+v", setup.options)
	}
	result, err = dispatchZFS(t, registry, "host.setup.apply",
		`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24"}`)
	if err != nil || len(result.(helper.HostReport).Changes) != 1 || setup.options.DryRun ||
		setup.options.DataDir != "/var/db/potter" || setup.options.Yes != true {
		t.Fatalf("apply result=%+v options=%+v err=%v", result, setup.options, err)
	}
	setup.err = host.ErrDatasetRootInUse
	if _, err := dispatchZFS(t, registry, "host.setup.plan", params); err == nil {
		t.Fatal("setup error ignored")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeConflict {
		t.Fatalf("setup error = %v", err)
	}
	setup.err = nil
	prober.err = host.ErrUnsupportedPlatform
	if _, err := dispatchZFS(t, registry, "host.probe", `{}`); err == nil {
		t.Fatal("probe error ignored")
	} else if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnavailable {
		t.Fatalf("probe error = %v", err)
	}
	prober.err = nil
	noService := hostTestRegistry(t, hostPolicy(), prober, nil)
	if _, err := dispatchZFS(t, noService, "host.setup.plan", params); err == nil {
		t.Fatal("nil setup service accepted")
	}
}

func TestHostHandlerValidation(t *testing.T) {
	prober := &fakeHostProber{}
	setup := &fakeHostSetup{}
	registry := hostTestRegistry(t, hostPolicy(), prober, setup)
	base := `{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24"`
	invalid := []struct {
		params string
		code   protocol.ErrorCode
	}{
		{`{"dataset_root":"bad name","loopback":"lo1","subnet":"10.0.0.0/24"}`, protocol.CodeInvalidArgument},
		{`{"dataset_root":"other","loopback":"lo1","subnet":"10.0.0.0/24"}`, protocol.CodeUnauthorized},
		{`{"dataset_root":"zroot/harry","loopback":"1bad","subnet":"10.0.0.0/24"}`, protocol.CodeInvalidArgument},
		{`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"bad"}`, protocol.CodeInvalidArgument},
		{`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.1/24"}`, protocol.CodeInvalidArgument},
		{`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"::1/128"}`, protocol.CodeInvalidArgument},
		{`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"192.168.0.0/24"}`, protocol.CodeUnauthorized},
		{base + `,"anchor":"other"}`, protocol.CodeInvalidArgument},
		{base + `,"pf_conf_path":"/tmp/pf"}`, protocol.CodeUnauthorized},
		{base + `,"devfs_rules_path":"/tmp/devfs"}`, protocol.CodeUnauthorized},
		{base + `,"data_dir":"relative"}`, protocol.CodeInvalidPath},
		{base + `,"data_dir":"/var/db/potter/../x"}`, protocol.CodeInvalidPath},
		{base + `,"data_dir":"/tmp/data"}`, protocol.CodeUnauthorized},
	}
	for _, tc := range invalid {
		_, err := dispatchZFS(t, registry, "host.setup.plan", tc.params)
		detail, ok := protocol.AsErrorDetail(err)
		if !ok || detail.Code != tc.code {
			t.Fatalf("params %s error = %v, want %s", tc.params, err, tc.code)
		}
	}
	_, err := dispatchZFS(t, registry, "host.setup.plan",
		`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24","unexpected":true}`)
	if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownField {
		t.Fatalf("unknown field error = %v", err)
	}
	_, err = dispatchZFS(t, registry, "host.probe", `{"unexpected":true}`)
	if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnknownField {
		t.Fatalf("probe unknown field = %v", err)
	}
	if _, err := dispatchZFS(t, registry, "host.setup.plan",
		`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24","data_dir":"/var/run/harry"}`); err != nil {
		t.Fatalf("runtime data dir = %v", err)
	}
	policy := hostPolicy()
	policy.Managed.HostFiles = []string{"/etc/pf.conf", "/etc/devfs.rules"}
	noNetif := hostTestRegistry(t, policy, prober, setup)
	_, err = dispatchZFS(t, noNetif, "host.setup.plan",
		`{"dataset_root":"zroot/harry","loopback":"lo1","subnet":"10.0.0.0/24"}`)
	if detail, _ := protocol.AsErrorDetail(err); detail.Code != protocol.CodeUnauthorized {
		t.Fatalf("missing netif error = %v", err)
	}
}

func TestHostOperationErrorMapping(t *testing.T) {
	if hostOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "existing"}
	if got := hostOperationError(detail); got != detail {
		t.Fatalf("detail error = %v", got)
	}
	cases := []struct {
		err  error
		code protocol.ErrorCode
	}{
		{host.ErrNotRoot, protocol.CodeUnauthorized},
		{host.ErrInvalidDatasetRoot, protocol.CodeInvalidArgument},
		{network.ErrInvalidBlock, protocol.CodeInvalidArgument},
		{network.ErrInvalidInterface, protocol.CodeInvalidArgument},
		{network.ErrPFSyntax, protocol.CodeInvalidArgument},
		{host.ErrDatasetRootInUse, protocol.CodeConflict},
		{host.ErrManagedConflict, protocol.CodeConflict},
		{network.ErrOverlap, protocol.CodeConflict},
		{network.ErrNetifConflict, protocol.CodeConflict},
		{host.ErrDataDirInsecure, protocol.CodeInvalidPath},
		{host.ErrConfirmationRequired, protocol.CodeInvalidArgument},
		{host.ErrDeclined, protocol.CodeInvalidArgument},
		{host.ErrUnsupportedPlatform, protocol.CodeUnavailable},
		{host.ErrUnsupportedRelease, protocol.CodeUnavailable},
		{host.ErrVersionMismatch, protocol.CodeUnavailable},
		{network.ErrPFDisabled, protocol.CodeUnavailable},
		{network.ErrAnchorMissing, protocol.CodeUnavailable},
	}
	for _, tc := range cases {
		got, ok := protocol.AsErrorDetail(hostOperationError(tc.err))
		if !ok || got.Code != tc.code {
			t.Fatalf("hostOperationError(%v) = %v, want %s", tc.err, got, tc.code)
		}
	}
	generic := errors.New("generic")
	if got := hostOperationError(generic); !errors.Is(got, generic) {
		t.Fatalf("generic error = %v", got)
	}
}
