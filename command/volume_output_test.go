package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func validVolumeRecord(id, name string, createdAt time.Time) jail.Volume {
	dataset := "tank/harry/volumes/" + id
	return jail.Volume{
		ID: id, Name: name, Driver: "zfs", Dataset: dataset, Mountpoint: "/" + dataset,
		SizeBytes: 2048, Labels: map[string]string{"env": "test"},
		Options: map[string]string{"shared": "yes"}, Scope: "local", CreatedAt: createdAt,
	}
}

func volumeJailRecord(id, name, volumeName string) jail.Jail {
	return jail.Jail{
		ID: id, Name: name, State: jail.StateStopped,
		RuntimeMode: jail.RuntimeEntryPoint, NetworkMode: jail.NetworkLoopbackAlias,
		RestartPolicy: jail.RestartNo,
		Mounts: []jail.Mount{{
			Source: "dataset", Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: volumeName, Origin: jail.MountOriginExplicit,
		}},
	}
}

type stubVolumeService struct {
	list         []volumeOutputRecord
	inspect      []volumeOutputRecord
	listErr      error
	inspectErr   error
	listCalls    int
	inspectCalls int
	refs         []string
}

func (s *stubVolumeService) List(context.Context) ([]volumeOutputRecord, error) {
	s.listCalls++
	return append([]volumeOutputRecord(nil), s.list...), s.listErr
}

func (s *stubVolumeService) Inspect(_ context.Context, refs []string) ([]volumeOutputRecord, error) {
	s.inspectCalls++
	s.refs = append([]string(nil), refs...)
	return append([]volumeOutputRecord(nil), s.inspect...), s.inspectErr
}

func resetVolumeFactory(t *testing.T) {
	t.Helper()
	oldFactory := volumeFactory
	t.Cleanup(func() { volumeFactory = oldFactory })
}

func newVolumeListTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "ls"}
	command.Flags().String("cluster", "", "")
	command.Flags().StringP("filter", "f", "", "")
	command.Flags().String("format", "", "")
	command.Flags().BoolP("quiet", "q", false, "")
	return command
}

func newVolumeInspectTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "inspect"}
	command.Flags().StringP("format", "f", "", "")
	return command
}

func TestStateVolumeServiceListsAndInspectsWithReferences(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := state.New(dir)
	created := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	alpha := validVolumeRecord("aaaaaaaaa1", "alpha", created)
	zeta := validVolumeRecord("aaaaaaaaa2", "zeta", created.Add(time.Minute))
	if err := store.SaveVolumes(ctx, state.VolumesFile{
		SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{zeta, alpha},
	}); err != nil {
		t.Fatalf("saving volumes: %v", err)
	}
	if err := store.SaveJails(ctx, state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion,
		Jails: []jail.Jail{
			volumeJailRecord("bbbbbbbbbb", "web", "alpha"),
			volumeJailRecord("cccccccccc", "db", "alpha"),
		},
	}); err != nil {
		t.Fatalf("saving jails: %v", err)
	}
	service := &stateVolumeService{store: store}

	listed, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(listed) != 2 || listed[0].Name != "alpha" || listed[1].Name != "zeta" {
		t.Fatalf("List = %+v", listed)
	}
	if !listed[0].InUse || strings.Join(listed[0].References, ",") != "bbbbbbbbbb,cccccccccc" ||
		listed[1].InUse || len(listed[1].References) != 0 {
		t.Errorf("references = %+v", listed)
	}
	if listed[0].Labels["env"] != "test" || listed[0].Options["shared"] != "yes" || listed[0].SizeBytes != 2048 {
		t.Errorf("volume details = %+v", listed[0])
	}

	inspected, err := service.Inspect(ctx, []string{"aaaaaaaaa1", "zeta"})
	if err != nil || len(inspected) != 2 || inspected[0].Name != "alpha" || inspected[1].Name != "zeta" {
		t.Fatalf("Inspect = %+v, %v", inspected, err)
	}
	if _, err := service.Inspect(ctx, []string{"missing"}); !errors.Is(err, errVolumeNotFound) {
		t.Fatalf("missing inspect error = %v", err)
	}
}

func TestStateVolumeServiceRejectsAmbiguousAndCorruptState(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := state.New(dir)
	created := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	first := validVolumeRecord("aaaaaaaaa1", "dddddddddd", created)
	second := validVolumeRecord("dddddddddd", "other", created)
	if err := store.SaveVolumes(ctx, state.VolumesFile{
		SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{first, second},
	}); err != nil {
		t.Fatalf("saving volumes: %v", err)
	}
	service := &stateVolumeService{store: store}
	if _, err := service.Inspect(ctx, []string{"dddddddddd"}); !errors.Is(err, errVolumeAmbiguous) {
		t.Fatalf("ambiguous inspect error = %v", err)
	}

	badVolumesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badVolumesDir, state.VolumesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	badVolumes := &stateVolumeService{store: state.New(badVolumesDir)}
	if _, err := badVolumes.List(ctx); err == nil || !strings.Contains(err.Error(), "loading volumes") {
		t.Fatalf("corrupt volumes error = %v", err)
	}
	if _, err := badVolumes.Inspect(ctx, []string{"alpha"}); err == nil ||
		!strings.Contains(err.Error(), "loading volumes") {
		t.Fatalf("corrupt inspect volumes error = %v", err)
	}

	badJailsDir := t.TempDir()
	badStore := state.New(badJailsDir)
	if err := badStore.SaveVolumes(ctx, state.VolumesFile{
		SchemaVersion: state.VolumesSchemaVersion, Volumes: []jail.Volume{first},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badJailsDir, state.JailsName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&stateVolumeService{store: badStore}).List(ctx); err == nil ||
		!strings.Contains(err.Error(), "loading jails") {
		t.Fatalf("corrupt jails error = %v", err)
	}
}

func TestVolumeListFormatsQuietAndErrors(t *testing.T) {
	ctx := context.Background()
	resetVolumeFactory(t)
	service := &stubVolumeService{list: []volumeOutputRecord{{
		Name: "alpha", ID: "aaaaaaaaa1", Driver: "zfs", Dataset: "tank/harry/volumes/aaaaaaaaa1",
		Mountpoint: "/tank/harry/volumes/aaaaaaaaa1", SizeBytes: 2048, Scope: "local",
		InUse: true, References: []string{"bbbbbbbbbb", "cccccccccc"},
		CreatedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
	}}}
	volumeFactory = func() (volumeService, error) { return service, nil }

	for _, testCase := range []struct {
		name string
		args []string
		set  map[string]string
		want []string
	}{
		{name: "table", want: []string{"NAME", "DRIVER", "alpha", "2.0KB", "yes"}},
		{name: "json", set: map[string]string{"format": "json"}, want: []string{`"name":"alpha"`, `"in_use":true`}},
		{name: "template", set: map[string]string{"format": "{{.name}} {{.in_use}}"}, want: []string{"alpha true"}},
		{name: "quiet", set: map[string]string{"quiet": "true"}, want: []string{"alpha"}},
		{name: "quiet json", set: map[string]string{"quiet": "true", "format": "json"}, want: []string{`"name":"alpha"`}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			command := newVolumeListTestCommand()
			for flag, value := range testCase.set {
				if err := command.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			command.SetOut(out)
			if err := runVolumeList(command, testCase.args); err != nil {
				t.Fatalf("runVolumeList error: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q missing %q", out.String(), want)
				}
			}
		})
	}

	cases := []struct {
		name string
		args []string
		set  map[string]string
	}{
		{name: "arguments", args: []string{"extra"}},
		{name: "cluster", set: map[string]string{"cluster": "x"}},
		{name: "invalid filter", set: map[string]string{"filter": "skip=true"}},
		{name: "invalid format", set: map[string]string{"format": "{{"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			calls := 0
			volumeFactory = func() (volumeService, error) { calls++; return service, nil }
			command := newVolumeListTestCommand()
			for flag, value := range testCase.set {
				if err := command.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := runVolumeList(command, testCase.args); err == nil || calls != 0 {
				t.Fatalf("error=%v calls=%d", err, calls)
			}
		})
	}

	boom := errors.New("boom")
	volumeFactory = func() (volumeService, error) { return nil, boom }
	if err := runVolumeList(newVolumeListTestCommand(), nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	volumeFactory = func() (volumeService, error) { return &stubVolumeService{listErr: boom}, nil }
	if err := runVolumeList(newVolumeListTestCommand(), nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	volumeFactory = func() (volumeService, error) { return service, nil }
	command := newVolumeListTestCommand()
	command.SetOut(failingWriter{})
	if err := runVolumeList(command, nil); err == nil {
		t.Fatal("render failure returned no error")
	}
	_ = ctx
}

func TestVolumeInspectFormatsAndErrors(t *testing.T) {
	resetVolumeFactory(t)
	service := &stubVolumeService{inspect: []volumeOutputRecord{{
		Name: "alpha", ID: "aaaaaaaaa1", Driver: "zfs", Dataset: "tank/harry/volumes/aaaaaaaaa1",
		Mountpoint: "/tank/harry/volumes/aaaaaaaaa1", SizeBytes: 2048, Scope: "local",
		InUse: true, References: []string{"bbbbbbbbbb"}, Anonymous: true,
	}}}
	volumeFactory = func() (volumeService, error) { return service, nil }
	for _, testCase := range []struct {
		name   string
		format string
		want   []string
	}{
		{name: "table", want: []string{"NAME", "alpha", "2.0KB", "yes"}},
		{name: "json", format: "json", want: []string{`"name":"alpha"`, `"references":["bbbbbbbbbb"]`}},
		{name: "template", format: "{{.name}} {{.mountpoint}}", want: []string{"alpha /tank/harry/volumes/aaaaaaaaa1"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			command := newVolumeInspectTestCommand()
			if testCase.format != "" {
				if err := command.Flags().Set("format", testCase.format); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			command.SetOut(out)
			if err := runVolumeInspect(command, []string{"alpha"}); err != nil {
				t.Fatalf("runVolumeInspect error: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q missing %q", out.String(), want)
				}
			}
		})
	}
	if strings.Join(service.refs, ",") != "alpha" {
		t.Errorf("inspect refs = %v", service.refs)
	}

	calls := 0
	volumeFactory = func() (volumeService, error) { calls++; return service, nil }
	if err := runVolumeInspect(newVolumeInspectTestCommand(), nil); err == nil || calls != 0 {
		t.Fatalf("missing args error=%v calls=%d", err, calls)
	}
	invalid := newVolumeInspectTestCommand()
	_ = invalid.Flags().Set("format", "{{")
	if err := runVolumeInspect(invalid, []string{"alpha"}); err == nil || calls != 0 {
		t.Fatalf("invalid format error=%v calls=%d", err, calls)
	}
	boom := errors.New("boom")
	volumeFactory = func() (volumeService, error) { return nil, boom }
	if err := runVolumeInspect(newVolumeInspectTestCommand(), []string{"alpha"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	volumeFactory = func() (volumeService, error) { return &stubVolumeService{inspectErr: boom}, nil }
	if err := runVolumeInspect(newVolumeInspectTestCommand(), []string{"alpha"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	volumeFactory = func() (volumeService, error) { return service, nil }
	command := newVolumeInspectTestCommand()
	command.SetOut(failingWriter{})
	if err := runVolumeInspect(command, []string{"alpha"}); err == nil {
		t.Fatal("render failure returned no error")
	}
}

func TestVolumeOutputFormattingHelpers(t *testing.T) {
	if yesNoCell(true) != "yes" || yesNoCell(false) != "no" || yesNoCell("x") != "no" {
		t.Error("yesNoCell mismatch")
	}
	if listCell([]any{"a", "b"}) != "a,b" || listCell(nil) != "-" || listCell("x") != "-" {
		t.Error("listCell mismatch")
	}
	if mapCell(map[string]any{"b": "2", "a": "1"}) != "a=1,b=2" || mapCell(nil) != "-" || mapCell("x") != "-" {
		t.Error("mapCell mismatch")
	}
	resources := map[string]any{"cpus": "1", "memory": "256m", "pids_limit": json.Number("64"), "cpuset_cpus": ""}
	if resourceCell(resources) != "cpus=1,memory=256m,pids_limit=64" || resourceCell(map[string]any{}) != "-" ||
		resourceCell(
			"x",
		) != "-" || resourceCell(map[string]any{"cpuset_cpus": "0", "pids_limit": json.Number("0")}) != "cpuset_cpus=0" {
		t.Error("resourceCell mismatch")
	}
	if commandCell(map[string]any{"form": "exec", "args": []any{"/app", "--x"}}) != "exec /app --x" ||
		commandCell(map[string]any{"form": "shell", "command": "echo hi"}) != "shell echo hi" ||
		commandCell(map[string]any{"form": "exec"}) != "exec" || commandCell(nil) != "-" {
		t.Error("commandCell mismatch")
	}
	hc := map[string]any{"form": "shell", "command": "true", "interval": "30s", "timeout": "5s",
		"start_period": "0s", "retries": json.Number("3")}
	if healthcheckCell(hc) != "shell true interval=30s timeout=5s start_period=0s retries=3" ||
		healthcheckCell(nil) != "-" {
		t.Error("healthcheckCell mismatch")
	}
	zeroRetries := map[string]any{"form": "exec", "args": []any{"/bin/check"},
		"interval": "1m0s", "timeout": "5s", "start_period": "0s", "retries": json.Number("0")}
	if got := healthcheckCell(zeroRetries); got != "exec /bin/check interval=1m0s timeout=5s start_period=0s retries=0" {
		t.Errorf("healthcheckCell zero retries = %q", got)
	}
	if got := healthcheckCell(map[string]any{"form": "shell", "command": "true", "interval": ""}); got != "shell true" {
		t.Errorf("healthcheckCell partial = %q", got)
	}
	if got := healthcheckCell(map[string]any{}); got != "-" {
		t.Errorf("healthcheckCell empty = %q", got)
	}
}

func TestVolumeFactoryConfiguration(t *testing.T) {
	resetVolumeFactory(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := volumeFactory()
	if err != nil || service == nil {
		t.Fatalf("volumeFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := volumeFactory(); err == nil {
		t.Fatal("volumeFactory invalid config returned no error")
	}
}
