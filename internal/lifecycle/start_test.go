package lifecycle

import (
	"context"
	"errors"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStartFixture(t *testing.T, mutate func(*runFixture)) (*runFixture, jail.Jail) {
	t.Helper()
	f := newRunFixture(t)
	f.options.Name = "demo"
	if mutate != nil {
		mutate(f)
	}
	f.runner.WithDefaults(f.options)
	record, err := f.runner.Create(context.Background(), "freebsd:14.5-RELEASE", f.options)
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	return f, record
}

func TestStartStartsStoppedJail(t *testing.T) {
	f, record := newStartFixture(t, nil)
	started, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{})
	if err != nil || len(started) != 1 {
		t.Fatalf("Start = %+v, %v", started, err)
	}
	got := started[0]
	if got.State != jail.StateRunning || got.JID != 7 || got.StartedAt == nil || got.Name != "demo" ||
		len(f.addresses.adds) != 1 || f.addresses.adds[0] != "lo1 10.0.0.2/24" || f.jails.starts != 1 {
		t.Errorf("record=%+v adds=%v starts=%d", got, f.addresses.adds, f.jails.starts)
	}
	if len(f.jails.unmounted) == 0 || f.jails.unmounted[0] != filepath.Join(f.datasets.mountpoint, "dev") {
		t.Errorf("unmounted = %v, want stale devfs cleared before start", f.jails.unmounted)
	}
	if f.jails.params.Path != f.datasets.mountpoint || f.jails.params.IP4Addr != record.Address ||
		f.jails.params.Env != nil || len(f.jails.params.Command) != 3 || len(f.datasets.clones) != 1 ||
		f.store.events[len(f.store.events)-1].Action != "jail.start" ||
		f.store.savedJails.Jails[0].State != jail.StateRunning {
		t.Errorf(
			"params=%+v clones=%v events=%+v saved=%+v",
			f.jails.params,
			f.datasets.clones,
			f.store.events,
			f.store.savedJails.Jails,
		)
	}
}

func TestStartRejectsInvalidOptionsAndStates(t *testing.T) {
	options := []StartOptions{{}, {Interactive: true}, {DetachKeys: "ctrl-p"}, {Attach: true}}
	refsList := [][]string{nil, {"demo"}, {"demo"}, {"demo", "other"}}
	for i, option := range options {
		f, _ := newStartFixture(t, nil)
		if _, err := f.runner.Start(context.Background(), refsList[i], option); !errors.Is(err, ErrInvalidOptions) ||
			f.jails.starts != 0 || len(f.addresses.adds) != 0 {
			t.Errorf("Start(%v, %+v) error = %v", refsList[i], option, err)
		}
	}
	states := []struct {
		state jail.State
		want  error
	}{
		{jail.StateRunning, ErrJailAlreadyRunning}, {jail.StatePaused, ErrJailNotStartable},
		{jail.StateExited, ErrJailNotStartable}, {jail.StateError, ErrJailNotStartable},
		{jail.StatePartial, ErrJailNotStartable}, {jail.StateCreating, ErrJailNotStartable},
	}
	for _, testCase := range states {
		f, _ := newStartFixture(t, nil)
		f.store.jails.Jails[0].State = testCase.state
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(
			err,
			testCase.want,
		) {
			t.Errorf("state %s error = %v, want %v", testCase.state, err, testCase.want)
		}
	}
	f, _ := newStartFixture(t, nil)
	if _, err := f.runner.Start(context.Background(), []string{"missing"}, StartOptions{}); !errors.Is(
		err,
		ErrJailNotFound,
	) {
		t.Errorf("missing error = %v", err)
	}
	duplicate := f.store.jails.Jails[0]
	duplicate.ID = "bbbbbbbbbb"
	f.store.jails.Jails = append(f.store.jails.Jails, duplicate)
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(
		err,
		ErrJailAmbiguous,
	) {
		t.Errorf("ambiguous error = %v", err)
	}
	f, _ = newStartFixture(t, nil)
	boom := errors.New("reconcile")
	f.runner.WithReconciler(&stubReconciler{err: boom})
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
		t.Errorf("reconcile error = %v", err)
	}
	f, _ = newStartFixture(t, nil)
	f.store.loadJailsAt = map[int]error{f.store.lockCalls: boom}
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
		t.Errorf("fallback load error = %v", err)
	}
}

func TestStartMultipleTargetsAndAttach(t *testing.T) {
	f, _ := newStartFixture(t, nil)
	started, err := f.runner.Start(context.Background(), []string{"demo", "missing"}, StartOptions{})
	if err == nil || !strings.Contains(err.Error(), "missing") || len(started) != 1 ||
		started[0].State != jail.StateRunning {
		t.Fatalf("multi Start = %+v, %v", started, err)
	}
	f, _ = newStartFixture(t, nil)
	f.jails.list = []jail.Runtime{{JID: 7, Name: "demo"}}
	f.jails.execResult = runner.Result{ExitCode: 5}
	started, err = f.runner.Start(context.Background(), []string{"demo"}, StartOptions{Attach: true, Interactive: true})
	if err != nil || len(started) != 1 || started[0].State != jail.StateExited ||
		started[0].ExitCode == nil || *started[0].ExitCode != 5 {
		t.Fatalf("attached Start = %+v, %v", started, err)
	}
	if !f.jails.execAttached || f.jails.removeCalls != 1 || f.release.calls != 1 {
		t.Errorf("attach exec=%v removes=%d releases=%d", f.jails.execAttached, f.jails.removeCalls, f.release.calls)
	}
	script, _ := os.ReadFile(filepath.Join(f.datasets.mountpoint, ".harry-start"))
	if !strings.Contains(string(script), "sleep 3600") {
		t.Errorf("script=%q", script)
	}
	f, _ = newStartFixture(t, func(f *runFixture) { f.options.Publish = []string{"8080:80"} })
	f.jails.list = []jail.Runtime{{JID: 7, Name: "demo"}}
	boom := errors.New("jexec")
	f.jails.execErr = boom
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{Attach: true}); !errors.Is(
		err,
		boom,
	) {
		t.Fatalf("failed attached Start = %v", err)
	}
	if f.jails.removeCalls != 1 || len(f.addresses.removes) != 1 || f.redirects.removes != 1 ||
		f.store.jails.Jails[0].State != jail.StateStopped || f.store.jails.Jails[0].JID != 0 {
		t.Errorf("attach rollback state=%+v removes=%d addresses=%v redirects=%d",
			f.store.jails.Jails[0], f.jails.removeCalls, f.addresses.removes, f.redirects.removes)
	}
}

func TestStartAttachWrappingAndLaunchFailures(t *testing.T) {
	f, record := newStartFixture(t, nil)
	plan := runPlan{
		record: record, interfaceName: "lo1", addressCIDR: "10.0.0.2/24", startOnly: true,
		launch: jail.LaunchOptions{WorkDir: "relative"},
	}
	if _, err := f.runner.attach(context.Background(), plan, jail.Jail{Name: "demo"}); err == nil ||
		!strings.Contains(err.Error(), "wrapping") || f.store.jails.Jails[0].State != jail.StateStopped {
		t.Fatalf("attach wrapping error = %v state=%q", err, f.store.jails.Jails[0].State)
	}
	boom := errors.New("boom")
	cases := []struct {
		name                    string
		publish                 bool
		mutate                  func(*runFixture)
		remove, addr, redirects int
	}{
		{name: "address add", mutate: func(f *runFixture) { f.addresses.addErr = boom }},
		{name: "jail start", mutate: func(f *runFixture) { f.jails.startErr = boom }, addr: 1},
		{
			name:   "mark running save",
			mutate: func(f *runFixture) { f.store.saveJailsAt, f.store.saveJailsErr = f.store.jailsSaves+1, boom },
			remove: 1,
			addr:   1,
		},
		{name: "mark running event", mutate: func(f *runFixture) { f.store.appendErr = boom }, remove: 1, addr: 1},
		{
			name:      "redirect apply",
			publish:   true,
			mutate:    func(f *runFixture) { f.redirects.applyErr = boom },
			remove:    1,
			addr:      1,
			redirects: 1,
		},
	}
	for _, testCase := range cases {
		f, _ := newStartFixture(t, func(f *runFixture) {
			if testCase.publish {
				f.options.Publish = []string{"8080:80"}
			}
		})
		testCase.mutate(f)
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err == nil ||
			f.jails.removeCalls != testCase.remove || len(f.addresses.removes) != testCase.addr ||
			f.redirects.removes != testCase.redirects || f.redirects.applies != testCase.redirects ||
			f.store.jails.Jails[0].State != jail.StateStopped || f.store.jails.Jails[0].JID != 0 {
			t.Errorf("%s: err=%v remove=%d addr=%v redirects=%d applies=%d state=%+v", testCase.name, err,
				f.jails.removeCalls, f.addresses.removes, f.redirects.removes, f.redirects.applies, f.store.jails.Jails[0])
		}
	}
	f, _ = newStartFixture(t, nil)
	f.runner.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if strings.HasSuffix(path, ".conf") {
			return boom
		}
		return os.WriteFile(path, data, mode)
	}
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) ||
		f.jails.starts != 0 || len(f.addresses.adds) != 0 || f.store.jails.Jails[0].State != jail.StateStopped {
		t.Fatalf("write failure error=%v starts=%d adds=%v", err, f.jails.starts, f.addresses.adds)
	}
}

func TestRollbackStartAndRestoreStopped(t *testing.T) {
	f, record := newStartFixture(t, nil)
	f.store.jails.Jails[0].State = jail.StateRunning
	f.store.jails.Jails[0].JID = 7
	cause, removeErr, redirectErr, addressErr := errors.New(
		"cause",
	), errors.New(
		"remove",
	), errors.New(
		"redirect",
	), errors.New(
		"address",
	)
	f.jails.removeErr, f.redirects.removeErr, f.addresses.removeErr = removeErr, redirectErr, addressErr
	plan := runPlan{
		record: record, interfaceName: "lo1", addressCIDR: "10.0.0.2/24",
		redirects: []network.Redirect{{HostPort: 8080}}, startOnly: true,
	}
	err := f.runner.rollbackStart(context.Background(), plan, true, true, cause)
	for _, want := range []error{cause, removeErr, redirectErr, addressErr} {
		if !errors.Is(err, want) {
			t.Errorf("rollback error = %v, want %v", err, want)
		}
	}
	if f.store.jails.Jails[0].State != jail.StateStopped || f.store.jails.Jails[0].JID != 0 {
		t.Errorf("state = %+v", f.store.jails.Jails[0])
	}
	boom := errors.New("boom")
	t.Run("restore branches", func(t *testing.T) {
		f, record := newStartFixture(t, nil)
		before := f.store.jailsSaves
		if err := f.runner.restoreStopped(context.Background(), runPlan{record: record}); err != nil ||
			f.store.jailsSaves != before {
			t.Errorf("already stopped restore = %v saves=%d", err, f.store.jailsSaves)
		}
		for _, testCase := range []struct {
			name   string
			mutate func(*runFixture)
			want   error
		}{
			{"lock", func(f *runFixture) {
				f.store.jails.Jails[0].State = jail.StateRunning
				f.store.lockErrAt, f.store.lockErr = f.store.lockCalls+1, boom
			}, boom},
			{"load", func(f *runFixture) {
				f.store.jails.Jails[0].State = jail.StateRunning
				f.store.loadJailsAt = map[int]error{f.store.lockCalls + 1: boom}
			}, boom},
			{"save", func(f *runFixture) {
				f.store.jails.Jails[0].State = jail.StateRunning
				f.store.saveJailsErr = boom
			}, boom},
			{"missing", func(f *runFixture) { f.store.jails.Jails = nil }, ErrJailNotFound},
		} {
			f, record := newStartFixture(t, nil)
			testCase.mutate(f)
			if err := f.runner.restoreStopped(context.Background(), runPlan{record: record}); !errors.Is(err, testCase.want) {
				t.Errorf("%s error = %v, want %v", testCase.name, err, testCase.want)
			}
		}
	})
	t.Run("copies pointers and skips other records", func(t *testing.T) {
		f, record := newStartFixture(t, nil)
		code, started, finished := 4, time.Date(
			2026,
			12,
			12,
			1,
			0,
			0,
			0,
			time.UTC,
		), time.Date(
			2026,
			12,
			12,
			1,
			1,
			0,
			0,
			time.UTC,
		)
		record.ExitCode, record.StartedAt, record.FinishedAt = &code, &started, &finished
		other := jail.Jail{ID: "ffffffffff", Name: "other", State: jail.StateRunning}
		f.store.jails.Jails = []jail.Jail{other, {ID: record.ID, Name: record.Name, State: jail.StateRunning, JID: 7}}
		if err := f.runner.restoreStopped(context.Background(), runPlan{record: record}); err != nil {
			t.Fatalf("restoreStopped error: %v", err)
		}
		restored := f.store.jails.Jails[1]
		if restored.State != jail.StateStopped || restored.JID != 0 || restored.ExitCode == nil ||
			*restored.ExitCode != 4 ||
			restored.StartedAt == nil ||
			!restored.StartedAt.Equal(started) ||
			restored.FinishedAt == nil ||
			!restored.FinishedAt.Equal(finished) ||
			f.store.jails.Jails[0].State != jail.StateRunning {
			t.Errorf("restored = %+v other=%+v", restored, f.store.jails.Jails[0])
		}
	})
	t.Run("rollback reports restore failure", func(t *testing.T) {
		f, record := newStartFixture(t, nil)
		f.store.jails.Jails = nil
		err := f.runner.rollbackStart(context.Background(), runPlan{record: record}, false, false, cause)
		if !errors.Is(err, cause) || !errors.Is(err, ErrJailNotFound) {
			t.Errorf("rollback error = %v", err)
		}
	})
}

func TestStartPreparePlanValidation(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		mutate func(*runFixture)
		want   error
	}{
		{func(f *runFixture) { f.runner.defaults.Subnet = "10.0.0.0/31" }, ErrInvalidOptions},
		{func(f *runFixture) { f.runner.defaults.DevfsRuleset = "ten" }, ErrInvalidOptions},
		{func(f *runFixture) { f.runner.defaults.Interface = "" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].Name = "bad name" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].NetworkMode = "" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].Dataset = "" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].Address = "nope" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].Address = "10.0.1.2" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.images.Images = nil }, ErrImageNotRegistered},
		{func(f *runFixture) { f.store.jails.Jails[0].Image = jail.ImageRef{} }, nil},
		{func(f *runFixture) { f.store.images.Images[0].Dataset = "" }, ErrInvalidOptions},
		{func(f *runFixture) { f.datasets.getErrAt, f.datasets.getErr = "mounted", boom }, boom},
		{func(f *runFixture) { f.datasets.getErrAt, f.datasets.getErr = "mountpoint", boom }, boom},
		{func(f *runFixture) { f.datasets.mountpoint = "relative" }, nil},
		{func(f *runFixture) { f.store.jails.Jails[0].RuntimeMode = "other" }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].RuntimeMode = jail.RuntimeRunControl }, ErrInvalidOptions},
		{func(f *runFixture) { f.store.jails.Jails[0].User = "app" }, nil},
	}
	for index, testCase := range cases {
		f, _ := newStartFixture(t, nil)
		testCase.mutate(f)
		_, err := f.runner.Start(context.Background(), []string{f.store.jails.Jails[0].ID}, StartOptions{})
		if err == nil || (testCase.want != nil && !errors.Is(err, testCase.want)) {
			t.Errorf("case %d error = %v, want %v", index, err, testCase.want)
		}
		if f.jails.starts != 0 || len(f.addresses.adds) != 0 {
			t.Errorf("case %d mutated host resources", index)
		}
	}
}

func TestStartLookupImageFallbackAndPreparationErrors(t *testing.T) {
	f, _ := newStartFixture(t, nil)
	records, err := f.runner.reconcileRecords(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	target := records[0]
	target.Image = jail.ImageRef{Repository: "freebsd", Tag: "14.5-RELEASE", Digest: testRunImage().Digest}
	if got, err := f.runner.lookupRecordImage(context.Background(), target); err != nil ||
		got.Digest != testRunImage().Digest {
		t.Errorf("fallback lookup = %+v, %v", got, err)
	}
	boom := errors.New("boom")
	f, _ = newStartFixture(t, nil)
	f.store.loadImagesErr = boom
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
		t.Errorf("load images error = %v", err)
	}
	f, _ = newStartFixture(t, nil)
	f.store.lockErrAt, f.store.lockErr = f.store.lockCalls+1, boom
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
		t.Errorf("allocation lock error = %v", err)
	}
}

func TestStartEnsureAllocationsBranches(t *testing.T) {
	boom := errors.New("boom")
	t.Run("load ports", func(t *testing.T) {
		f, _ := newStartFixture(t, nil)
		f.store.loadPortsAt = map[int]error{f.store.lockCalls + 1: boom}
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("address conflict", func(t *testing.T) {
		f, _ := newStartFixture(t, nil)
		address := f.store.ports.Addresses[0].Address
		f.store.ports.Addresses = append(
			f.store.ports.Addresses,
			state.AddressAllocation{Address: address, JailID: "bbbbbbbbbb"},
		)
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(
			err,
			ErrAddressUnavailable,
		) ||
			f.jails.starts != 0 {
			t.Errorf("conflict error=%v starts=%d", err, f.jails.starts)
		}
	})
	t.Run("reserve missing address", func(t *testing.T) {
		f, _ := newStartFixture(t, nil)
		f.store.ports.Addresses = nil
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err != nil ||
			len(f.store.savedPorts.Addresses) != 1 || f.store.savedPorts.Addresses[0].JailID != "a1b2c3d4e5" {
			t.Errorf("Start error=%v saved=%+v", err, f.store.savedPorts.Addresses)
		}
	})
	t.Run("synthesize allocations", func(t *testing.T) {
		f, _ := newStartFixture(t, func(f *runFixture) { f.options.Publish = []string{"8080:80"} })
		f.store.ports.Ports = nil
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err != nil ||
			len(f.store.savedPorts.Ports) != 1 || f.store.savedPorts.Ports[0].HostPort != 8080 ||
			f.redirects.applies != 1 || len(f.jails.params.Allow) != 1 {
			t.Errorf("Start error=%v ports=%+v redirects=%d allow=%v",
				err, f.store.savedPorts.Ports, f.redirects.applies, f.jails.params.Allow)
		}
	})
	for _, testCase := range []struct {
		name    string
		binding jail.PortBinding
		want    error
	}{
		{"bad host port", jail.PortBinding{HostPort: "bad", JailPort: "80"}, ErrInvalidOptions},
		{"bad jail port", jail.PortBinding{HostPort: "8080", JailPort: "bad"}, ErrInvalidOptions},
		{"bad protocol", jail.PortBinding{HostPort: "8080", JailPort: "80", Protocol: "other"}, ErrInvalidOptions},
	} {
		f, _ := newStartFixture(t, nil)
		f.store.ports.Ports = nil
		f.store.jails.Jails[0].Ports = []jail.PortBinding{testCase.binding}
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(
			err,
			testCase.want,
		) {
			t.Errorf("%s error = %v", testCase.name, err)
		}
	}
	t.Run("host port conflict", func(t *testing.T) {
		f, _ := newStartFixture(t, func(f *runFixture) { f.options.Publish = []string{"8080:80"} })
		f.store.ports.Ports = []state.PortAllocation{
			{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "bbbbbbbbbb"},
		}
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(
			err,
			state.ErrPortInUse,
		) {
			t.Errorf("conflict error = %v", err)
		}
	})
	t.Run("save failure", func(t *testing.T) {
		f, _ := newStartFixture(t, nil)
		f.store.ports.Addresses = nil
		f.store.savePortsAt, f.store.savePortsErr = f.store.portsSaves+1, boom
		if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); !errors.Is(err, boom) {
			t.Errorf("save error = %v", err)
		}
	})
	if portKey("", 80, "tcp") != "0.0.0.0/80/tcp" {
		t.Errorf("portKey = %q", portKey("", 80, "tcp"))
	}
	if allocation, err := allocationFromBinding(jail.PortBinding{HostPort: "8080", JailPort: "80"},
		"a1b2c3d4e5", time.Now()); err != nil ||
		allocation.HostIP != "0.0.0.0" ||
		allocation.Protocol != "tcp" {
		t.Errorf("allocationFromBinding = %+v, %v", allocation, err)
	}
}

func TestStartRunControlAndUserLaunch(t *testing.T) {
	f, _ := newStartFixture(t, func(f *runFixture) {
		f.options.RuntimeMode = jail.RuntimeRunControl
		f.options.Command = nil
	})
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err != nil ||
		f.jails.params.RuntimeMode != jail.RuntimeRunControl {
		t.Fatalf("run-control Start error = %v params=%+v", err, f.jails.params)
	}
	f, _ = newStartFixture(t, nil)
	f.store.jails.Jails[0].User = "alice:staff"
	etc := filepath.Join(f.datasets.mountpoint, "etc")
	if err := os.MkdirAll(etc, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "passwd"),
		[]byte("alice:x:1000:1000::/home/alice:/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "group"), []byte("staff:x:1001:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Start(context.Background(), []string{"demo"}, StartOptions{}); err != nil {
		t.Fatalf("user Start error: %v", err)
	}
	params := f.jails.params
	if params.UserID == nil || params.GroupID == nil || *params.UserID != 1000 || *params.GroupID != 1001 {
		t.Errorf("user params = %+v", params)
	}
}
