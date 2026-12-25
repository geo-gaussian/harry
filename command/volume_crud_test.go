package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type stubVolumeAdminService struct {
	created      jail.Volume
	createErr    error
	createCalls  int
	createOption volume.CreateOptions
	removed      []jail.Volume
	removeErr    error
	removeCalls  int
	refs         []string
	pruned       volume.PruneReport
	pruneErr     error
	pruneCalls   int
	pruneOption  volume.PruneOptions
	pruneHook    func(context.Context, volume.PruneOptions) (volume.PruneReport, error)
}

func (s *stubVolumeAdminService) Create(_ context.Context, options volume.CreateOptions) (jail.Volume, error) {
	s.createCalls++
	s.createOption = options
	return s.created, s.createErr
}

func (s *stubVolumeAdminService) RemoveAll(_ context.Context, refs []string) ([]jail.Volume, error) {
	s.removeCalls++
	s.refs = append([]string(nil), refs...)
	return append([]jail.Volume(nil), s.removed...), s.removeErr
}

func (s *stubVolumeAdminService) Prune(ctx context.Context, options volume.PruneOptions) (volume.PruneReport, error) {
	s.pruneCalls++
	s.pruneOption = options
	if s.pruneHook != nil {
		return s.pruneHook(ctx, options)
	}
	return s.pruned, s.pruneErr
}

func resetVolumeAdminFactory(t *testing.T) {
	t.Helper()
	oldFactory := volumeAdminFactory
	t.Cleanup(func() { volumeAdminFactory = oldFactory })
}

func newVolumeCreateTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "create"}
	command.Flags().StringP("driver", "d", "local", "")
	command.Flags().StringSlice("label", nil, "")
	command.Flags().StringToStringP("opt", "o", nil, "")
	return command
}

func newVolumeRemoveTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "rm"}
	command.Flags().BoolP("force", "f", false, "")
	return command
}

func TestVolumeAdminFactoryConfiguration(t *testing.T) {
	resetVolumeAdminFactory(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := volumeAdminFactory()
	if err != nil || service == nil {
		t.Fatalf("volumeAdminFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := volumeAdminFactory(); err == nil {
		t.Fatal("volumeAdminFactory invalid config returned no error")
	}
}

func TestVolumeCreateCommandSuccessAndOutput(t *testing.T) {
	resetVolumeAdminFactory(t)
	service := &stubVolumeAdminService{created: jail.Volume{ID: "d1e2f3a4b5", Name: "data"}}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	command := newVolumeCreateTestCommand()
	for flag, value := range map[string]string{
		"driver": "zfs", "label": "env=test,role", "opt": "compression=lz4",
	} {
		if err := command.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	out := &bytes.Buffer{}
	command.SetOut(out)
	if err := runVolumeCreate(command, []string{"data"}); err != nil {
		t.Fatalf("runVolumeCreate error: %v", err)
	}
	if out.String() != "data\n" {
		t.Errorf("output = %q, want data newline", out.String())
	}
	if service.createCalls != 1 || service.createOption.Name != "data" ||
		service.createOption.Driver != "zfs" || service.createOption.Labels["env"] != "test" ||
		service.createOption.Labels["role"] != "" || service.createOption.Options["compression"] != "lz4" {
		t.Errorf("create options = %+v calls=%d", service.createOption, service.createCalls)
	}

	service = &stubVolumeAdminService{created: jail.Volume{Name: "volume-generated"}}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	command = newVolumeCreateTestCommand()
	out = &bytes.Buffer{}
	command.SetOut(out)
	if err := runVolumeCreate(command, nil); err != nil {
		t.Fatalf("generated create error: %v", err)
	}
	if out.String() != "volume-generated\n" || service.createOption.Name != "" {
		t.Errorf("generated output=%q options=%+v", out.String(), service.createOption)
	}
}

func TestVolumeCreateCommandValidationAndFailures(t *testing.T) {
	resetVolumeAdminFactory(t)
	service := &stubVolumeAdminService{created: jail.Volume{Name: "data"}}
	calls := 0
	volumeAdminFactory = func() (volumeAdminService, error) { calls++; return service, nil }

	if err := runVolumeCreate(newVolumeCreateTestCommand(), []string{"one", "two"}); err == nil || calls != 0 {
		t.Fatalf("too many args error=%v calls=%d", err, calls)
	}
	if err := runVolumeCreate(newVolumeCreateTestCommand(), []string{" "}); err == nil || calls != 0 {
		t.Fatalf("empty name error=%v calls=%d", err, calls)
	}
	for _, testCase := range []map[string]string{
		{"label": "=value"},
		{"label": "-bad=x"},
		{"driver": "other"},
		{"opt": "quota=1g"},
	} {
		command := newVolumeCreateTestCommand()
		for flag, value := range testCase {
			if err := command.Flags().Set(flag, value); err != nil {
				t.Fatal(err)
			}
		}
		if err := runVolumeCreate(command, []string{"data"}); err == nil || calls != 0 {
			t.Fatalf("invalid %v error=%v calls=%d", testCase, err, calls)
		}
	}

	boom := errors.New("boom")
	volumeAdminFactory = func() (volumeAdminService, error) { return nil, boom }
	if err := runVolumeCreate(newVolumeCreateTestCommand(), []string{"data"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	volumeAdminFactory = func() (volumeAdminService, error) {
		return &stubVolumeAdminService{createErr: boom}, nil
	}
	if err := runVolumeCreate(newVolumeCreateTestCommand(), []string{"data"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	command := newVolumeCreateTestCommand()
	command.SetOut(failingWriter{})
	if err := runVolumeCreate(command, []string{"data"}); err == nil ||
		!strings.Contains(err.Error(), "writing output") {
		t.Fatalf("writer error = %v", err)
	}
}

func TestParseVolumeLabels(t *testing.T) {
	labels, err := parseVolumeLabels([]string{"a=1", "b", "c=d=e"})
	if err != nil {
		t.Fatalf("parseVolumeLabels error: %v", err)
	}
	if labels["a"] != "1" || labels["b"] != "" || labels["c"] != "d=e" || len(labels) != 3 {
		t.Errorf("labels = %+v", labels)
	}
	for _, value := range []string{"", "=value"} {
		if _, err := parseVolumeLabels([]string{value}); !errors.Is(err, volume.ErrInvalidOptions) {
			t.Errorf("parseVolumeLabels(%q) error = %v", value, err)
		}
	}
}

func TestVolumeRemoveCommandResultsAndErrors(t *testing.T) {
	resetVolumeAdminFactory(t)
	boom := errors.New("boom")
	service := &stubVolumeAdminService{
		removed: []jail.Volume{{Name: "alpha"}, {Name: "beta"}}, removeErr: boom,
	}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	command := newVolumeRemoveTestCommand()
	if err := command.Flags().Set("force", "true"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	command.SetOut(out)
	err := runVolumeRemove(command, []string{"alpha", "missing"})
	if !errors.Is(err, boom) {
		t.Fatalf("runVolumeRemove error = %v, want boom", err)
	}
	if out.String() != "alpha\nbeta\n" || strings.Join(service.refs, ",") != "alpha,missing" {
		t.Errorf("output=%q refs=%v", out.String(), service.refs)
	}

	calls := 0
	volumeAdminFactory = func() (volumeAdminService, error) { calls++; return service, nil }
	if err := runVolumeRemove(newVolumeRemoveTestCommand(), nil); err == nil || calls != 0 {
		t.Fatalf("missing args error=%v calls=%d", err, calls)
	}

	volumeAdminFactory = func() (volumeAdminService, error) { return nil, boom }
	if err := runVolumeRemove(newVolumeRemoveTestCommand(), []string{"alpha"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	volumeAdminFactory = func() (volumeAdminService, error) {
		return &stubVolumeAdminService{removeErr: boom}, nil
	}
	if err := runVolumeRemove(newVolumeRemoveTestCommand(), []string{"alpha"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}

	volumeAdminFactory = func() (volumeAdminService, error) {
		return &stubVolumeAdminService{removed: []jail.Volume{{Name: "alpha"}}}, nil
	}
	command = newVolumeRemoveTestCommand()
	command.SetOut(failingWriter{})
	if err := runVolumeRemove(command, []string{"alpha"}); err == nil ||
		!strings.Contains(err.Error(), "writing output") {
		t.Fatalf("writer error = %v", err)
	}
	volumeAdminFactory = func() (volumeAdminService, error) {
		return &stubVolumeAdminService{removed: []jail.Volume{{Name: "alpha"}}, removeErr: boom}, nil
	}
	command = newVolumeRemoveTestCommand()
	command.SetOut(failingWriter{})
	err = runVolumeRemove(command, []string{"alpha"})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "writing output") {
		t.Fatalf("joined writer error = %v", err)
	}
}

func TestVolumeListFiltersAndShorthand(t *testing.T) {
	resetVolumeFactory(t)
	service := &stubVolumeService{list: []volumeOutputRecord{
		{Name: "alpha", Driver: "zfs", InUse: true, Labels: map[string]string{"env": "dev"}},
		{Name: "beta", Driver: "local", InUse: false, Labels: map[string]string{"env": "prod"}},
		{Name: "gamma", Driver: "zfs", InUse: false, Labels: map[string]string{}},
	}}
	volumeFactory = func() (volumeService, error) { return service, nil }
	for _, testCase := range []struct {
		filter string
		want   []string
		absent []string
	}{
		{filter: "", want: []string{"alpha", "beta", "gamma"}},
		{filter: "dangling=true", want: []string{"beta", "gamma"}, absent: []string{"alpha"}},
		{filter: "dangling=false", want: []string{"alpha"}, absent: []string{"beta"}},
		{filter: "name=alpha", want: []string{"alpha"}, absent: []string{"beta"}},
		{filter: "driver=local", want: []string{"beta"}, absent: []string{"alpha"}},
		{filter: "label=env", want: []string{"alpha", "beta"}, absent: []string{"gamma"}},
		{filter: "label=env=prod", want: []string{"beta"}, absent: []string{"alpha"}},
	} {
		t.Run(testCase.filter, func(t *testing.T) {
			command := newVolumeListTestCommand()
			if testCase.filter != "" {
				if err := command.Flags().Set("filter", testCase.filter); err != nil {
					t.Fatal(err)
				}
			}
			out := &bytes.Buffer{}
			command.SetOut(out)
			if err := runVolumeList(command, nil); err != nil {
				t.Fatalf("runVolumeList error: %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output missing %q:\n%s", want, out.String())
				}
			}
			for _, absent := range testCase.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("output contains filtered %q:\n%s", absent, out.String())
				}
			}
		})
	}

	for _, filter := range []string{
		" dangling=true", "dangling=true\n", "dangling", "=x", "dangling=yes",
		"skip=true", "label==dev",
	} {
		if _, err := parseVolumeFilter(filter); err == nil {
			t.Errorf("parseVolumeFilter(%q) returned no error", filter)
		}
	}

	if !hasSubcommand(rootCommand, "volumes") {
		t.Fatal("volumes shorthand is not registered on rootCommand")
	}
	if volumeCreateCommand.RunE == nil || volumeRemoveCommand.RunE == nil || volumesCommand.RunE == nil {
		t.Error("volume command handler is missing")
	}
	for _, flag := range []string{"cluster", "filter", "format", "quiet"} {
		if !hasFlag(volumesCommand, flag) {
			t.Errorf("volumes shorthand missing flag --%s", flag)
		}
	}
}
