package network

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

const (
	testInterface = "lo1"
	testCIDR      = "10.0.0.0/24"
	testHostCIDR  = "10.0.0.1/24"
)

func netifBlock(ifName, hostCIDR string) string {
	return "# BEGIN harry-potter\n" +
		`cloned_interfaces="` + ifName + `"` + "\n" +
		`ifconfig_` + ifName + `_alias0="inet ` + hostCIDR + `"` + "\n" +
		"# END harry-potter\n"
}

func newTestLoopback(t *testing.T, fake *runner.FakeRunner) (*LoopbackAdapter, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "netif")
	adapter := NewLoopback(fake)
	adapter.netifPath = path
	return adapter, path
}

func TestUpdateNetifCreatesTheBlock(t *testing.T) {
	updated, changed, err := UpdateNetif("", testInterface, testCIDR)
	if err != nil {
		t.Fatalf("UpdateNetif error: %v", err)
	}
	if !changed {
		t.Error("UpdateNetif reported changed = false")
	}
	if want := netifBlock(testInterface, testHostCIDR); updated != want {
		t.Errorf("UpdateNetif =\n%s\nwant\n%s", updated, want)
	}
}

func TestUpdateNetifIsIdempotent(t *testing.T) {
	block := netifBlock(testInterface, testHostCIDR)

	updated, changed, err := UpdateNetif(block, testInterface, testCIDR)
	if err != nil {
		t.Fatalf("UpdateNetif error: %v", err)
	}
	if changed {
		t.Error("UpdateNetif reported a change for an existing block")
	}
	if updated != block {
		t.Errorf("UpdateNetif changed the contents to %q", updated)
	}
}

func TestUpdateNetifPreservesOtherLines(t *testing.T) {
	updated, changed, err := UpdateNetif("hostname=\"hp\"\n", testInterface, testCIDR)
	if err != nil {
		t.Fatalf("UpdateNetif error: %v", err)
	}
	if !changed {
		t.Error("UpdateNetif reported changed = false")
	}
	if !strings.HasPrefix(updated, "hostname=\"hp\"\n\n") {
		t.Errorf("UpdateNetif did not preserve the operator line:\n%s", updated)
	}
}

func TestUpdateNetifReplacesTheBlock(t *testing.T) {
	contents := netifBlock(testInterface, "10.0.0.1/24")

	updated, changed, err := UpdateNetif(contents, testInterface, "10.9.0.0/24")
	if err != nil {
		t.Fatalf("UpdateNetif error: %v", err)
	}
	if !changed {
		t.Error("UpdateNetif reported changed = false")
	}
	if !strings.Contains(updated, "inet 10.9.0.1/24") {
		t.Errorf("UpdateNetif did not replace the address:\n%s", updated)
	}
	if strings.Count(updated, "# BEGIN harry-potter") != 1 {
		t.Errorf("UpdateNetif duplicated the block:\n%s", updated)
	}
}

func TestUpdateNetifKeepsAnExternalClonedInterfacesThatIncludesTheInterface(t *testing.T) {
	updated, changed, err := UpdateNetif("cloned_interfaces=\"em0 lo1\"\n", testInterface, testCIDR)
	if err != nil {
		t.Fatalf("UpdateNetif error: %v", err)
	}
	if !changed {
		t.Error("UpdateNetif reported changed = false")
	}
	if strings.Count(updated, "cloned_interfaces") != 1 {
		t.Errorf("UpdateNetif duplicated cloned_interfaces:\n%s", updated)
	}
	if !strings.Contains(updated, `ifconfig_lo1_alias0="inet 10.0.0.1/24"`) {
		t.Errorf("UpdateNetif omitted the alias:\n%s", updated)
	}
}

func TestUpdateNetifRefusesAConflictingClonedInterfaces(t *testing.T) {
	_, _, err := UpdateNetif("cloned_interfaces=\"em0\"\n", testInterface, testCIDR)
	if !errors.Is(err, ErrNetifConflict) {
		t.Fatalf("UpdateNetif error = %v, want ErrNetifConflict", err)
	}
	if !strings.Contains(err.Error(), `cloned_interfaces="em0 lo1"`) {
		t.Errorf("error %q does not name the replacement line", err)
	}
}

func TestUpdateNetifRefusesDuplicateClonedInterfaces(t *testing.T) {
	contents := "cloned_interfaces=\"em0\"\ncloned_interfaces=\"lo1\"\n"

	if _, _, err := UpdateNetif(contents, testInterface, testCIDR); !errors.Is(err, ErrNetifConflict) {
		t.Fatalf("UpdateNetif error = %v, want ErrNetifConflict", err)
	}
}

func TestUpdateNetifRefusesAnIncompleteBlock(t *testing.T) {
	cases := []string{
		"# BEGIN harry-potter\n",
		"# END harry-potter\n# BEGIN harry-potter\n",
	}
	for _, contents := range cases {
		if _, _, err := UpdateNetif(contents, testInterface, testCIDR); !errors.Is(err, ErrNetifConflict) {
			t.Errorf("UpdateNetif(%q) error = %v, want ErrNetifConflict", contents, err)
		}
	}
}

func TestUpdateNetifValidatesItsInputs(t *testing.T) {
	if _, _, err := UpdateNetif("", "bad interface", testCIDR); !errors.Is(err, ErrInvalidInterface) {
		t.Errorf("invalid interface error = %v", err)
	}
	if _, _, err := UpdateNetif("", "", testCIDR); !errors.Is(err, ErrInvalidInterface) {
		t.Errorf("empty interface error = %v", err)
	}
	for _, cidr := range []string{"nope", "fd00::/64", "10.0.0.0/31"} {
		if _, _, err := UpdateNetif("", testInterface, cidr); !errors.Is(err, ErrInvalidBlock) {
			t.Errorf("UpdateNetif(%q) error = %v, want ErrInvalidBlock", cidr, err)
		}
	}
}

func TestCheckOverlapAcceptsAFreeBlock(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "netstat-routes.txt")})

	if err := NewLoopback(fake).CheckOverlap(context.Background(), testInterface, "10.9.0.0/24"); err != nil {
		t.Fatalf("CheckOverlap error: %v", err)
	}
}

func TestCheckOverlapIgnoresRoutesOnTheManagedInterface(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "netstat-routes.txt")})

	if err := NewLoopback(fake).CheckOverlap(context.Background(), "em0", "192.168.1.0/24"); err != nil {
		t.Fatalf("CheckOverlap error: %v", err)
	}
}

func TestCheckOverlapRefusesAHostRouteInsideTheBlock(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "netstat-routes.txt")})

	err := NewLoopback(fake).CheckOverlap(context.Background(), testInterface, testCIDR)
	if !errors.Is(err, ErrOverlap) {
		t.Fatalf("CheckOverlap error = %v, want ErrOverlap", err)
	}
	if !strings.Contains(err.Error(), "10.0.0.5/32") {
		t.Errorf("error %q does not name the conflicting route", err)
	}
}

func TestCheckOverlapReportsAFailure(t *testing.T) {
	cases := map[string]*runner.FakeRunner{
		"execution": runner.NewFake(runner.Response{Err: errors.New("exec failed")}),
		"exit":      runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("netstat: failed\n")}),
	}
	for name, fake := range cases {
		t.Run(name, func(t *testing.T) {
			if err := NewLoopback(fake).CheckOverlap(context.Background(), testInterface, testCIDR); err == nil {
				t.Fatal("CheckOverlap returned no error")
			}
		})
	}
}

func TestCheckOverlapValidatesTheBlock(t *testing.T) {
	fake := runner.NewFake()

	if err := NewLoopback(fake).CheckOverlap(context.Background(), testInterface, "nope"); !errors.Is(err, ErrInvalidBlock) {
		t.Fatalf("CheckOverlap error = %v, want ErrInvalidBlock", err)
	}
}

func TestParseRoutesFromTheFixture(t *testing.T) {
	routes := parseRoutes(fixture(t, "netstat-routes.txt"))
	if len(routes) != 4 {
		t.Fatalf("parseRoutes returned %d routes, want 4: %+v", len(routes), routes)
	}
	if routes[0].Interface != "lo0" || routes[0].Prefix.String() != "127.0.0.1/32" {
		t.Errorf("first route = %+v", routes[0])
	}
}

func TestParseDestination(t *testing.T) {
	if prefix, ok := parseDestination("10.0.0.0/24"); !ok || prefix.String() != "10.0.0.0/24" {
		t.Errorf("parseDestination(cidr) = %v, %v", prefix, ok)
	}
	if prefix, ok := parseDestination("10.0.0.5"); !ok || prefix.String() != "10.0.0.5/32" {
		t.Errorf("parseDestination(address) = %v, %v", prefix, ok)
	}
	if _, ok := parseDestination("bad-destination"); ok {
		t.Error("parseDestination accepted an invalid destination")
	}
}

func TestPrefixesOverlap(t *testing.T) {
	wider := mustPrefix(t, "10.0.0.0/24")
	host := mustPrefix(t, "10.0.0.5/32")
	other := mustPrefix(t, "10.9.0.0/24")

	if !prefixesOverlap(wider, host) {
		t.Error("a host inside the block was not detected")
	}
	if prefixesOverlap(wider, other) {
		t.Error("two separate blocks were reported as overlapping")
	}
}

func mustPrefix(t *testing.T, cidr string) netip.Prefix {
	t.Helper()

	parsed, err := netip.ParsePrefix(cidr)
	if err != nil {
		t.Fatalf("parse %s: %v", cidr, err)
	}
	return parsed
}

func TestCheckLoopbackReportsTheCurrentState(t *testing.T) {
	cases := []struct {
		name     string
		response runner.Response
		want     []string
		wantErr  bool
	}{
		{
			name:     "address present",
			response: runner.Response{Stdout: []byte("lo1: flags=8049\n\tinet 10.0.0.1 netmask 0xffffff00\n")},
			want:     nil,
		},
		{
			name:     "address present with prefix",
			response: runner.Response{Stdout: []byte("lo1: flags=8049\n\tinet 10.0.0.1/24\n")},
			want:     nil,
		},
		{
			name:     "address missing",
			response: runner.Response{Stdout: []byte("lo1: flags=8049\n")},
			want:     []string{"add 10.0.0.1/24 to lo1"},
		},
		{
			name:     "interface missing",
			response: runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface lo1 does not exist\n")},
			want:     []string{"create interface lo1"},
		},
		{
			name:     "device missing",
			response: runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: SIOCGIFFLAGS: Device not configured\n")},
			want:     []string{"create interface lo1"},
		},
		{
			name:     "unexpected failure",
			response: runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: permission denied\n")},
			wantErr:  true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			report, err := NewLoopback(runner.NewFake(testCase.response)).
				CheckLoopback(context.Background(), testInterface, testCIDR)
			if testCase.wantErr {
				if err == nil {
					t.Fatal("CheckLoopback returned no error")
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckLoopback error: %v", err)
			}
			if strings.Join(report.Changes, "|") != strings.Join(testCase.want, "|") {
				t.Errorf("changes = %v, want %v", report.Changes, testCase.want)
			}
		})
	}
}

func TestCheckLoopbackReportsExecutionAndInputErrors(t *testing.T) {
	fake := runner.NewFake(runner.Response{Err: errors.New("exec failed")})
	if _, err := NewLoopback(fake).CheckLoopback(context.Background(), testInterface, testCIDR); err == nil {
		t.Fatal("CheckLoopback returned no error for an execution failure")
	}
	if _, err := NewLoopback(fake).CheckLoopback(context.Background(), testInterface, "nope"); !errors.Is(err, ErrInvalidBlock) {
		t.Fatalf("CheckLoopback error = %v, want ErrInvalidBlock", err)
	}
	if _, err := NewLoopback(fake).CheckLoopback(context.Background(), "bad interface", testCIDR); !errors.Is(err, ErrInvalidInterface) {
		t.Fatalf("CheckLoopback error = %v, want ErrInvalidInterface", err)
	}
}

func TestEnsureLoopbackCreatesAndPersists(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface lo1 does not exist\n")},
		runner.Response{},
		runner.Response{},
	)
	adapter, path := newTestLoopback(t, fake)

	report, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, false)
	if err != nil {
		t.Fatalf("EnsureLoopback error: %v", err)
	}
	if len(report.Changes) != 3 {
		t.Fatalf("changes = %v, want three", report.Changes)
	}

	calls := fake.Calls()
	if len(calls) != 3 {
		t.Fatalf("recorded %d calls, want 3", len(calls))
	}
	if got := strings.Join(calls[1].Args, " "); got != "lo1 create" {
		t.Errorf("create args = %q", got)
	}
	if got := strings.Join(calls[2].Args, " "); got != "lo1 inet 10.0.0.1/24 alias" {
		t.Errorf("alias args = %q", got)
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read netif: %v", err)
	}
	if string(contents) != netifBlock(testInterface, testHostCIDR) {
		t.Errorf("netif =\n%s", contents)
	}
}

func TestAddAndRemoveAddress(t *testing.T) {
	fake := runner.NewFake(runner.Response{}, runner.Response{})
	adapter, _ := newTestLoopback(t, fake)

	if err := adapter.AddAddress(context.Background(), testInterface, "10.0.0.2/24"); err != nil {
		t.Fatalf("AddAddress error: %v", err)
	}
	if err := adapter.RemoveAddress(context.Background(), testInterface, "10.0.0.2/24"); err != nil {
		t.Fatalf("RemoveAddress error: %v", err)
	}

	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("recorded %d calls, want 2", len(calls))
	}
	if got := strings.Join(calls[0].Args, " "); got != "lo1 inet 10.0.0.2/24 alias" {
		t.Errorf("add args = %q", got)
	}
	if got := strings.Join(calls[1].Args, " "); got != "lo1 inet 10.0.0.2/24 -alias" {
		t.Errorf("remove args = %q", got)
	}
}

func TestRemoveAddressToleratesAnAbsentAddress(t *testing.T) {
	cases := [][]byte{
		[]byte("ifconfig: 10.0.0.2/24: not found"),
		[]byte("ifconfig: interface lo1 does not exist"),
		[]byte("ifconfig: ioctl (SIOCDIFADDR): Can't assign requested address"),
	}
	for _, stderr := range cases {
		adapter, _ := newTestLoopback(t, runner.NewFake(runner.Response{ExitCode: 1, Stderr: stderr}))
		if err := adapter.RemoveAddress(context.Background(), testInterface, "10.0.0.2/24"); err != nil {
			t.Errorf("RemoveAddress(%q) error = %v", stderr, err)
		}
	}
}

func TestAddAddressRejectsInvalidParameters(t *testing.T) {
	fake := runner.NewFake()
	adapter, _ := newTestLoopback(t, fake)

	if err := adapter.AddAddress(context.Background(), "bad interface", "10.0.0.2/24"); !errors.Is(err, ErrInvalidInterface) {
		t.Errorf("AddAddress interface error = %v", err)
	}
	if err := adapter.AddAddress(context.Background(), testInterface, "not-a-cidr"); !errors.Is(err, ErrInvalidBlock) {
		t.Errorf("AddAddress block error = %v", err)
	}
	if err := adapter.RemoveAddress(context.Background(), "bad interface", "10.0.0.2/24"); !errors.Is(err, ErrInvalidInterface) {
		t.Errorf("RemoveAddress interface error = %v", err)
	}
	if err := adapter.RemoveAddress(context.Background(), testInterface, "not-a-cidr"); !errors.Is(err, ErrInvalidBlock) {
		t.Errorf("RemoveAddress block error = %v", err)
	}
	if len(fake.Calls()) != 0 {
		t.Error("invalid parameters ran ifconfig")
	}
}

func TestAddAndRemoveAddressReportFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		call   func(*LoopbackAdapter) error
		runner []runner.Response
	}{
		{
			name: "add runner",
			call: func(a *LoopbackAdapter) error {
				return a.AddAddress(context.Background(), testInterface, "10.0.0.2/24")
			},
			runner: []runner.Response{{Err: boom}},
		},
		{
			name: "add exit",
			call: func(a *LoopbackAdapter) error {
				return a.AddAddress(context.Background(), testInterface, "10.0.0.2/24")
			},
			runner: []runner.Response{{ExitCode: 1, Stderr: []byte("bad address")}},
		},
		{
			name: "remove exit",
			call: func(a *LoopbackAdapter) error {
				return a.RemoveAddress(context.Background(), testInterface, "10.0.0.2/24")
			},
			runner: []runner.Response{{ExitCode: 1, Stderr: []byte("bad address")}},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter, _ := newTestLoopback(t, runner.NewFake(testCase.runner...))
			if err := testCase.call(adapter); err == nil {
				t.Fatal("address operation returned no error")
			}
		})
	}
}

func TestEnsureLoopbackIsIdempotent(t *testing.T) {
	_, path := newTestLoopback(t, runner.NewFake())
	if err := os.WriteFile(path, []byte(netifBlock(testInterface, testHostCIDR)), 0o644); err != nil {
		t.Fatalf("write netif: %v", err)
	}

	fake := runner.NewFake(runner.Response{
		Stdout: []byte("lo1: flags=8049\n\tinet 10.0.0.1 netmask 0xffffff00\n"),
	})
	adapter, _ := newTestLoopback(t, fake)
	adapter.netifPath = path

	report, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, false)
	if err != nil {
		t.Fatalf("EnsureLoopback error: %v", err)
	}
	if len(report.Changes) != 0 {
		t.Errorf("changes = %v, want none", report.Changes)
	}
	if len(fake.Calls()) != 1 {
		t.Errorf("recorded %d calls, want only the check", len(fake.Calls()))
	}
}

func TestEnsureLoopbackAddsAMissingAddress(t *testing.T) {
	_, path := newTestLoopback(t, runner.NewFake())
	if err := os.WriteFile(path, []byte(netifBlock(testInterface, testHostCIDR)), 0o644); err != nil {
		t.Fatalf("write netif: %v", err)
	}

	fake := runner.NewFake(runner.Response{Stdout: []byte("lo1: flags=8049\n")}, runner.Response{})
	adapter, _ := newTestLoopback(t, fake)
	adapter.netifPath = path

	report, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, false)
	if err != nil {
		t.Fatalf("EnsureLoopback error: %v", err)
	}
	if len(report.Changes) != 1 || report.Changes[0] != "add 10.0.0.1/24 to lo1" {
		t.Errorf("changes = %v", report.Changes)
	}
}

func TestEnsureLoopbackDryRunAppliesNothing(t *testing.T) {
	fake := runner.NewFake(runner.Response{
		ExitCode: 1,
		Stderr:   []byte("ifconfig: interface lo1 does not exist\n"),
	})
	adapter, path := newTestLoopback(t, fake)

	report, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, true)
	if err != nil {
		t.Fatalf("EnsureLoopback error: %v", err)
	}
	if len(report.Changes) != 3 {
		t.Fatalf("changes = %v, want three", report.Changes)
	}
	if len(fake.Calls()) != 1 {
		t.Errorf("dry run executed %d calls, want only the check", len(fake.Calls()))
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry run wrote the netif file: %v", err)
	}
}

func TestEnsureLoopbackReportsFailures(t *testing.T) {
	missing := runner.Response{ExitCode: 1, Stderr: []byte("ifconfig: interface lo1 does not exist\n")}

	cases := []struct {
		name      string
		responses []runner.Response
		configure func(*LoopbackAdapter)
		wantErr   error
	}{
		{
			name:      "check execution",
			responses: []runner.Response{{Err: errors.New("exec failed")}},
		},
		{
			name: "unexpected check failure",
			responses: []runner.Response{{
				ExitCode: 1,
				Stderr:   []byte("ifconfig: permission denied\n"),
			}},
		},
		{
			name:      "create failure",
			responses: []runner.Response{missing, {ExitCode: 1, Stderr: []byte("ifconfig: failed\n")}},
		},
		{
			name: "alias failure",
			responses: []runner.Response{
				{Stdout: []byte("lo1: flags=8049\n")},
				{ExitCode: 1, Stderr: []byte("ifconfig: failed\n")},
			},
		},
		{
			name: "alias execution",
			responses: []runner.Response{
				{Stdout: []byte("lo1: flags=8049\n")},
				{Err: errors.New("exec failed")},
			},
		},
		{
			name:      "read failure",
			responses: []runner.Response{missing, {}, {}},
			configure: func(adapter *LoopbackAdapter) {
				adapter.readFile = func(string) ([]byte, error) {
					return nil, errors.New("read failed")
				}
			},
		},
		{
			name:      "write failure",
			responses: []runner.Response{missing, {}, {}},
			configure: func(adapter *LoopbackAdapter) {
				adapter.writeFile = func(string, []byte, os.FileMode) error {
					return errors.New("write failed")
				}
			},
		},
		{
			name: "incomplete block",
			responses: []runner.Response{
				missing,
			},
			configure: func(adapter *LoopbackAdapter) {
				adapter.readFile = func(string) ([]byte, error) {
					return []byte("# BEGIN harry-potter\n"), nil
				}
			},
			wantErr: ErrNetifConflict,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			adapter, _ := newTestLoopback(t, runner.NewFake(testCase.responses...))
			if testCase.configure != nil {
				testCase.configure(adapter)
			}
			_, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, false)
			if err == nil {
				t.Fatal("EnsureLoopback returned no error")
			}
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Errorf("error = %v, want %v", err, testCase.wantErr)
			}
		})
	}
}

func TestEnsureLoopbackValidatesTheBlock(t *testing.T) {
	adapter, _ := newTestLoopback(t, runner.NewFake())

	if _, err := adapter.EnsureLoopback(context.Background(), testInterface, "nope", false); !errors.Is(err, ErrInvalidBlock) {
		t.Fatalf("EnsureLoopback error = %v, want ErrInvalidBlock", err)
	}
}

func TestNewLoopbackReturnsALoopbackManager(t *testing.T) {
	var manager LoopbackManager = NewLoopback(runner.NewFake())
	if manager == nil {
		t.Fatal("NewLoopback returned nil")
	}
}

func TestHasAddress(t *testing.T) {
	if !hasAddress("inet 10.0.0.1/24", "10.0.0.1") {
		t.Error("hasAddress missed a prefixed address")
	}
	if hasAddress("inet 10.0.0.2/24", "10.0.0.1") {
		t.Error("hasAddress matched the wrong address")
	}
	if hasAddress("inet", "10.0.0.1") {
		t.Error("hasAddress accepted a truncated line")
	}
}

func TestAddressOf(t *testing.T) {
	if got := addressOf("10.0.0.1/24"); got != "10.0.0.1" {
		t.Errorf("addressOf = %q", got)
	}
}

func TestSplitContents(t *testing.T) {
	if lines := splitContents(""); lines != nil {
		t.Errorf("splitContents(\"\") = %v", lines)
	}
	if lines := splitContents("a\nb\n"); len(lines) != 2 {
		t.Errorf("splitContents = %v", lines)
	}
	if lines := splitContents("a\nb"); len(lines) != 2 {
		t.Errorf("splitContents without a final newline = %v", lines)
	}
}

func TestContainsField(t *testing.T) {
	if !containsField("em0 lo1", "lo1") {
		t.Error("containsField missed an exact token")
	}
	if containsField("lo10", "lo1") {
		t.Error("containsField matched a substring")
	}
}

func TestInterfaceAbsent(t *testing.T) {
	if !interfaceAbsent([]byte("interface lo1 does not exist")) {
		t.Error("interfaceAbsent missed a missing interface")
	}
	if !interfaceAbsent([]byte("Device not configured")) {
		t.Error("interfaceAbsent missed a missing device")
	}
	if interfaceAbsent([]byte("permission denied")) {
		t.Error("interfaceAbsent matched an unrelated failure")
	}
}

func TestEnsureLoopbackFormatsAWriteError(t *testing.T) {
	adapter, _ := newTestLoopback(t, runner.NewFake(
		runner.Response{ExitCode: 1, Stderr: []byte("does not exist\n")},
		runner.Response{},
		runner.Response{},
	))
	adapter.writeFile = func(string, []byte, os.FileMode) error { return fmt.Errorf("disk full") }

	_, err := adapter.EnsureLoopback(context.Background(), testInterface, testCIDR, false)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("error = %v, want the write failure", err)
	}
}
