package network

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
)

const testNetworkID = "abcdef0123"

func TestRenderNetworkRules(t *testing.T) {
	rules, err := RenderNetworkRules(testNetworkID, "em0", "10.50.0.0/24")
	if err != nil {
		t.Fatalf("RenderNetworkRules error: %v", err)
	}
	want := "nat on em0 inet from 10.50.0.0/24 to any -> (em0)\n" +
		"pass out on em0 inet from 10.50.0.0/24 to any keep state\n"
	if string(rules) != want {
		t.Fatalf("rules = %q, want %q", rules, want)
	}
	for _, testCase := range []struct {
		name, id, ifName, subnet string
	}{
		{"id", "bad", "em0", "10.50.0.0/24"},
		{"interface", testNetworkID, "bad interface", "10.50.0.0/24"},
		{"subnet parse", testNetworkID, "em0", "bad"},
		{"subnet ipv6", testNetworkID, "em0", "fd00::/64"},
		{"subnet unmasked", testNetworkID, "em0", "10.50.0.1/24"},
		{"subnet narrow", testNetworkID, "em0", "10.50.0.0/31"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := RenderNetworkRules(testCase.id, testCase.ifName, testCase.subnet); err == nil {
				t.Fatal("RenderNetworkRules returned no error")
			}
		})
	}
}

func TestApplyAndRemoveNetworkRules(t *testing.T) {
	ctx := context.Background()
	fake := runner.NewFake(runner.Response{}, runner.Response{})
	adapter := NewPF(fake).WithExternalInterface("em0")
	if err := adapter.ApplyNetworkRules(ctx, testNetworkID, "em0", "10.50.0.0/24"); err != nil {
		t.Fatalf("ApplyNetworkRules error: %v", err)
	}
	if err := adapter.RemoveNetworkRules(ctx, testNetworkID); err != nil {
		t.Fatalf("RemoveNetworkRules error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	if got := strings.Join(calls[0].Args, " "); got != "-a harry/net-"+testNetworkID+" -f -" {
		t.Errorf("apply args = %q", got)
	}
	if got := strings.Join(calls[1].Args, " "); got != "-a harry/net-"+testNetworkID+" -F all" {
		t.Errorf("remove args = %q", got)
	}
	boom := errors.New("boom")
	for _, responses := range [][]runner.Response{
		{{Err: boom}}, {{ExitCode: 1, Stderr: []byte("syntax error")}},
	} {
		if err := NewPF(runner.NewFake(responses...)).
			ApplyNetworkRules(ctx, testNetworkID, "em0", "10.50.0.0/24"); err == nil {
			t.Fatal("ApplyNetworkRules returned no error")
		}
	}
	if err := NewPF(runner.NewFake()).ApplyNetworkRules(ctx, "bad", "em0", "10.50.0.0/24"); err == nil {
		t.Fatal("ApplyNetworkRules accepted invalid id")
	}
	if err := NewPF(runner.NewFake()).ApplyNetworkRules(ctx, testNetworkID, "bad interface",
		"10.50.0.0/24"); err == nil {
		t.Fatal("ApplyNetworkRules accepted invalid interface")
	}
	if err := NewPF(runner.NewFake()).RemoveNetworkRules(ctx, "bad"); err == nil {
		t.Fatal("RemoveNetworkRules accepted invalid id")
	}
	if err := NewPF(runner.NewFake(runner.Response{Err: boom})).
		RemoveNetworkRules(ctx, testNetworkID); err == nil {
		t.Fatal("RemoveNetworkRules ignored execution error")
	}
	for _, stderr := range []string{"pf not enabled", "no such anchor", "not found"} {
		err := NewPF(runner.NewFake(runner.Response{
			ExitCode: 1, Stderr: []byte(stderr),
		})).RemoveNetworkRules(ctx, testNetworkID)
		if strings.Contains(stderr, "not found") && err == nil {
			t.Fatal("RemoveNetworkRules tolerated unrelated missing anchor error")
		}
		if stderr != "not found" && err != nil {
			t.Fatalf("RemoveNetworkRules(%q) = %v", stderr, err)
		}
	}
}

func TestPruneNetworkRules(t *testing.T) {
	ctx := context.Background()
	listing := "harry/abcdef0123\nharry/net-" + testNetworkID + "\nharry/net-bad\n" +
		"harry/net-1111111111\n"
	fake := runner.NewFake(
		runner.Response{Stdout: []byte(listing)},
		runner.Response{},
	)
	if err := NewPF(fake).PruneNetworkRules(ctx, map[string]bool{testNetworkID: true}); err != nil {
		t.Fatalf("PruneNetworkRules error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 2 || strings.Join(calls[1].Args, " ") != "-a harry/net-1111111111 -F all" {
		t.Fatalf("prune calls = %+v", calls)
	}
	boom := errors.New("boom")
	for _, testCase := range []struct {
		response runner.Response
		wantErr  bool
	}{
		{runner.Response{Err: boom}, true},
		{runner.Response{ExitCode: 1, Stderr: []byte("pf not enabled")}, false},
		{runner.Response{ExitCode: 1, Stderr: []byte("no such anchor")}, false},
		{runner.Response{ExitCode: 1, Stderr: []byte("other")}, true},
	} {
		err := NewPF(runner.NewFake(testCase.response)).PruneNetworkRules(ctx, nil)
		if (err != nil) != testCase.wantErr {
			t.Fatalf("PruneNetworkRules(%+v) error = %v", testCase.response, err)
		}
	}
	fake = runner.NewFake(
		runner.Response{Stdout: []byte("harry/net-1111111111\n")},
		runner.Response{ExitCode: 1, Stderr: []byte("other")},
	)
	if err := NewPF(fake).PruneNetworkRules(ctx, nil); err == nil {
		t.Fatal("PruneNetworkRules ignored removal error")
	}
}

func TestForwardingAdapter(t *testing.T) {
	ctx := context.Background()
	fake := runner.NewFake(runner.Response{Stdout: []byte("1\n")})
	changed, err := NewForwarding(fake).EnsureForwarding(ctx)
	if err != nil || changed {
		t.Fatalf("already enabled = %v, %v", changed, err)
	}
	fake = runner.NewFake(runner.Response{Stdout: []byte("0\n")}, runner.Response{})
	changed, err = NewForwarding(fake).EnsureForwarding(ctx)
	if err != nil || !changed {
		t.Fatalf("enabled = %v, %v", changed, err)
	}
	calls := fake.Calls()
	if len(calls) != 2 || calls[0].Name != DefaultSysctlBinary ||
		strings.Join(calls[0].Args, " ") != "-n net.inet.ip.forwarding" ||
		strings.Join(calls[1].Args, " ") != "-w net.inet.ip.forwarding=1" {
		t.Fatalf("forwarding calls = %+v", calls)
	}
	boom := errors.New("boom")
	for _, responses := range [][]runner.Response{
		{{Err: boom}},
		{{ExitCode: 1, Stderr: []byte("denied")}},
		{{Stdout: []byte("2\n")}},
		{{Stdout: []byte("0\n")}, {Err: boom}},
		{{Stdout: []byte("0\n")}, {ExitCode: 1, Stderr: []byte("denied")}},
	} {
		if _, err := NewForwarding(runner.NewFake(responses...)).EnsureForwarding(ctx); err == nil {
			t.Fatal("EnsureForwarding returned no error")
		}
	}
}
