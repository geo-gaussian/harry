package command

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/geo-gaussian/harry-potter/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type stubPortService struct {
	records []portOutputRecord
	err     error
	ref     string
	calls   int
}

func (s *stubPortService) List(_ context.Context, ref string) ([]portOutputRecord, error) {
	s.calls++
	s.ref = ref
	return append([]portOutputRecord(nil), s.records...), s.err
}

func resetPortFactory(t *testing.T) {
	t.Helper()
	old := portFactory
	t.Cleanup(func() { portFactory = old })
}

func newPortTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "port"}
	command.Flags().String("format", "", "")
	return command
}

func TestStatePortServiceListsSortedMappingsAndErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := state.New(dir)
	record := jail.Jail{
		ID: "a1b2c3d4e5", Name: "web", State: jail.StateRunning,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo,
		Ports: []jail.PortBinding{
			{HostPort: "8443", JailPort: "443", Protocol: "TCP"},
			{HostIP: "127.0.0.1", HostPort: "5353", JailPort: "53", Protocol: "udp"},
			{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
			{HostIP: "127.0.0.1", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
			{HostIP: "127.0.0.1", HostPort: "8081", JailPort: "80", Protocol: "tcp"},
			{HostIP: "127.0.0.1", HostPort: "9000", JailPort: "9000"},
			{HostIP: "127.0.0.1", HostPort: "bad", JailPort: "bad", Protocol: "tcp"},
		},
	}
	if err := store.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{record},
	}); err != nil {
		t.Fatalf("saving jails: %v", err)
	}
	service := &statePortService{store: store}
	outputs, err := service.List(ctx, "web")
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(outputs) != 7 {
		t.Fatalf("outputs = %+v", outputs)
	}
	if outputs[0].JailPort != "bad" || outputs[1].HostIP != "0.0.0.0" ||
		outputs[1].Protocol != "tcp" || outputs[1].JailPort != "80" ||
		outputs[2].HostIP != "127.0.0.1" || outputs[2].HostPort != "8080" ||
		outputs[3].HostIP != "127.0.0.1" || outputs[3].HostPort != "8081" ||
		outputs[4].JailPort != "443" || outputs[5].Protocol != "tcp" || outputs[5].JailPort != "9000" ||
		outputs[6].Protocol != "udp" {
		t.Errorf("sorted outputs = %+v", outputs)
	}
	if _, err := service.List(ctx, "missing"); !errors.Is(err, lifecycle.ErrJailNotFound) {
		t.Fatalf("missing jail error = %v", err)
	}

	ambiguous := jail.Jail{
		ID: "aaaaaaaaa1", Name: "bbbbbbbbbb", State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias, RestartPolicy: jail.RestartNo,
	}
	other := jail.Jail{
		ID: "bbbbbbbbbb", Name: "other", State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias, RestartPolicy: jail.RestartNo,
	}
	ambiguousStore := state.New(t.TempDir())
	if err := ambiguousStore.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{ambiguous, other},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&statePortService{store: ambiguousStore}).List(ctx, "bbbbbbbbbb"); !errors.Is(err, errPortJailAmbiguous) {
		t.Fatalf("ambiguous jail error = %v", err)
	}

	corruptDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corruptDir, state.JailsName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&statePortService{store: state.New(corruptDir)}).List(ctx, "web"); err == nil ||
		!strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("load error = %v", err)
	}
}

func TestParsePrivatePort(t *testing.T) {
	for _, testCase := range []struct {
		value    string
		port     string
		protocol string
		wantErr  bool
	}{
		{value: "80", port: "80", protocol: "tcp"},
		{value: "53/UDP", port: "53", protocol: "udp"},
		{value: "443/tcp", port: "443", protocol: "tcp"},
		{value: "", wantErr: true},
		{value: "0", wantErr: true},
		{value: "65536", wantErr: true},
		{value: "080", wantErr: true},
		{value: "abc", wantErr: true},
		{value: "80/icmp", wantErr: true},
		{value: "80/", wantErr: true},
	} {
		port, protocol, err := parsePrivatePort(testCase.value)
		if testCase.wantErr {
			if err == nil {
				t.Errorf("parsePrivatePort(%q) returned no error", testCase.value)
			}
			continue
		}
		if err != nil || port != testCase.port || protocol != testCase.protocol {
			t.Errorf("parsePrivatePort(%q) = %q, %q, %v", testCase.value, port, protocol, err)
		}
	}
}

func TestPortFormatsFilteringAndErrors(t *testing.T) {
	resetPortFactory(t)
	service := &stubPortService{records: []portOutputRecord{
		{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
		{HostIP: "127.0.0.1", HostPort: "5353", JailPort: "53", Protocol: "udp"},
	}}
	portFactory = func() (portService, error) { return service, nil }

	for _, testCase := range []struct {
		name string
		args []string
		set  map[string]string
		want []string
	}{
		{name: "table", args: []string{"web"}, want: []string{"HOST_IP", "JAIL_PORT", "8080", "80", "tcp"}},
		{name: "json", args: []string{"web"}, set: map[string]string{"format": "json"},
			want: []string{`"host_port":"8080"`, `"protocol":"udp"`}},
		{name: "template", args: []string{"web"}, set: map[string]string{"format": "{{.host_port}}:{{.jail_port}}"},
			want: []string{"8080:80", "5353:53"}},
		{name: "filtered", args: []string{"web", "53/udp"}, want: []string{"127.0.0.1", "5353", "53", "udp"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			command := newPortTestCommand()
			for flag, value := range testCase.set {
				if err := command.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			command.SetOut(out)
			if err := runPort(command, testCase.args); err != nil {
				t.Fatalf("runPort error: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q missing %q", out.String(), want)
				}
			}
			if testCase.name == "filtered" && strings.Contains(out.String(), "8080") {
				t.Errorf("filtered output included unrelated mapping:\n%s", out.String())
			}
		})
	}
	if service.ref != "web" {
		t.Errorf("service ref = %q", service.ref)
	}

	cases := []struct {
		name string
		args []string
		set  map[string]string
	}{
		{name: "no jail"},
		{name: "extra args", args: []string{"web", "80", "extra"}},
		{name: "bad private port", args: []string{"web", "bad"}},
		{name: "bad format", args: []string{"web"}, set: map[string]string{"format": "{{"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			calls := 0
			portFactory = func() (portService, error) { calls++; return service, nil }
			command := newPortTestCommand()
			for flag, value := range testCase.set {
				if err := command.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := runPort(command, testCase.args); err == nil || calls != 0 {
				t.Fatalf("error=%v calls=%d", err, calls)
			}
		})
	}

	portFactory = func() (portService, error) { return service, nil }
	noMatch := newPortTestCommand()
	if err := runPort(noMatch, []string{"web", "999/tcp"}); err == nil ||
		!strings.Contains(err.Error(), "no port mapping") {
		t.Fatalf("no match error = %v", err)
	}
	boom := errors.New("boom")
	portFactory = func() (portService, error) { return nil, boom }
	if err := runPort(newPortTestCommand(), []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	portFactory = func() (portService, error) { return &stubPortService{err: boom}, nil }
	if err := runPort(newPortTestCommand(), []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	portFactory = func() (portService, error) { return service, nil }
	failing := newPortTestCommand()
	failing.SetOut(failingWriter{})
	if err := runPort(failing, []string{"web"}); err == nil {
		t.Fatal("write failure returned no error")
	}
}

func TestPortFactoryConfigurationAndCommands(t *testing.T) {
	resetPortFactory(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := portFactory()
	if err != nil || service == nil {
		t.Fatalf("portFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := portFactory(); err == nil {
		t.Fatal("portFactory invalid config returned no error")
	}
	if jailPortCommand.RunE == nil || portCommand.RunE == nil ||
		!hasFlag(jailPortCommand, "format") || !hasFlag(portCommand, "format") {
		t.Error("port commands do not share the format handler")
	}
}
