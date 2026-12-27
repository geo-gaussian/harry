package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubListService struct {
	records []jail.Jail
	err     error
	all     bool
	calls   int
}

func (s *stubListService) List(_ context.Context, all bool) ([]jail.Jail, error) {
	s.calls++
	s.all = all
	return append([]jail.Jail(nil), s.records...), s.err
}

func resetList(t *testing.T) {
	t.Helper()

	oldFactory := listFactory
	t.Cleanup(func() {
		listFactory = oldFactory
		for _, command := range []*cobra.Command{jailListCommand, psCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
		}
	})
}

func TestPSIsRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "ps") {
		t.Fatal("ps is not registered on the root command")
	}
	if !hasSubcommand(jailCommand, "ls") {
		t.Fatal("ls is not registered on the jail command")
	}
	for _, alias := range []string{"ps", "list"} {
		if !hasAlias(jailListCommand, alias) {
			t.Errorf("alias %q not found", alias)
		}
	}
	for _, flag := range []string{"all", "format", "quiet"} {
		if !hasFlag(psCommand, flag) || !hasFlag(jailListCommand, flag) {
			t.Errorf("--%s is not registered on both list commands", flag)
		}
	}
}

func TestPSListsDefaultAndAll(t *testing.T) {
	resetList(t)
	service := &stubListService{records: []jail.Jail{
		{
			ID:    "a1b2c3d4e5",
			Name:  "web",
			State: jail.StateRunning,
			Image: jail.ImageRef{Repository: "freebsd", Tag: "14.5-RELEASE"},
		},
	}}
	listFactory = func() (listService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	psCommand.SetOut(stdout)
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList error: %v", err)
	}
	if service.all {
		t.Error("all = true, want false")
	}
	if !strings.Contains(stdout.String(), "a1b2c3d4e5") {
		t.Errorf("stdout = %q", stdout.String())
	}

	stdout.Reset()
	if err := psCommand.Flags().Set("all", "true"); err != nil {
		t.Fatalf("set all: %v", err)
	}
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList -a error: %v", err)
	}
	if !service.all {
		t.Error("all = false, want true")
	}
}

func TestJailListUsesTheSameHandler(t *testing.T) {
	resetList(t)
	service := &stubListService{records: []jail.Jail{{ID: "a1b2c3d4e5"}}}
	listFactory = func() (listService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	jailListCommand.SetOut(stdout)
	if err := runList(jailListCommand, nil); err != nil {
		t.Fatalf("runList error: %v", err)
	}
	if !strings.Contains(stdout.String(), "a1b2c3d4e5") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestPSRejectsUnsupportedFlagsAndInvalidFormat(t *testing.T) {
	resetList(t)
	unsupported := &cobra.Command{Use: "ps"}
	addJailListFlags(unsupported)
	_ = unsupported.Flags().Set("filter", "name=web")
	if err := runList(unsupported, nil); err == nil {
		t.Fatal("runList accepted --filter")
	}
	calls := 0
	listFactory = func() (listService, error) { calls++; return &stubListService{}, nil }
	invalid := &cobra.Command{Use: "ps"}
	addJailListFlags(invalid)
	_ = invalid.Flags().Set("format", "{{")
	if err := runList(invalid, nil); err == nil || calls != 0 {
		t.Fatalf("invalid format error=%v factory calls=%d", err, calls)
	}
}

func TestPSStructuredFormatsQuietAndRedaction(t *testing.T) {
	resetList(t)
	exitCode := 7
	service := &stubListService{records: []jail.Jail{{
		ID: "a1b2c3d4e5", Name: "web", State: jail.StateExited, ExitCode: &exitCode,
		Image: jail.ImageRef{Repository: "demo", Tag: "latest"}, Hostname: "web.example",
		Address: "10.0.0.2", RuntimeMode: jail.RuntimeEntryPoint, Command: []string{"/bin/sh"},
		Entrypoint: []string{"/init"}, User: "app", WorkDir: "/app",
		Env: map[string]string{"SECRET": "do-not-print"}, Labels: map[string]string{"tier": "web"},
		Mounts: []jail.Mount{{Source: "dataset", Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: "data", Origin: jail.MountOriginExplicit}},
		Ports:            []jail.PortBinding{{HostIP: "127.0.0.1", HostPort: "8443", JailPort: "443", Protocol: "tcp"}},
		Resources:        jail.ResourceConfig{CPUs: "1", Memory: "256m"},
		AppliedResources: jail.ResourceConfig{CPUs: "1", Memory: "256m", PidsLimit: 64},
		RestartPolicy:    jail.RestartNo,
	}}}
	listFactory = func() (listService, error) { return service, nil }
	newCommand := func() *cobra.Command {
		command := &cobra.Command{Use: "ps"}
		addJailListFlags(command)
		return command
	}

	jsonCommand := newCommand()
	jsonResult := &bytes.Buffer{}
	jsonCommand.SetOut(jsonResult)
	if err := jsonCommand.Flags().Set("format", "json"); err != nil {
		t.Fatal(err)
	}
	if err := runList(jsonCommand, nil); err != nil {
		t.Fatalf("ps JSON error: %v", err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(jsonResult.Bytes(), &decoded); err != nil {
		t.Fatalf("ps JSON decode: %v\n%s", err, jsonResult.String())
	}
	if len(decoded) != 1 || decoded[0]["id"] != "a1b2c3d4e5" || decoded[0]["workdir"] != "/app" ||
		decoded[0]["state"] != "exited" || decoded[0]["exit_code"].(float64) != 7 ||
		decoded[0]["image"] != "demo:latest" || strings.Contains(jsonResult.String(), "do-not-print") {
		t.Fatalf("ps JSON = %s", jsonResult.String())
	}
	if env := decoded[0]["env"].(map[string]any); env["SECRET"] != "***" {
		t.Errorf("env = %+v", env)
	}
	if decoded[0]["resources"].(map[string]any)["memory"] != "256m" ||
		decoded[0]["applied_resources"].(map[string]any)["pids_limit"].(float64) != 64 {
		t.Errorf("resources = %+v", decoded[0])
	}
	if vols := decoded[0]["volumes"].([]any); len(vols) != 1 || vols[0] != "data" {
		t.Errorf("volumes = %+v", vols)
	}

	templateCommand := newCommand()
	template := &bytes.Buffer{}
	templateCommand.SetOut(template)
	if err := templateCommand.Flags().Set("format", "{{.name}} {{.state}} {{.env.SECRET}}"); err != nil {
		t.Fatal(err)
	}
	if err := runList(templateCommand, nil); err != nil || template.String() != "web exited ***\n" {
		t.Fatalf("ps template err=%v out=%q", err, template.String())
	}

	quietCommand := newCommand()
	quiet := &bytes.Buffer{}
	quietCommand.SetOut(quiet)
	if err := quietCommand.Flags().Set("quiet", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runList(quietCommand, nil); err != nil || quiet.String() != "a1b2c3d4e5\n" {
		t.Fatalf("ps quiet err=%v out=%q", err, quiet.String())
	}
	quietJSONCommand := newCommand()
	quietJSON := &bytes.Buffer{}
	quietJSONCommand.SetOut(quietJSON)
	_ = quietJSONCommand.Flags().Set("quiet", "true")
	_ = quietJSONCommand.Flags().Set("format", "json")
	if err := runList(quietJSONCommand, nil); err != nil ||
		strings.TrimSpace(quietJSON.String()) != `[{"id":"a1b2c3d4e5"}]` {
		t.Fatalf("ps quiet JSON err=%v out=%q", err, quietJSON.String())
	}

	failCommand := newCommand()
	failCommand.SetOut(failingWriter{})
	_ = failCommand.Flags().Set("quiet", "true")
	if err := runList(failCommand, nil); err == nil {
		t.Fatal("ps quiet write failure returned no error")
	}

	emptyCommand := newCommand()
	listFactory = func() (listService, error) { return &stubListService{}, nil }
	empty := &bytes.Buffer{}
	emptyCommand.SetOut(empty)
	if err := emptyCommand.Flags().Set("format", "json"); err != nil {
		t.Fatal(err)
	}
	if err := runList(emptyCommand, nil); err != nil || strings.TrimSpace(empty.String()) != "[]" {
		t.Fatalf("empty ps JSON err=%v out=%q", err, empty.String())
	}
}

func TestPSHandlesMinimalRecords(t *testing.T) {
	resetList(t)
	listFactory = func() (listService, error) {
		return &stubListService{records: []jail.Jail{{ID: "a1b2c3d4e5", State: jail.StateRunning,
			Ports: []jail.PortBinding{
				{HostPort: "8080", JailPort: "80"},
				{HostIP: "0.0.0.0", HostPort: "53", JailPort: "53", Protocol: "udp"},
			}}}}, nil
	}
	out := &bytes.Buffer{}
	psCommand.SetOut(out)
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList error: %v", err)
	}
	requireContains := []string{
		"a1b2c3d4e5", "-", "8080->80/tcp", "53->53/udp", "RESOURCES", "APPLIED",
	}
	for _, want := range requireContains {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestPSTableIncludesLimitsForRunningAndStoppedJails(t *testing.T) {
	resetList(t)
	service := &stubListService{records: []jail.Jail{
		{
			ID: "a1b2c3d4e5", Name: "running", State: jail.StateRunning,
			Resources:        jail.ResourceConfig{CPUs: "1", CPUSetCPUs: "0", Memory: "256m", PidsLimit: 64},
			AppliedResources: jail.ResourceConfig{CPUs: "1", CPUSetCPUs: "0", Memory: "256m", PidsLimit: 64},
		},
		{
			ID: "bbbbbbbbbb", Name: "stopped", State: jail.StateStopped,
			Resources: jail.ResourceConfig{Memory: "512m", MemorySwap: "1g"},
		},
	}}
	listFactory = func() (listService, error) { return service, nil }
	if err := psCommand.Flags().Set("all", "true"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	psCommand.SetOut(out)
	if err := runList(psCommand, nil); err != nil {
		t.Fatalf("runList -a error: %v", err)
	}
	text := out.String()
	runningResources := "cpus=1,cpuset_cpus=0,memory=256m,pids_limit=64"
	for _, want := range []string{"RESOURCES", "APPLIED", runningResources, "memory=512m,memory_swap=1g", "stopped"} {
		if !strings.Contains(text, want) {
			t.Errorf("ps table missing %q:\n%s", want, text)
		}
	}
	var runningRow, stoppedRow []string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 8 && fields[0] == "a1b2c3d4e5" {
			runningRow = fields
		}
		if len(fields) == 8 && fields[0] == "bbbbbbbbbb" {
			stoppedRow = fields
		}
	}
	if len(runningRow) != 8 || runningRow[6] != runningResources || runningRow[7] != runningResources {
		t.Errorf("running row = %v", runningRow)
	}
	if len(stoppedRow) != 8 || stoppedRow[6] != "memory=512m,memory_swap=1g" || stoppedRow[7] != "-" {
		t.Errorf("stopped row = %v", stoppedRow)
	}
}

func TestPSReportsFactoryFailure(t *testing.T) {
	resetList(t)
	boom := errors.New("config")
	listFactory = func() (listService, error) { return nil, boom }

	if err := runList(psCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runList error = %v, want boom", err)
	}
}

func TestPSReportsServiceFailure(t *testing.T) {
	resetList(t)
	boom := errors.New("reconcile")
	listFactory = func() (listService, error) { return &stubListService{err: boom}, nil }

	if err := runList(psCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runList error = %v, want boom", err)
	}
}

func TestPSReportsRenderFailure(t *testing.T) {
	resetList(t)
	listFactory = func() (listService, error) { return &stubListService{}, nil }
	psCommand.SetOut(failingWriter{})

	if err := runList(psCommand, nil); err == nil {
		t.Fatal("runList returned no error")
	}
}

func TestPSRejectsArguments(t *testing.T) {
	resetList(t)
	if err := psCommand.Args(psCommand, []string{"extra"}); err == nil {
		t.Fatal("ps accepted an argument")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestListFactoryBuildsAService(t *testing.T) {
	resetList(t)

	service, err := listFactory()
	if err != nil {
		t.Fatalf("listFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("listFactory returned nil")
	}
}

func TestListFactoryReportsConfigFailure(t *testing.T) {
	resetList(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, err := listFactory(); err == nil {
		t.Fatal("listFactory returned no error")
	}
}
