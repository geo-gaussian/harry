package limits

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

func TestAdapterValidateDelegatesToPureValidation(t *testing.T) {
	fake := runner.NewFake()
	got, err := New(fake).Validate(jail.ResourceConfig{CPUs: "0.50", Memory: "1g"})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if got.CPUs != "0.5" || got.Memory != "1g" {
		t.Fatalf("Validate = %+v", got)
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("Validate made host calls: %+v", fake.Calls())
	}
}

func TestApplyAppliesAndNormalisesAllFields(t *testing.T) {
	fake := runner.NewFake()
	got, err := New(fake).Apply(context.Background(), jail.Jail{Name: "web"}, CanonicalLimits{
		CPUs: "1.5", CPUSetCPUs: "0-1", Memory: "256m", MemorySwap: "512m", PidsLimit: 64,
	})
	if err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	want := AppliedLimits{CPUs: "1.5", CPUSetCPUs: "0-1", Memory: "256m", MemorySwap: "512m", PidsLimit: 64}
	if got != want {
		t.Fatalf("Apply = %+v, want %+v", got, want)
	}
	wantCalls := []runner.Call{
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:pcpu:deny=150"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "0-1"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:memoryuse:deny=268435456"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:swapuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:swapuse:deny=268435456"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:maxproc"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:maxproc:deny=64"}},
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestApplyEmptySpecKeepsPreviousLimits(t *testing.T) {
	fake := runner.NewFake()
	target := jail.Jail{Name: "web", AppliedResources: jail.ResourceConfig{CPUs: "2", PidsLimit: 32}}
	got, err := New(fake).Apply(context.Background(), target, CanonicalLimits{})
	if err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	if got.CPUs != "2" || got.PidsLimit != 32 {
		t.Fatalf("Apply = %+v", got)
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("unexpected calls: %+v", fake.Calls())
	}
}

func TestApplyMemoryUpdateReappliesSwapAllowance(t *testing.T) {
	fake := runner.NewFake()
	target := jail.Jail{Name: "web", AppliedResources: jail.ResourceConfig{Memory: "256m", MemorySwap: "512m"}}
	got, err := New(fake).Apply(context.Background(), target, CanonicalLimits{Memory: "128m"})
	if err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	if got.Memory != "128m" || got.MemorySwap != "512m" {
		t.Fatalf("Apply = %+v", got)
	}
	wantCalls := []runner.Call{
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:memoryuse:deny=134217728"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:swapuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:swapuse:deny=402653184"}},
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestApplyRejectsInvalidInputsBeforeHostCalls(t *testing.T) {
	cases := []struct {
		name   string
		target jail.Jail
		spec   CanonicalLimits
		want   error
	}{
		{name: "empty target", target: jail.Jail{}, want: ErrInvalidJail},
		{name: "unsafe target", target: jail.Jail{Name: "bad name"}, want: ErrInvalidJail},
		{
			name:   "invalid applied state",
			target: jail.Jail{Name: "web", AppliedResources: jail.ResourceConfig{MemorySwap: "1g"}},
			want:   ErrInvalidLimit,
		},
		{
			name:   "invalid requested value",
			target: jail.Jail{Name: "web"},
			spec:   CanonicalLimits{Memory: "0"},
			want:   ErrInvalidLimit,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake()
			_, err := New(fake).Apply(context.Background(), testCase.target, testCase.spec)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if len(fake.Calls()) != 0 {
				t.Fatalf("unexpected calls: %+v", fake.Calls())
			}
		})
	}
}

func TestApplyRollbackRestoresPreviousAndJoinsErrors(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{},
		runner.Response{},
		runner.Response{},
		runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: permission denied")},
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: no matching rules")},
		runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("cpuset: busy")},
		runner.Response{},
		runner.Response{},
	)
	target := jail.Jail{
		Name: "web",
		AppliedResources: jail.ResourceConfig{
			CPUs: "2", CPUSetCPUs: "1-2", Memory: "128m",
		},
	}
	_, err := New(fake).Apply(context.Background(), target, CanonicalLimits{
		CPUs: "1", CPUSetCPUs: "0", Memory: "256m",
	})
	if !errors.Is(err, ErrControlFailed) {
		t.Fatalf("error = %v, want ErrControlFailed", err)
	}
	for _, part := range []string{"applying memory", "restoring cpuset_cpus", "permission denied"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q missing %q", err, part)
		}
	}
	wantCalls := []runner.Call{
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:pcpu:deny=100"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "0"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:memoryuse:deny=268435456"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:memoryuse:deny=134217728"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "1-2"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:pcpu:deny=200"}},
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestApplyRollbackClearsNewLimits(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{},
		runner.Response{},
		runner.Response{},
		runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: permission denied")},
		runner.Response{},
		runner.Response{},
		runner.Response{},
	)
	_, err := New(fake).Apply(context.Background(), jail.Jail{Name: "web"}, CanonicalLimits{
		CPUs: "1", CPUSetCPUs: "0", Memory: "256m",
	})
	if !errors.Is(err, ErrControlFailed) {
		t.Fatalf("error = %v, want ErrControlFailed", err)
	}
	wantCalls := []runner.Call{
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:pcpu:deny=100"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "0"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-a", "jail:web:memoryuse:deny=268435456"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "all"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestApplyRuleFailurePaths(t *testing.T) {
	cases := []struct {
		name      string
		target    jail.Jail
		responses []runner.Response
		part      string
		want      error
	}{
		{
			name:      "remove previous failure",
			target:    jail.Jail{Name: "web"},
			responses: []runner.Response{{ExitCode: 1, Stderr: []byte("rctl: permission denied")}},
			part:      "removing previous cpus rule",
			want:      ErrControlFailed,
		},
		{
			name:   "add and restore failure",
			target: jail.Jail{Name: "web", AppliedResources: jail.ResourceConfig{CPUs: "1"}},
			responses: []runner.Response{
				{}, {ExitCode: 1, Stderr: []byte("rctl: permission denied")},
				{}, {ExitCode: 1, Stderr: []byte("rctl: busy")},
			},
			part: "restoring previous cpus rule",
			want: ErrControlFailed,
		},
		{
			name:   "restore remove failure",
			target: jail.Jail{Name: "web", AppliedResources: jail.ResourceConfig{CPUs: "1"}},
			responses: []runner.Response{
				{}, {ExitCode: 1, Stderr: []byte("rctl: permission denied")},
				{ExitCode: 1, Stderr: []byte("rctl: busy")},
			},
			part: "restoring previous cpus rule",
			want: ErrControlFailed,
		},
		{
			name:   "unsupported control",
			target: jail.Jail{Name: "web"},
			responses: []runner.Response{
				{}, {ExitCode: 1, Stderr: []byte("rctl: resource not supported")},
				{},
			},
			part: "not supported",
			want: ErrUnsupportedControl,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(testCase.responses...)
			_, err := New(fake).Apply(context.Background(), testCase.target, CanonicalLimits{CPUs: "2"})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if !strings.Contains(err.Error(), testCase.part) {
				t.Fatalf("error %q missing %q", err, testCase.part)
			}
		})
	}
}

func TestApplyReportsRunnerExecutionFailure(t *testing.T) {
	boom := errors.New("exec unavailable")
	fake := runner.NewFake(runner.Response{Err: boom})
	_, err := New(fake).Apply(context.Background(), jail.Jail{Name: "web"}, CanonicalLimits{CPUs: "1"})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want wrapped %v", err, boom)
	}
}

func TestClearRemovesConfiguredAndAppliedLimitsAndJoinsFailures(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: no rules matched")},
		runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: permission denied")},
		runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("rctl: busy")},
	)
	target := jail.Jail{
		Name:             "web",
		Resources:        jail.ResourceConfig{CPUs: "1", CPUSetCPUs: "0"},
		AppliedResources: jail.ResourceConfig{Memory: "256m", MemorySwap: "512m", PidsLimit: 64},
	}
	err := New(fake).Clear(context.Background(), target)
	if !errors.Is(err, ErrControlFailed) {
		t.Fatalf("Clear error = %v, want ErrControlFailed", err)
	}
	for _, part := range []string{"clearing memory", "clearing pids_limit", "permission denied"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("Clear error %q missing %q", err, part)
		}
	}
	wantCalls := []runner.Call{
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:pcpu"}},
		{Name: DefaultCPUSetBinary, Args: []string{"-j", "web", "-l", "all"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:memoryuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:swapuse"}},
		{Name: DefaultRCTLBinary, Args: []string{"-r", "jail:web:maxproc"}},
	}
	if calls := fake.Calls(); !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %#v, want %#v", calls, wantCalls)
	}
}

func TestClearHandlesEmptyAndInvalidTargets(t *testing.T) {
	fake := runner.NewFake()
	if err := New(fake).Clear(context.Background(), jail.Jail{Name: "web"}); err != nil {
		t.Fatalf("Clear empty error: %v", err)
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("unexpected calls: %+v", fake.Calls())
	}
	if err := New(fake).Clear(context.Background(), jail.Jail{}); !errors.Is(err, ErrInvalidJail) {
		t.Fatalf("Clear invalid error = %v, want ErrInvalidJail", err)
	}
}

func TestCommandFailureClassification(t *testing.T) {
	cases := []struct {
		name string
		err  []byte
		want error
		text string
	}{
		{name: "empty stderr", want: ErrControlFailed, text: "command failed"},
		{
			name: "unsupported",
			err:  []byte("rctl: operation not supported"),
			want: ErrUnsupportedControl,
			text: "not supported",
		},
		{name: "absent", err: []byte("rctl: no matching rules"), want: errAbsent, text: "no matching"},
		{name: "generic", err: []byte("rctl: permission denied"), want: ErrControlFailed, text: "permission denied"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := commandFailure("rctl", []string{"-a", "rule"}, testCase.err)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if !strings.Contains(err.Error(), testCase.text) || !strings.Contains(err.Error(), "rctl -a rule") {
				t.Fatalf("error %q missing %q or command", err, testCase.text)
			}
			if testCase.name == "absent" && !isAbsent(err) {
				t.Fatalf("isAbsent(%v) = false", err)
			}
			if testCase.name != "absent" && isAbsent(err) {
				t.Fatalf("isAbsent(%v) = true", err)
			}
		})
	}
}
