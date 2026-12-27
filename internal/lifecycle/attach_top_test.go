package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
)

type failingTopWriter struct{}

func (failingTopWriter) Write([]byte) (int, error) { return 0, errors.New("write") }

func TestAttachValidationAndStateChecks(t *testing.T) {
	service, store, jails, _ := newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Attach(context.Background(), " ", AttachOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("blank attach error = %v", err)
	}
	for _, keys := range []string{",", " ctrl-p", "ctrl-\n", strings.Repeat("x", 33), "a,,b"} {
		if err := validateDetachKeys(keys); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("detach keys %q error = %v", keys, err)
		}
	}
	if err := validateDetachKeys(""); err != nil || validateDetachKeys("ctrl-p,ctrl-q") != nil {
		t.Fatal("valid detach keys rejected")
	}
	if err := service.Attach(context.Background(), "demo",
		AttachOptions{DetachKeys: "bad\n"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Attach invalid detach keys error = %v", err)
	}
	boom := errors.New("boom")
	service.reconciler = &opsReconciler{err: boom}
	if err := service.Attach(context.Background(), "demo", AttachOptions{}); !errors.Is(err, boom) {
		t.Fatalf("reconcile error = %v", err)
	}
	service, _, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Attach(context.Background(), "missing", AttachOptions{}); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("missing attach error = %v", err)
	}
	for _, current := range []jail.State{
		jail.StateStopped, jail.StatePaused, jail.StateExited,
		jail.StateError, jail.StatePartial,
	} {
		service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", current))
		if err := service.Attach(context.Background(), "demo", AttachOptions{}); !errors.Is(err, ErrJailNotRunning) {
			t.Errorf("state %s attach error = %v", current, err)
		}
		if jails.execCalls != 0 || len(store.events) != 0 {
			t.Errorf("state %s attached: calls=%d events=%+v", current, jails.execCalls, store.events)
		}
	}
}

func TestAttachRunsAttachedShellAndRecordsEvents(t *testing.T) {
	service, store, jails, _ := newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Attach(context.Background(), "demo",
		AttachOptions{SigProxy: true, DetachKeys: "ctrl-p"}); err != nil {
		t.Fatalf("Attach error: %v", err)
	}
	if !jails.execAttached || strings.Join(jails.execCommand, " ") != "/bin/sh" || len(store.events) != 1 ||
		store.events[0].Action != "jail.attach" || store.events[0].Outcome != state.OutcomeSuccess ||
		store.events[0].Detail["sig_proxy"] != true || store.events[0].Detail["detach_keys"] != true {
		t.Errorf("attach exec=%v %v events=%+v", jails.execCommand, jails.execAttached, store.events)
	}
	service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Attach(context.Background(), "demo", AttachOptions{NoStdin: true, SigProxy: false}); err != nil {
		t.Fatalf("attach no-stdin error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/sh -c exec /bin/sh </dev/null" ||
		store.events[0].Detail["no_stdin"] != true || store.events[0].Detail["sig_proxy"] != false {
		t.Errorf("no-stdin attach command=%v events=%+v", jails.execCommand, store.events)
	}
	boom := errors.New("boom")
	service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	jails.execErr = boom
	if err := service.Attach(context.Background(), "demo", AttachOptions{}); !errors.Is(err, boom) ||
		len(store.events) != 1 || store.events[0].Outcome != state.OutcomeFailure {
		t.Fatalf("attach exec error=%v events=%+v", err, store.events)
	}
	service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	jails.execResult = runner.Result{ExitCode: 4}
	if err := service.Attach(context.Background(), "demo", AttachOptions{}); err == nil ||
		!strings.Contains(err.Error(), "status 4") ||
		len(store.events) != 1 || store.events[0].Outcome != state.OutcomeFailure {
		t.Fatalf("attach exit error=%v events=%+v", err, store.events)
	}
	service, store, _, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	store.lockErrAt, store.lockErr = 1, boom
	if err := service.Attach(context.Background(), "demo", AttachOptions{}); !errors.Is(err, boom) {
		t.Fatalf("attach event error = %v", err)
	}
}

func TestTopArgsValidation(t *testing.T) {
	valid := []struct {
		in   []string
		want string
	}{
		{nil, "-ax"},
		{[]string{"-ax"}, "-ax"},
		{[]string{"-e", "-f"}, "-e -f"},
		{[]string{"-o", "pid,args"}, "-o pid,args"},
		{[]string{"-" + "o" + "pid,args"}, "-" + "o" + "pid,args"},
		{[]string{"-p", "123"}, "-p 123"},
	}
	for _, testCase := range valid {
		got, err := validateTopArgs(testCase.in)
		if err != nil || strings.Join(got, " ") != testCase.want {
			t.Errorf("validateTopArgs(%v) = %v, %v; want %q", testCase.in, got, err, testCase.want)
		}
	}
	invalid := [][]string{
		{""}, {strings.Repeat("x", 65)}, {"-o\n"}, {"--format", "json"}, {"json"},
		{"-"}, {"-Q"}, {"-o"}, {"-o", "-x"}, {"-" + "o" + "bad!"}, {"-o", "a b"},
	}
	for _, args := range invalid {
		if _, err := validateTopArgs(args); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("validateTopArgs(%v) error = %v", args, err)
		}
	}
}

func TestTopRunsInsideRunningJail(t *testing.T) {
	service, store, jails, _ := newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Top(context.Background(), " ", nil, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("blank top error = %v", err)
	}
	if err := service.Top(context.Background(), "demo", []string{"--bad"}, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("top invalid args error = %v", err)
	}
	boom := errors.New("boom")
	service.reconciler = &opsReconciler{err: boom}
	if err := service.Top(context.Background(), "demo", nil, nil); !errors.Is(err, boom) {
		t.Fatalf("reconcile error = %v", err)
	}
	service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	if err := service.Top(context.Background(), "missing", nil, nil); !errors.Is(err, ErrJailNotFound) {
		t.Fatalf("missing top error = %v", err)
	}
	for _, current := range []jail.State{jail.StateStopped, jail.StatePaused, jail.StateExited} {
		service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", current))
		if err := service.Top(context.Background(), "demo", nil, nil); !errors.Is(err, ErrJailNotRunning) {
			t.Errorf("state %s top error = %v", current, err)
		}
		if jails.execCalls != 0 {
			t.Errorf("state %s ran ps", current)
		}
	}
	service, store, jails, _ = newOpsService(opsRecord("a1b2c3d4e5", "demo", jail.StateRunning))
	jails.execResult = runner.Result{Stdout: []byte("PID COMMAND\n1 sleep\n")}
	var out bytes.Buffer
	if err := service.Top(context.Background(), "demo", nil, &out); err != nil {
		t.Fatalf("Top error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/ps -ax" || jails.execAttached ||
		out.String() != "PID COMMAND\n1 sleep\n" ||
		len(store.events) != 1 || store.events[0].Action != "jail.top" ||
		store.events[0].Detail["args"] != "-ax" {
		t.Errorf("top exec=%v attached=%v out=%q events=%+v",
			jails.execCommand, jails.execAttached, out.String(), store.events)
	}
	if err := service.Top(context.Background(), "demo", []string{"-o", "pid,args"}, nil); err != nil {
		t.Fatalf("Top nil writer error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/ps -o pid,args" {
		t.Errorf("custom top command = %v", jails.execCommand)
	}
	jails.execErr = boom
	if err := service.Top(context.Background(), "demo", nil, &out); !errors.Is(err, boom) ||
		store.events[len(store.events)-1].Outcome != state.OutcomeFailure {
		t.Fatalf("top exec error=%v events=%+v", err, store.events)
	}
	jails.execErr = nil
	jails.execResult = runner.Result{ExitCode: 3, Stderr: []byte("ps failed\n")}
	if err := service.Top(context.Background(), "demo", nil, &out); err == nil ||
		!strings.Contains(err.Error(), "ps failed") {
		t.Fatalf("top stderr error = %v", err)
	}
	jails.execResult = runner.Result{ExitCode: 2}
	if err := service.Top(context.Background(), "demo", nil, &out); err == nil ||
		!strings.Contains(err.Error(), "exit status 2") {
		t.Fatalf("top exit error = %v", err)
	}
	jails.execResult = runner.Result{Stdout: []byte("x")}
	if err := service.Top(context.Background(), "demo", nil, failingTopWriter{}); err == nil ||
		!strings.Contains(err.Error(), "writing output") {
		t.Fatalf("top write error = %v", err)
	}
	store.lockErrAt, store.lockErr = store.lockCalls+1, boom
	if err := service.Top(context.Background(), "demo", nil, &out); !errors.Is(err, boom) {
		t.Fatalf("top event error = %v", err)
	}
}
