package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubCreateService struct {
	record  jail.Jail
	err     error
	ref     string
	options lifecycle.RunOptions
	calls   int
}

func (s *stubCreateService) Create(_ context.Context, ref string, options lifecycle.RunOptions) (jail.Jail, error) {
	s.calls++
	s.ref = ref
	s.options = options
	return s.record, s.err
}

type stubStartService struct {
	records []jail.Jail
	err     error
	refs    []string
	options lifecycle.StartOptions
	calls   int
}

func (s *stubStartService) Start(_ context.Context, refs []string, options lifecycle.StartOptions) ([]jail.Jail, error) {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.options = options
	return s.records, s.err
}

type stubRestartService struct {
	records []jail.Jail
	err     error
	refs    []string
	options lifecycle.RestartOptions
	calls   int
}

func (s *stubRestartService) Restart(_ context.Context, refs []string, options lifecycle.RestartOptions) ([]jail.Jail, error) {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.options = options
	return s.records, s.err
}

func resetLifecycleCommands() {
	for _, command := range []*cobra.Command{
		jailCreateCommand, createCommand, jailStartCommand, startCommand,
		jailRestartCommand, restartCommand,
	} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
		command.SetErr(nil)
	}
}

func resetLifecycle(t *testing.T) {
	t.Helper()
	oldCreate, oldStart, oldRestart := createFactory, startFactory, restartFactory
	oldReconcile := reconcileFactory
	oldDevfs := devfsRulesetFactory
	t.Cleanup(func() {
		createFactory, startFactory, restartFactory = oldCreate, oldStart, oldRestart
		reconcileFactory = oldReconcile
		devfsRulesetFactory = oldDevfs
		resetLifecycleCommands()
	})
	resetLifecycleCommands()
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }
	createFactory = func() (createService, lifecycle.RunOptions, error) {
		return &stubCreateService{}, lifecycle.RunOptions{DatasetRoot: "zroot/azkaban"}, nil
	}
	startFactory = func() (startService, lifecycle.StartOptions, error) {
		return &stubStartService{}, lifecycle.StartOptions{}, nil
	}
	restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
		return &stubRestartService{}, lifecycle.RestartOptions{Timeout: 10 * time.Second}, nil
	}
}

func TestCreatePassesOptionsAndPrintsIdentity(t *testing.T) {
	resetLifecycle(t)
	service := &stubCreateService{record: jail.Jail{ID: "a1b2c3d4e5", Name: "demo"}}
	createFactory = func() (createService, lifecycle.RunOptions, error) {
		return service, lifecycle.RunOptions{DatasetRoot: "zroot/azkaban"}, nil
	}
	for flag, value := range map[string]string{
		"name": "demo", "hostname": "demo.example", "ip": "10.0.0.9", "publish": "8080:80",
	} {
		if err := createCommand.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	out := &bytes.Buffer{}
	createCommand.SetOut(out)
	if err := runCreate(createCommand, []string{"freebsd:14.5-RELEASE", "/bin/sh", "-c", "true"}); err != nil {
		t.Fatalf("runCreate error: %v", err)
	}
	if out.String() != "a1b2c3d4e5 demo\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if service.calls != 1 || service.ref != "freebsd:14.5-RELEASE" ||
		service.options.Name != "demo" || service.options.Hostname != "demo.example" ||
		service.options.IP != "10.0.0.9" || strings.Join(service.options.Publish, ",") != "8080:80" ||
		strings.Join(service.options.Command, " ") != "/bin/sh -c true" ||
		service.options.Attach || service.options.RuntimeMode != jail.RuntimeEntryPoint {
		t.Errorf("service call = %+v ref=%q", service.options, service.ref)
	}
}

func TestCreateValidationsAndErrors(t *testing.T) {
	resetLifecycle(t)
	if err := runCreate(jailCreateCommand, nil); err == nil {
		t.Fatal("runCreate accepted no image")
	}
	if err := jailCreateCommand.Flags().Set("runtime", "bad"); err != nil {
		t.Fatal(err)
	}
	if err := runCreate(jailCreateCommand, []string{"image"}); !errors.Is(err, lifecycle.ErrInvalidOptions) {
		t.Fatalf("runtime error = %v, want ErrInvalidOptions", err)
	}
	resetLifecycle(t)
	if err := jailCreateCommand.Flags().Set("detach", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runCreate(jailCreateCommand, []string{"image"}); err == nil || !strings.Contains(err.Error(), "detach") {
		t.Fatalf("unsupported flag error = %v", err)
	}

	boom := errors.New("boom")
	resetLifecycle(t)
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	if err := runCreate(jailCreateCommand, []string{"image"}); !errors.Is(err, boom) {
		t.Fatalf("reconcile factory error = %v", err)
	}
	resetLifecycle(t)
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{err: boom}, nil }
	if err := runCreate(jailCreateCommand, []string{"image"}); !errors.Is(err, boom) {
		t.Fatalf("reconcile error = %v", err)
	}
	resetLifecycle(t)
	createFactory = func() (createService, lifecycle.RunOptions, error) { return nil, lifecycle.RunOptions{}, boom }
	if err := runCreate(jailCreateCommand, []string{"image"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetLifecycle(t)
	createFactory = func() (createService, lifecycle.RunOptions, error) {
		return &stubCreateService{err: boom}, lifecycle.RunOptions{}, nil
	}
	if err := runCreate(jailCreateCommand, []string{"image"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
}

func TestStartPassesOptionsAndPrintsStates(t *testing.T) {
	resetLifecycle(t)
	service := &stubStartService{records: []jail.Jail{
		{Name: "one", State: jail.StateRunning}, {Name: "two", State: jail.StateStopped},
	}}
	startFactory = func() (startService, lifecycle.StartOptions, error) {
		return service, lifecycle.StartOptions{}, nil
	}
	for flag, value := range map[string]string{"attach": "true", "interactive": "true", "detach-keys": "ctrl-p"} {
		if err := jailStartCommand.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	out := &bytes.Buffer{}
	jailStartCommand.SetOut(out)
	if err := runStart(jailStartCommand, []string{"one"}); err != nil {
		t.Fatalf("runStart error: %v", err)
	}
	if out.String() != "one running\ntwo stopped\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if service.calls != 1 || strings.Join(service.refs, ",") != "one" ||
		!service.options.Attach || !service.options.Interactive || service.options.DetachKeys != "ctrl-p" {
		t.Errorf("start call = refs=%v options=%+v", service.refs, service.options)
	}

	resetLifecycle(t)
	service = &stubStartService{records: []jail.Jail{{Name: "one", State: jail.StateRunning}}}
	startFactory = func() (startService, lifecycle.StartOptions, error) {
		return service, lifecycle.StartOptions{}, nil
	}
	if err := runStart(jailStartCommand, []string{"one", "two"}); err != nil {
		t.Fatalf("multi start error: %v", err)
	}
	if strings.Join(service.refs, ",") != "one,two" {
		t.Errorf("refs = %v", service.refs)
	}
}

func TestStartValidationsAndErrors(t *testing.T) {
	resetLifecycle(t)
	if err := runStart(jailStartCommand, nil); err == nil {
		t.Fatal("runStart accepted no jail")
	}
	if err := jailStartCommand.Flags().Set("interactive", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runStart(jailStartCommand, []string{"demo"}); err == nil || !strings.Contains(err.Error(), "requires --attach") {
		t.Fatalf("interactive error = %v", err)
	}
	resetLifecycle(t)
	if err := jailStartCommand.Flags().Set("detach-keys", "ctrl-p"); err != nil {
		t.Fatal(err)
	}
	if err := runStart(jailStartCommand, []string{"demo"}); err == nil || !strings.Contains(err.Error(), "requires --attach") {
		t.Fatalf("detach-keys error = %v", err)
	}
	resetLifecycle(t)
	if err := jailStartCommand.Flags().Set("attach", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runStart(jailStartCommand, []string{"one", "two"}); err == nil || !strings.Contains(err.Error(), "one jail") {
		t.Fatalf("multi attach error = %v", err)
	}
	resetLifecycle(t)
	boom := errors.New("boom")
	startFactory = func() (startService, lifecycle.StartOptions, error) { return nil, lifecycle.StartOptions{}, boom }
	if err := runStart(jailStartCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetLifecycle(t)
	service := &stubStartService{records: []jail.Jail{{Name: "demo", State: jail.StateRunning}}, err: boom}
	startFactory = func() (startService, lifecycle.StartOptions, error) {
		return service, lifecycle.StartOptions{}, nil
	}
	out := &bytes.Buffer{}
	jailStartCommand.SetOut(out)
	if err := runStart(jailStartCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v, want boom", err)
	}
	if out.String() != "demo running\n" {
		t.Errorf("partial output = %q", out.String())
	}
}

func TestRestartPassesOverridesAndPrintsStates(t *testing.T) {
	resetLifecycle(t)
	service := &stubRestartService{records: []jail.Jail{{Name: "demo", State: jail.StateRunning}}}
	restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
		return service, lifecycle.RestartOptions{Timeout: 10 * time.Second}, nil
	}
	if err := jailRestartCommand.Flags().Set("signal", "SIGINT"); err != nil {
		t.Fatal(err)
	}
	if err := jailRestartCommand.Flags().Set("time", "5"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	jailRestartCommand.SetOut(out)
	if err := runRestart(jailRestartCommand, []string{"demo"}); err != nil {
		t.Fatalf("runRestart error: %v", err)
	}
	if out.String() != "demo running\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if service.calls != 1 || strings.Join(service.refs, ",") != "demo" ||
		service.options.Signal != "SIGINT" || service.options.Timeout != 5*time.Second {
		t.Errorf("restart call = refs=%v options=%+v", service.refs, service.options)
	}

	resetLifecycle(t)
	service = &stubRestartService{}
	restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
		return service, lifecycle.RestartOptions{Timeout: 10 * time.Second}, nil
	}
	if err := runRestart(jailRestartCommand, []string{"demo"}); err != nil {
		t.Fatalf("default restart error: %v", err)
	}
	if service.options.Signal != "" || service.options.Timeout != 10*time.Second {
		t.Errorf("default options = %+v", service.options)
	}
}

func TestRestartValidationsAndErrors(t *testing.T) {
	resetLifecycle(t)
	if err := runRestart(jailRestartCommand, nil); err == nil {
		t.Fatal("runRestart accepted no jail")
	}
	if err := jailRestartCommand.Flags().Set("signal", ""); err != nil {
		t.Fatal(err)
	}
	if err := runRestart(jailRestartCommand, []string{"demo"}); err == nil || !strings.Contains(err.Error(), "signal") {
		t.Fatalf("empty signal error = %v", err)
	}
	resetLifecycle(t)
	if err := jailRestartCommand.Flags().Set("time", "0"); err != nil {
		t.Fatal(err)
	}
	if err := runRestart(jailRestartCommand, []string{"demo"}); err == nil || !strings.Contains(err.Error(), "positive") {
		t.Fatalf("zero time error = %v", err)
	}
	resetLifecycle(t)
	boom := errors.New("boom")
	restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
		return nil, lifecycle.RestartOptions{}, boom
	}
	if err := runRestart(jailRestartCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetLifecycle(t)
	service := &stubRestartService{records: []jail.Jail{{Name: "demo", State: jail.StateRunning}}, err: boom}
	restartFactory = func() (restartService, lifecycle.RestartOptions, error) {
		return service, lifecycle.RestartOptions{}, nil
	}
	out := &bytes.Buffer{}
	jailRestartCommand.SetOut(out)
	if err := runRestart(jailRestartCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v, want boom", err)
	}
	if out.String() != "demo running\n" {
		t.Errorf("partial output = %q", out.String())
	}
}

func TestLifecycleFactories(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldDevfs := devfsRulesetFactory
	oldReconcile := reconcileFactory
	t.Cleanup(func() { devfsRulesetFactory = oldDevfs; reconcileFactory = oldReconcile })
	devfsRulesetFactory = func() (string, error) { return "10", nil }
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }

	create, options, err := createFactory()
	if err != nil || create == nil || options.DatasetRoot != "zroot/azkaban" || options.DevfsRuleset != "10" {
		t.Fatalf("createFactory = %v, %+v, %v", create, options, err)
	}
	start, startOptions, err := startFactory()
	if err != nil || start == nil || startOptions.Attach {
		t.Fatalf("startFactory = %v, %+v, %v", start, startOptions, err)
	}
	restart, restartOptions, err := restartFactory()
	if err != nil || restart == nil || restartOptions.Timeout != 10*time.Second {
		t.Fatalf("restartFactory = %v, %+v, %v", restart, restartOptions, err)
	}

	boom := errors.New("boom")
	devfsRulesetFactory = func() (string, error) { return "", boom }
	if _, _, err := createFactory(); !errors.Is(err, boom) {
		t.Fatalf("createFactory error = %v", err)
	}
	devfsRulesetFactory = func() (string, error) { return "10", nil }
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	if _, _, err := startFactory(); !errors.Is(err, boom) {
		t.Fatalf("startFactory error = %v", err)
	}
	if _, _, err := restartFactory(); !errors.Is(err, boom) {
		t.Fatalf("restartFactory error = %v", err)
	}
	viper.Set("zfs.enabled", "invalid")
	if _, _, err := restartFactory(); err == nil {
		t.Fatal("restartFactory accepted invalid configuration")
	}
	viper.Reset()
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }
	devfsRulesetFactory = func() (string, error) { return "10", nil }
}
