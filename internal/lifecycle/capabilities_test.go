package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestCapabilitiesPersistAcrossCreateStartAndRestart(t *testing.T) {
	capabilities := []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm}
	fixture, created := newStartFixture(t, func(f *runFixture) {
		f.options.Capabilities = capabilities
	})
	if !reflect.DeepEqual(created.Capabilities, capabilities) {
		t.Fatalf("created capabilities = %v, want %v", created.Capabilities, capabilities)
	}
	if saved := fixture.store.savedJails.Jails[0].Capabilities; !reflect.DeepEqual(saved, capabilities) {
		t.Fatalf("saved capabilities = %v, want %v", saved, capabilities)
	}
	assertRenderedCapabilities(t, created.ConfigPath, []string{`sysvmsg = "new";`, `sysvshm = "new";`})

	fixture.jails.writeConfig = false
	started, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
	if err != nil || len(started) != 1 {
		t.Fatalf("Start = %+v, %v", started, err)
	}
	if !reflect.DeepEqual(started[0].Capabilities, capabilities) ||
		!reflect.DeepEqual(fixture.jails.params.Capabilities, capabilities) {
		t.Errorf("started capabilities=%v params=%v", started[0].Capabilities, fixture.jails.params.Capabilities)
	}
	assertRenderedCapabilities(t, created.ConfigPath, []string{`sysvmsg = "new";`, `sysvshm = "new";`})

	restarted, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
	if err != nil || len(restarted) != 1 {
		t.Fatalf("Restart = %+v, %v", restarted, err)
	}
	if !reflect.DeepEqual(restarted[0].Capabilities, capabilities) ||
		!reflect.DeepEqual(fixture.jails.params.Capabilities, capabilities) {
		t.Errorf("restarted capabilities=%v params=%v", restarted[0].Capabilities, fixture.jails.params.Capabilities)
	}
	if saved := fixture.store.savedJails.Jails[0].Capabilities; !reflect.DeepEqual(saved, capabilities) {
		t.Errorf("restarted saved capabilities = %v, want %v", saved, capabilities)
	}
	assertRenderedCapabilities(t, created.ConfigPath, []string{`sysvmsg = "new";`, `sysvshm = "new";`})
}

func TestRunPersistsAndStartsCapabilities(t *testing.T) {
	fixture := newRunFixture(t)
	capabilities := []jail.Capability{
		jail.CapabilitySysVMsg, jail.CapabilitySysVSem, jail.CapabilitySysVShm,
	}
	fixture.options.Capabilities = capabilities
	fixture.jails.writeConfig = false
	record, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !reflect.DeepEqual(record.Capabilities, capabilities) ||
		!reflect.DeepEqual(fixture.jails.params.Capabilities, capabilities) {
		t.Errorf("run capabilities record=%v params=%v", record.Capabilities, fixture.jails.params.Capabilities)
	}
	if saved := fixture.store.savedJails.Jails[0].Capabilities; !reflect.DeepEqual(saved, capabilities) {
		t.Errorf("saved capabilities = %v, want %v", saved, capabilities)
	}
	assertRenderedCapabilities(t, record.ConfigPath, []string{
		`sysvmsg = "new";`, `sysvsem = "new";`, `sysvshm = "new";`,
	})
}

func TestCreateDefaultsCapabilitiesToEmpty(t *testing.T) {
	fixture := newRunFixture(t)
	record, err := fixture.runner.Create(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if len(record.Capabilities) != 0 || len(fixture.store.savedJails.Jails[0].Capabilities) != 0 {
		t.Fatalf("default capabilities record=%v saved=%v",
			record.Capabilities, fixture.store.savedJails.Jails[0].Capabilities)
	}
	data, err := os.ReadFile(record.ConfigPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	for _, unwanted := range []string{"sysvmsg", "sysvsem", "sysvshm", "sysvipc", "allow.sysvipc"} {
		if strings.Contains(string(data), unwanted) {
			t.Errorf("default config contains %q:\n%s", unwanted, data)
		}
	}
}

func TestRunAndCreateRejectInvalidCapabilitiesBeforeMutation(t *testing.T) {
	cases := []struct {
		name string
		caps []jail.Capability
	}{
		{name: "alias", caps: []jail.Capability{"sysvipc"}},
		{name: "unsorted", caps: []jail.Capability{jail.CapabilitySysVShm, jail.CapabilitySysVSem}},
		{name: "duplicate", caps: []jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVMsg}},
		{name: "unknown", caps: []jail.Capability{"inherit"}},
		{name: "raw", caps: []jail.Capability{"allow.sysvipc"}},
	}
	operations := []struct {
		name string
		run  func(*runFixture) (jail.Jail, error)
	}{
		{name: "run", run: func(f *runFixture) (jail.Jail, error) {
			return f.runner.Run(context.Background(), "freebsd:14.5-RELEASE", f.options)
		}},
		{name: "create", run: func(f *runFixture) (jail.Jail, error) {
			return f.runner.Create(context.Background(), "freebsd:14.5-RELEASE", f.options)
		}},
	}
	for _, testCase := range cases {
		for _, operation := range operations {
			t.Run(testCase.name+"/"+operation.name, func(t *testing.T) {
				fixture := newRunFixture(t)
				fixture.options.Capabilities = testCase.caps
				_, err := operation.run(fixture)
				if !errors.Is(err, ErrInvalidOptions) || !errors.Is(err, jail.ErrInvalidCapability) {
					t.Fatalf("error = %v, want ErrInvalidOptions and ErrInvalidCapability", err)
				}
				if fixture.store.lockCalls != 0 || fixture.store.jailsSaves != 0 ||
					fixture.store.portsSaves != 0 || fixture.store.volumesSaves != 0 ||
					fixture.store.appends != 0 || len(fixture.datasets.clones) != 0 ||
					fixture.jails.starts != 0 || len(fixture.addresses.adds) != 0 {
					t.Errorf("invalid capabilities mutated resources: "+
						"locks=%d saves=%d/%d/%d events=%d clones=%v starts=%d adds=%v",
						fixture.store.lockCalls, fixture.store.jailsSaves, fixture.store.portsSaves,
						fixture.store.volumesSaves, fixture.store.appends, fixture.datasets.clones,
						fixture.jails.starts, fixture.addresses.adds)
				}
			})
		}
	}
}

func TestStartRejectsInvalidPersistedCapabilitiesBeforeMutation(t *testing.T) {
	cases := [][]jail.Capability{
		{"sysvipc"},
		{jail.CapabilitySysVShm, jail.CapabilitySysVSem},
		{jail.CapabilitySysVMsg, jail.CapabilitySysVMsg},
		{"inherit"},
	}
	for _, capabilities := range cases {
		t.Run(strings.Join(capabilityStrings(capabilities), ","), func(t *testing.T) {
			fixture, _ := newStartFixture(t, nil)
			fixture.store.jails.Jails[0].Capabilities = capabilities
			saves, portSaves, appends := fixture.store.jailsSaves, fixture.store.portsSaves, fixture.store.appends
			_, err := fixture.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
			if !errors.Is(err, ErrInvalidOptions) || !errors.Is(err, jail.ErrInvalidCapability) {
				t.Fatalf("Start error = %v, want ErrInvalidOptions and ErrInvalidCapability", err)
			}
			if fixture.jails.starts != 0 || len(fixture.jails.unmounted) != 0 ||
				len(fixture.addresses.adds) != 0 || fixture.store.jailsSaves != saves ||
				fixture.store.portsSaves != portSaves || fixture.store.appends != appends {
				t.Errorf("invalid persisted capabilities mutated resources: starts=%d unmounted=%v adds=%v saves=%d",
					fixture.jails.starts, fixture.jails.unmounted, fixture.addresses.adds,
					fixture.store.jailsSaves-saves)
			}
		})
	}
}

func TestRestartRejectsInvalidPersistedCapabilitiesBeforeMutation(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		fixture, _ := newRunningFixture(t, nil)
		fixture.store.jails.Jails[0].Capabilities = []jail.Capability{"sysvipc"}
		saves := fixture.store.jailsSaves
		_, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
		if !errors.Is(err, ErrInvalidOptions) || !errors.Is(err, jail.ErrInvalidCapability) {
			t.Fatalf("Restart error = %v, want ErrInvalidOptions and ErrInvalidCapability", err)
		}
		if fixture.jails.execCalls != 0 || fixture.jails.stopCalls != 0 ||
			fixture.jails.starts != 1 || len(fixture.addresses.removes) != 0 ||
			fixture.store.jailsSaves != saves ||
			fixture.store.jails.Jails[0].State != jail.StateRunning {
			t.Errorf("invalid running restart mutated resources: exec=%d stop=%d starts=%d removes=%v state=%s",
				fixture.jails.execCalls, fixture.jails.stopCalls, fixture.jails.starts,
				fixture.addresses.removes, fixture.store.jails.Jails[0].State)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		fixture, _ := newStartFixture(t, nil)
		fixture.store.jails.Jails[0].Capabilities = []jail.Capability{
			jail.CapabilitySysVShm, jail.CapabilitySysVSem,
		}
		saves := fixture.store.jailsSaves
		_, err := fixture.runner.Restart(context.Background(), []string{"demo"}, RestartOptions{})
		if !errors.Is(err, ErrInvalidOptions) || !errors.Is(err, jail.ErrInvalidCapability) {
			t.Fatalf("Restart error = %v, want ErrInvalidOptions and ErrInvalidCapability", err)
		}
		if fixture.jails.starts != 0 || len(fixture.jails.unmounted) != 0 ||
			len(fixture.addresses.adds) != 0 || fixture.store.jailsSaves != saves {
			t.Errorf("invalid stopped restart mutated resources: starts=%d unmounted=%v adds=%v saves=%d",
				fixture.jails.starts, fixture.jails.unmounted, fixture.addresses.adds,
				fixture.store.jailsSaves-saves)
		}
	})
}

func TestRunCapabilityRollbackRemovesStateAndConfig(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Capabilities = []jail.Capability{jail.CapabilitySysVShm}
	fixture.jails.startErr = errors.New("start failed")
	if _, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options); err == nil {
		t.Fatal("Run returned no error")
	}
	if len(fixture.store.savedJails.Jails) != 0 {
		t.Errorf("jail state remains after rollback: %+v", fixture.store.savedJails.Jails)
	}
	configPath := filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf")
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config remains after rollback: %v", err)
	}
}

func assertRenderedCapabilities(t *testing.T, path string, wants []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(data)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("config missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"sysvipc", "inherit", "allow.sysvipc"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("config contains unsafe %q:\n%s", unwanted, text)
		}
	}
}

func capabilityStrings(capabilities []jail.Capability) []string {
	out := make([]string, len(capabilities))
	for index, capability := range capabilities {
		out[index] = string(capability)
	}
	return out
}
