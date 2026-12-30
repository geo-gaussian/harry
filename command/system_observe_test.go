package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubSystemService struct {
	usage      observe.DiskUsage
	info       observe.HostInfo
	usageErr   error
	infoErr    error
	usageCalls int
	infoCalls  int
}

func (s *stubSystemService) DiskUsage(context.Context) (observe.DiskUsage, error) {
	s.usageCalls++
	return s.usage, s.usageErr
}

func (s *stubSystemService) HostInfo(context.Context) (observe.HostInfo, error) {
	s.infoCalls++
	return s.info, s.infoErr
}

func resetSystemCommands() {
	for _, command := range []*cobra.Command{systemDiskUsageCommand, systemInfoCommand, infoCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(nil)
		command.SetErr(nil)
	}
}

func resetSystem(t *testing.T) {
	t.Helper()
	oldFactory := systemFactory
	resetSystemCommands()
	t.Cleanup(func() {
		systemFactory = oldFactory
		resetSystemCommands()
	})
}

func systemUsageFixture() observe.DiskUsage {
	return observe.DiskUsage{
		Images: observe.UsageSection{
			Name: "images", Status: observe.StatusAvailable, Total: "2.0 KiB", TotalBytes: 2048,
			Reclaimable: "1.0 KiB", ReclaimableBytes: 1024,
			Items: []observe.UsageItem{
				{Name: "app:latest", Size: "1.0 KiB", Reclaimable: false, Status: observe.StatusAvailable},
				{Name: "old:latest", Size: "1.0 KiB", Reclaimable: true, Status: observe.StatusAvailable},
			},
		},
		Jails: observe.UsageSection{
			Name: "jails", Status: observe.StatusUnavailable, Total: observe.Unavailable,
			Reclaimable: observe.Unavailable,
			Items:       []observe.UsageItem{{Name: "web", Size: observe.Unavailable, Status: observe.StatusUnavailable}},
		},
		Layers:  observe.UsageSection{Name: "layers", Status: observe.StatusAvailable, Total: "0 B", Reclaimable: "0 B"},
		Volumes: observe.UsageSection{Name: "volumes", Status: observe.StatusAvailable, Total: "0 B", Reclaimable: "0 B"},
	}
}

func systemInfoFixture() observe.HostInfo {
	return observe.HostInfo{
		Version:      observe.InfoValue{Value: "v1", Status: observe.StatusAvailable},
		Release:      observe.InfoValue{Value: "14.5-RELEASE", Status: observe.StatusAvailable},
		Architecture: observe.InfoValue{Value: "amd64", Status: observe.StatusAvailable},
		Runtime:      observe.InfoValue{Value: "direct CLI (no daemon)", Status: observe.StatusAvailable},
		CPUModel:     observe.InfoValue{Value: observe.Unavailable, Status: observe.StatusUnavailable},
		CPUCount:     observe.InfoValue{Value: "4", Status: observe.StatusAvailable},
		MemoryTotal:  observe.InfoValue{Value: "1.0 GiB", Status: observe.StatusAvailable},
		ZFS:          observe.InfoValue{Value: observe.StatusAvailable, Status: observe.StatusAvailable},
		Jails:        observe.InfoValue{Value: observe.StatusAvailable, Status: observe.StatusAvailable},
		PF:           observe.InfoValue{Value: observe.Unavailable, Status: observe.StatusUnavailable},
		RCTL:         observe.InfoValue{Value: observe.Unavailable, Status: observe.StatusUnavailable},
	}
}

func TestSystemDFFormatsTablesAndStructuredOutput(t *testing.T) {
	resetSystem(t)
	service := &stubSystemService{usage: systemUsageFixture()}
	systemFactory = func() (systemService, error) { return service, nil }
	for _, testCase := range []struct {
		name  string
		flags map[string]string
		want  []string
	}{
		{name: "table", want: []string{"SECTION", "images", "2.0 KiB", "unavailable"}},
		{name: "verbose", flags: map[string]string{"verbose": "true"},
			want: []string{"NAME", "app:latest", "old:latest", "yes", "no"}},
		{name: "json", flags: map[string]string{"format": "json"},
			want: []string{`"images"`, `"total_bytes"`, `"reclaimable":true`}},
		{name: "template", flags: map[string]string{"format": "{{.images.total}}"}, want: []string{"2.0 KiB\n"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resetSystem(t)
			systemFactory = func() (systemService, error) { return service, nil }
			for flag, value := range testCase.flags {
				if err := systemDiskUsageCommand.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			systemDiskUsageCommand.SetOut(out)
			if err := runSystemDF(systemDiskUsageCommand, nil); err != nil {
				t.Fatalf("runSystemDF error: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q does not contain %q", out.String(), want)
				}
			}
		})
	}
}

func TestSystemDFReportsPartialAndFatalFailures(t *testing.T) {
	resetSystem(t)
	boom := errors.New("partial")
	service := &stubSystemService{usage: systemUsageFixture(), usageErr: boom}
	systemFactory = func() (systemService, error) { return service, nil }
	out := &bytes.Buffer{}
	systemDiskUsageCommand.SetOut(out)
	if err := runSystemDF(systemDiskUsageCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("partial df error = %v", err)
	}
	if !strings.Contains(out.String(), "unavailable") || service.usageCalls != 1 {
		t.Fatalf("partial output=%q calls=%d", out.String(), service.usageCalls)
	}

	resetSystem(t)
	service = &stubSystemService{usageErr: boom}
	systemFactory = func() (systemService, error) { return service, nil }
	out.Reset()
	systemDiskUsageCommand.SetOut(out)
	if err := runSystemDF(systemDiskUsageCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("fatal df error = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("fatal df rendered output %q", out.String())
	}
}

func TestSystemDFRejectsInvalidInputAndReportsFailures(t *testing.T) {
	resetSystem(t)
	calls := 0
	systemFactory = func() (systemService, error) { calls++; return &stubSystemService{}, nil }
	if err := runSystemDF(systemDiskUsageCommand, []string{"extra"}); err == nil || calls != 0 {
		t.Fatalf("argument error=%v calls=%d", err, calls)
	}
	if err := systemDiskUsageCommand.Flags().Set("format", "{{"); err != nil {
		t.Fatal(err)
	}
	if err := runSystemDF(systemDiskUsageCommand, nil); err == nil || calls != 0 {
		t.Fatalf("format error=%v calls=%d", err, calls)
	}

	resetSystem(t)
	boom := errors.New("boom")
	systemFactory = func() (systemService, error) { return nil, boom }
	if err := runSystemDF(systemDiskUsageCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetSystem(t)
	systemFactory = func() (systemService, error) { return &stubSystemService{usage: systemUsageFixture()}, nil }
	systemDiskUsageCommand.SetOut(failingWriter{})
	if err := runSystemDF(systemDiskUsageCommand, nil); err == nil {
		t.Fatal("write failure returned no error")
	}
	if err := renderDiskUsage(&bytes.Buffer{}, "{{", systemUsageFixture(), false); err == nil {
		t.Fatal("direct invalid format returned no error")
	}
}

func TestSystemInfoFormatsTablesAndStructuredOutput(t *testing.T) {
	resetSystem(t)
	service := &stubSystemService{info: systemInfoFixture()}
	systemFactory = func() (systemService, error) { return service, nil }
	for _, command := range []*cobra.Command{systemInfoCommand, infoCommand} {
		resetSystem(t)
		systemFactory = func() (systemService, error) { return service, nil }
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runSystemInfo(command, nil); err != nil {
			t.Fatalf("%s runSystemInfo error: %v", command.Name(), err)
		}
		if !strings.Contains(out.String(), "14.5-RELEASE") || !strings.Contains(out.String(), "unavailable") {
			t.Errorf("%s table output = %q", command.Name(), out.String())
		}
	}

	for _, testCase := range []struct {
		name  string
		flags map[string]string
		want  string
	}{
		{name: "json", flags: map[string]string{"format": "json"}, want: `"memory_total"`},
		{name: "template", flags: map[string]string{"format": "{{.release.value}}"}, want: "14.5-RELEASE"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resetSystem(t)
			service.infoCalls = 0
			systemFactory = func() (systemService, error) { return service, nil }
			for flag, value := range testCase.flags {
				if err := systemInfoCommand.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			systemInfoCommand.SetOut(out)
			if err := runSystemInfo(systemInfoCommand, nil); err != nil {
				t.Fatalf("runSystemInfo error: %v", err)
			}
			if !strings.Contains(out.String(), testCase.want) {
				t.Errorf("output %q does not contain %q", out.String(), testCase.want)
			}
		})
	}
}

func TestSystemInfoReportsPartialAndFatalFailures(t *testing.T) {
	resetSystem(t)
	boom := errors.New("partial")
	service := &stubSystemService{info: systemInfoFixture(), infoErr: boom}
	systemFactory = func() (systemService, error) { return service, nil }
	out := &bytes.Buffer{}
	systemInfoCommand.SetOut(out)
	if err := runSystemInfo(systemInfoCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("partial info error = %v", err)
	}
	if !strings.Contains(out.String(), "unavailable") || service.infoCalls != 1 {
		t.Fatalf("partial output=%q calls=%d", out.String(), service.infoCalls)
	}

	resetSystem(t)
	service = &stubSystemService{infoErr: boom}
	systemFactory = func() (systemService, error) { return service, nil }
	out.Reset()
	systemInfoCommand.SetOut(out)
	if err := runSystemInfo(systemInfoCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("fatal info error = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("fatal info rendered output %q", out.String())
	}
}

func TestSystemInfoRejectsInvalidInputAndReportsFailures(t *testing.T) {
	resetSystem(t)
	calls := 0
	systemFactory = func() (systemService, error) { calls++; return &stubSystemService{}, nil }
	if err := runSystemInfo(systemInfoCommand, []string{"extra"}); err == nil || calls != 0 {
		t.Fatalf("argument error=%v calls=%d", err, calls)
	}
	if err := systemInfoCommand.Flags().Set("format", "{{"); err != nil {
		t.Fatal(err)
	}
	if err := runSystemInfo(systemInfoCommand, nil); err == nil || calls != 0 {
		t.Fatalf("format error=%v calls=%d", err, calls)
	}

	resetSystem(t)
	boom := errors.New("boom")
	systemFactory = func() (systemService, error) { return nil, boom }
	if err := runSystemInfo(systemInfoCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetSystem(t)
	systemFactory = func() (systemService, error) { return &stubSystemService{info: systemInfoFixture()}, nil }
	systemInfoCommand.SetOut(failingWriter{})
	if err := runSystemInfo(systemInfoCommand, nil); err == nil {
		t.Fatal("write failure returned no error")
	}
	if err := renderHostInfo(&bytes.Buffer{}, "{{", systemInfoFixture()); err == nil {
		t.Fatal("direct invalid format returned no error")
	}
}

func TestSystemFactoryUsesConfiguration(t *testing.T) {
	resetSystem(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := systemFactory()
	if err != nil || service == nil {
		t.Fatalf("systemFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := systemFactory(); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Fatalf("systemFactory invalid config error = %v", err)
	}
}

func TestObserveAndSystemFactoriesReportHelperErrors(t *testing.T) {
	resetStats(t)
	resetSystem(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldClient := newHelperClient
	t.Cleanup(func() { newHelperClient = oldClient })

	boom := errors.New("helper client")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := statsFactory(); !errors.Is(err, boom) {
		t.Fatalf("statsFactory helper client error = %v", err)
	}
	if _, err := systemFactory(); !errors.Is(err, boom) {
		t.Fatalf("systemFactory helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return nil, nil }
	if _, err := statsFactory(); err == nil {
		t.Fatal("statsFactory accepted a nil helper client")
	}
	if _, err := systemFactory(); err == nil {
		t.Fatal("systemFactory accepted a nil helper client")
	}
}
