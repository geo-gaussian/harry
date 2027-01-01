// cspell:ignore addm deletem hvabcdef

package network

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
)

const (
	testBridge        = "harry01234567"
	testBridgeGateway = "10.50.0.1/24"
	testEpairHost     = "hvabcdef01a"
	testEpairJail     = "hvabcdef01b"
)

func requireVNetError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func callArgs(fake *runner.FakeRunner) []string {
	calls := fake.Calls()
	args := make([]string, len(calls))
	for index, call := range calls {
		args[index] = strings.Join(append([]string{call.Name}, call.Args...), " ")
	}
	return args
}

func TestEnsureBridgeCreatesConfiguresAndRollsBack(t *testing.T) {
	ctx := context.Background()
	missing := runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface harry01234567 does not exist\n")}
	fake := runner.NewFake(missing, runner.Response{Stdout: []byte("bridge0\n")}, runner.Response{},
		runner.Response{}, runner.Response{})
	adapter := NewVNet(fake)
	report, err := adapter.EnsureBridge(ctx, testBridge, testBridgeGateway, false)
	requireNoError(t, err)
	if len(report.Changes) != 3 {
		t.Fatalf("changes = %v", report.Changes)
	}
	want := []string{
		"/sbin/ifconfig harry01234567",
		"/sbin/ifconfig bridge create",
		"/sbin/ifconfig bridge0 name harry01234567",
		"/sbin/ifconfig harry01234567 inet 10.50.0.1/24",
		"/sbin/ifconfig harry01234567 up",
	}
	if got := callArgs(fake); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", got, want)
	}

	fake = runner.NewFake(missing, runner.Response{Stdout: []byte(testBridge + "\n")},
		runner.Response{}, runner.Response{})
	report, err = NewVNet(fake).EnsureBridge(ctx, testBridge, testBridgeGateway, false)
	requireNoError(t, err)
	if len(callArgs(fake)) != 4 {
		t.Fatalf("same-name clone calls = %v", callArgs(fake))
	}
}

func TestEnsureBridgeExistingStatesAndDryRun(t *testing.T) {
	ctx := context.Background()
	upWithAddress := runner.Response{Stdout: []byte(
		testBridge + ": flags=8843<UP,BROADCAST,RUNNING> mtu 1500\n\tinet 10.50.0.1 netmask 0xffffff00\n",
	)}
	adapter, fake := func() (*VNetAdapter, *runner.FakeRunner) {
		f := runner.NewFake(upWithAddress)
		return NewVNet(f), f
	}()
	report, err := adapter.EnsureBridge(ctx, testBridge, testBridgeGateway, false)
	requireNoError(t, err)
	if len(report.Changes) != 0 || len(fake.Calls()) != 1 {
		t.Fatalf("unchanged report=%v calls=%v", report.Changes, callArgs(fake))
	}
	downMissing := runner.Response{Stdout: []byte(testBridge + ": flags=8842<BROADCAST,RUNNING>\n")}
	fake = runner.NewFake(downMissing, runner.Response{}, runner.Response{})
	report, err = NewVNet(fake).EnsureBridge(ctx, testBridge, testBridgeGateway, false)
	requireNoError(t, err)
	if strings.Join(report.Changes, "|") !=
		"add 10.50.0.1/24 to harry01234567|bring up harry01234567" {
		t.Fatalf("changes = %v", report.Changes)
	}
	if got := callArgs(fake); got[1] != "/sbin/ifconfig harry01234567 inet 10.50.0.1/24 alias" ||
		got[2] != "/sbin/ifconfig harry01234567 up" {
		t.Fatalf("apply calls = %v", got)
	}
	missing := runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface does not exist\n")}
	fake = runner.NewFake(missing)
	report, err = NewVNet(fake).EnsureBridge(ctx, testBridge, testBridgeGateway, true)
	requireNoError(t, err)
	if len(report.Changes) != 3 || len(fake.Calls()) != 1 {
		t.Fatalf("dry run report=%v calls=%v", report.Changes, callArgs(fake))
	}
}

func TestEnsureBridgeValidationAndFailures(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"", "bad name", strings.Repeat("a", 16)} {
		_, err := NewVNet(runner.NewFake()).EnsureBridge(ctx, name, testBridgeGateway, false)
		requireVNetError(t, err, ErrInvalidInterface)
	}
	for _, gateway := range []string{"bad", "fd00::/64", "10.50.0.1/31", "10.50.0.0/24", "10.50.0.255/24"} {
		_, err := NewVNet(runner.NewFake()).EnsureBridge(ctx, testBridge, gateway, false)
		requireVNetError(t, err, ErrInvalidGateway)
	}
	missing := runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface does not exist\n")}
	upMissingAddress := runner.Response{Stdout: []byte(testBridge + ": flags=8843<UP,BROADCAST>\n")}
	boom := errors.New("boom")
	cases := []struct {
		name      string
		responses []runner.Response
	}{
		{"query runner", []runner.Response{{Err: boom}}},
		{"query exit", []runner.Response{{ExitCode: 1, Stderr: []byte("permission denied")}}},
		{"create runner", []runner.Response{missing, {Err: boom}}},
		{"create exit", []runner.Response{missing, {ExitCode: 1, Stderr: []byte("busy")}}},
		{"create invalid name", []runner.Response{missing, {Stdout: []byte("bad name\n")}}},
		{"existing alias fail", []runner.Response{upMissingAddress, {Err: boom}}},
		{"rename fail", []runner.Response{missing, {Stdout: []byte("bridge0\n")},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
		{"address fail", []runner.Response{missing, {Stdout: []byte("bridge0\n")}, {},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
		{"up fail", []runner.Response{missing, {Stdout: []byte("bridge0\n")}, {}, {},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := NewVNet(runner.NewFake(testCase.responses...)).
				EnsureBridge(ctx, testBridge, testBridgeGateway, false)
			if err == nil {
				t.Fatal("EnsureBridge returned no error")
			}
		})
	}
}

func TestDeleteBridge(t *testing.T) {
	ctx := context.Background()
	requireNoError(t, NewVNet(runner.NewFake(runner.Response{})).DeleteBridge(ctx, testBridge))
	requireNoError(t, NewVNet(runner.NewFake(runner.Response{
		ExitCode: 1, Stderr: []byte("ifconfig: interface does not exist\n"),
	})).DeleteBridge(ctx, testBridge))
	requireVNetError(t, NewVNet(runner.NewFake()).DeleteBridge(ctx, "bad name"), ErrInvalidInterface)
	boom := errors.New("boom")
	if err := NewVNet(runner.NewFake(runner.Response{Err: boom})).DeleteBridge(ctx, testBridge); err == nil {
		t.Fatal("runner error accepted")
	}
	if err := NewVNet(runner.NewFake(runner.Response{
		ExitCode: 1, Stderr: []byte("busy"),
	})).DeleteBridge(ctx, testBridge); err == nil {
		t.Fatal("exit error accepted")
	}
}

func TestAttachEpairSuccessAndValidation(t *testing.T) {
	ctx := context.Background()
	responses := []runner.Response{
		{Stdout: []byte("epair0a\n")}, {}, {}, {}, {},
	}
	fake := runner.NewFake(responses...)
	requireNoError(t, NewVNet(fake).AttachEpair(ctx, testBridge, testEpairHost, testEpairJail))
	want := []string{
		"/sbin/ifconfig epair create",
		"/sbin/ifconfig epair0a name hvabcdef01a",
		"/sbin/ifconfig epair0b name hvabcdef01b",
		"/sbin/ifconfig hvabcdef01a up",
		"/sbin/ifconfig harry01234567 addm hvabcdef01a",
	}
	if got := callArgs(fake); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	fake = runner.NewFake(runner.Response{Stdout: []byte(testEpairHost + "\n")}, runner.Response{}, runner.Response{})
	requireNoError(t, NewVNet(fake).AttachEpair(ctx, testBridge, testEpairHost, testEpairJail))
	if len(callArgs(fake)) != 3 {
		t.Fatalf("same-name calls = %v", callArgs(fake))
	}
	requireVNetError(t, NewVNet(runner.NewFake()).AttachEpair(ctx, "bad name", testEpairHost, testEpairJail),
		ErrInvalidInterface)
	requireVNetError(t, NewVNet(runner.NewFake()).AttachEpair(ctx, testBridge, testBridge, testEpairJail),
		ErrInvalidInterface)
}

func TestAttachEpairFailuresRollBack(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	cases := []struct {
		name      string
		responses []runner.Response
	}{
		{"create runner", []runner.Response{{Err: boom}}},
		{"create exit", []runner.Response{{ExitCode: 1, Stderr: []byte("busy")}}},
		{"clone name", []runner.Response{{Stdout: []byte("bad name\n")}}},
		{"rename runner", []runner.Response{{Stdout: []byte("epair0a\n")}, {Err: boom}}},
		{"rename host", []runner.Response{{Stdout: []byte("epair0a\n")},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
		{"rename jail", []runner.Response{{Stdout: []byte("epair0a\n")}, {},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
		{"up", []runner.Response{{Stdout: []byte("epair0a\n")}, {}, {},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
		{"addm", []runner.Response{{Stdout: []byte("epair0a\n")}, {}, {}, {},
			{ExitCode: 1, Stderr: []byte("bad")}, {}}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := NewVNet(runner.NewFake(testCase.responses...)).
				AttachEpair(ctx, testBridge, testEpairHost, testEpairJail)
			if err == nil {
				t.Fatal("AttachEpair returned no error")
			}
		})
	}
}

func TestMoveEpairToJail(t *testing.T) {
	ctx := context.Background()
	fake := runner.NewFake(runner.Response{})
	requireNoError(t, NewVNet(fake).MoveEpairToJail(ctx, testEpairJail, "demo"))
	if got := callArgs(fake); strings.Join(got, "|") != "/sbin/ifconfig "+testEpairJail+" vnet demo" {
		t.Fatalf("calls = %v", got)
	}
	boom := errors.New("boom")
	if err := NewVNet(runner.NewFake(runner.Response{Err: boom})).
		MoveEpairToJail(ctx, testEpairJail, "demo"); err == nil {
		t.Fatal("runner error accepted")
	}
	if err := NewVNet(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("bad")})).
		MoveEpairToJail(ctx, testEpairJail, "demo"); err == nil {
		t.Fatal("exit error accepted")
	}
	for _, testCase := range []struct{ ifName, jailName string }{
		{"bad name", "demo"},
		{testEpairJail, ""},
		{testEpairJail, "bad name"},
		{testEpairJail, strings.Repeat("a", 129)},
	} {
		if err := NewVNet(runner.NewFake()).MoveEpairToJail(
			ctx, testCase.ifName, testCase.jailName,
		); err == nil {
			t.Fatalf("MoveEpairToJail(%q, %q) returned no error", testCase.ifName, testCase.jailName)
		}
	}
}

func TestDetachEpair(t *testing.T) {
	ctx := context.Background()
	fake := runner.NewFake(runner.Response{}, runner.Response{})
	requireNoError(t, NewVNet(fake).DetachEpair(ctx, testBridge, testEpairHost))
	want := []string{
		"/sbin/ifconfig harry01234567 deletem hvabcdef01a",
		"/sbin/ifconfig hvabcdef01a destroy",
	}
	if got := callArgs(fake); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v", got)
	}
	for _, stderr := range []string{"interface does not exist", "not a member", "not found", "no such"} {
		fake = runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte(stderr)}, runner.Response{})
		requireNoError(t, NewVNet(fake).DetachEpair(ctx, testBridge, testEpairHost))
	}
	requireNoError(t, NewVNet(runner.NewFake(runner.Response{},
		runner.Response{ExitCode: 1, Stderr: []byte("interface does not exist")})).
		DetachEpair(ctx, testBridge, testEpairHost))
	boom := errors.New("boom")
	for _, responses := range [][]runner.Response{
		{{Err: boom}, {}},
		{{ExitCode: 1, Stderr: []byte("permission denied")}, {}},
		{{}, {Err: boom}},
		{{}, {ExitCode: 1, Stderr: []byte("busy")}},
	} {
		if err := NewVNet(runner.NewFake(responses...)).
			DetachEpair(ctx, testBridge, testEpairHost); err == nil {
			t.Fatal("DetachEpair returned no error")
		}
	}
	requireVNetError(t, NewVNet(runner.NewFake()).DetachEpair(ctx, "bad name", testEpairHost), ErrInvalidInterface)
}

func TestVNetHelpers(t *testing.T) {
	if interfaceIsUp("lo1: no flags") {
		t.Fatal("missing flags reported up")
	}
	if interfaceIsUp("lo1: flags=123") || interfaceIsUp("lo1: flags=<UP") ||
		interfaceIsUp("lo1: flags=<BROADCAST>") {
		t.Fatal("malformed flags reported up")
	}
	if !interfaceIsUp("lo1: flags=8843<UP,BROADCAST>") {
		t.Fatal("valid UP flags not detected")
	}
	for _, output := range []string{"", "a", "epair0b\n", "bad name\n"} {
		if _, _, err := epairCloneNames(output); err == nil {
			t.Fatalf("epairCloneNames(%q) returned no error", output)
		}
	}
	host, jail, err := epairCloneNames(" epair0a\n")
	if err != nil || host != "epair0a" || jail != "epair0b" {
		t.Fatalf("epairCloneNames = %q, %q, %v", host, jail, err)
	}
	if err := ifconfigError("x", runner.Result{Stderr: []byte("bad\n")}); !strings.Contains(err.Error(), "bad") {
		t.Fatalf("ifconfigError = %v", err)
	}
	if got := broadcastAddr(netip.MustParsePrefix("10.50.0.0/24")); got.String() != "10.50.0.255" {
		t.Fatalf("broadcastAddr = %v", got)
	}
}
