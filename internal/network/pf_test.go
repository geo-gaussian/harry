package network

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestNewPFReturnsAnAnchorVerifier(t *testing.T) {
	var verifier AnchorVerifier = NewPF(runner.NewFake())
	if verifier == nil {
		t.Fatal("NewPF returned nil")
	}
}

func TestVerifyAnchorFromTheCapturedFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "network", "14.5-RELEASE", "pfctl-sa.txt"))
	if err != nil {
		t.Fatalf("read captured fixture: %v", err)
	}
	fake := runner.NewFake(runner.Response{Stdout: data}, redirectAnchorResponse())

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsTheBaseAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-present.txt")}, redirectAnchorResponse())

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsAChildAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-child.txt")}, redirectAnchorResponse())

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorNamesTheMissingLines(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-absent.txt")})

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter")
	if !errors.Is(err, ErrAnchorMissing) {
		t.Fatalf("VerifyAnchor error = %v, want ErrAnchorMissing", err)
	}
	for _, want := range []string{`rdr-anchor "harry-potter/*"`, `anchor "harry-potter/*"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestVerifyAnchorNamesTheMissingRedirectAnchor(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{Stdout: []byte("pass all flags S/SA keep state\n")},
	)

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter")
	if !errors.Is(err, ErrAnchorMissing) {
		t.Fatalf("VerifyAnchor error = %v, want ErrAnchorMissing", err)
	}
	if !strings.Contains(err.Error(), `rdr-anchor "harry-potter/*"`) {
		t.Errorf("error %q does not name the redirect anchor", err)
	}
}

func TestVerifyAnchorReportsDisabledPF(t *testing.T) {
	for _, name := range []string{"pf-disabled.txt", "pf-not-enabled.txt"} {
		t.Run(name, func(t *testing.T) {
			fake := runner.NewFake(runner.Response{
				ExitCode: 1,
				Stderr:   fixture(t, name),
			})

			err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter")
			if !errors.Is(err, ErrPFDisabled) {
				t.Fatalf("VerifyAnchor error = %v, want ErrPFDisabled", err)
			}
		})
	}
}

func TestVerifyAnchorReportsDisabledPFForTheRedirectAnchor(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{ExitCode: 1, Stderr: fixture(t, "pf-disabled.txt")},
	)
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); !errors.Is(err, ErrPFDisabled) {
		t.Fatalf("VerifyAnchor error = %v, want ErrPFDisabled", err)
	}
}

func TestVerifyAnchorReportsAnUnrelatedFailure(t *testing.T) {
	fake := runner.NewFake(runner.Response{
		ExitCode: 1,
		Stderr:   fixture(t, "pf-failure.txt"),
	})

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter")
	if err == nil {
		t.Fatal("VerifyAnchor returned no error")
	}
	if errors.Is(err, ErrPFDisabled) || errors.Is(err, ErrAnchorMissing) {
		t.Errorf("error %v was misclassified", err)
	}
}

func TestVerifyAnchorReportsARedirectFailure(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{ExitCode: 1, Stderr: []byte("syntax error")},
	)
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err == nil {
		t.Fatal("VerifyAnchor returned no error for a redirect failure")
	}
}

func TestVerifyAnchorReportsAnExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(runner.Response{Err: boom})

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); !errors.Is(err, boom) {
		t.Fatalf("VerifyAnchor error = %v, want %v", err, boom)
	}
}

func TestVerifyAnchorReportsARedirectExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{Err: boom},
	)
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); !errors.Is(err, boom) {
		t.Fatalf("VerifyAnchor error = %v, want %v", err, boom)
	}
}

func redirectAnchorResponse() runner.Response {
	return runner.Response{Stdout: []byte("rdr-anchor \"harry-potter/*\" all\n")}
}

func TestPFUnavailable(t *testing.T) {
	cases := map[string]bool{
		"pfctl: pf not enabled":                     true,
		"pfctl: /dev/pf: No such file or directory": true,
		"pfctl: no such file or directory":          true,
		"pfctl: DIOCGETRULES: Invalid argument":     false,
	}
	for stderr, want := range cases {
		if got := pfUnavailable(stderr); got != want {
			t.Errorf("pfUnavailable(%q) = %v, want %v", stderr, got, want)
		}
	}
}

func TestRenderRedirectsPublishesOnTheExternalAndLoopbackPaths(t *testing.T) {
	rules, err := RenderRedirects("em0", []Redirect{{
		HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp",
	}})
	if err != nil {
		t.Fatalf("RenderRedirects error: %v", err)
	}
	want := "rdr pass on em0 inet proto tcp from any to any port 8080 -> 10.0.0.2 port 80\n" +
		"rdr pass on lo0 inet proto tcp from any to 127.0.0.1 port 8080 -> 10.0.0.2 port 80\n"
	if string(rules) != want {
		t.Errorf("rules =\n%s\nwant:\n%s", rules, want)
	}
}

func TestRenderRedirectsDefaultsAnEmptyHostAddress(t *testing.T) {
	rules, err := RenderRedirects("em0", []Redirect{{
		HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp",
	}})
	if err != nil {
		t.Fatalf("RenderRedirects error: %v", err)
	}
	if !strings.Contains(string(rules), "rdr pass on em0 inet proto tcp from any to any port 8080") {
		t.Errorf("rules = %q, want the external rule", rules)
	}
}

func TestRenderRedirectsPublishesALoopbackBindingOnlyOnTheHost(t *testing.T) {
	rules, err := RenderRedirects("em0", []Redirect{{
		HostIP: "127.0.0.1", HostPort: 8443, JailIP: "10.0.0.3", JailPort: 443, Protocol: "udp",
	}})
	if err != nil {
		t.Fatalf("RenderRedirects error: %v", err)
	}
	want := "rdr pass on lo0 inet proto udp from any to 127.0.0.1 port 8443 -> 10.0.0.3 port 443\n"
	if string(rules) != want {
		t.Errorf("rules = %q, want %q", rules, want)
	}
}

func TestRenderRedirectsPublishesASpecificHostAddress(t *testing.T) {
	rules, err := RenderRedirects("em1", []Redirect{{
		HostIP: "192.0.2.10", HostPort: 8080, JailIP: "10.0.0.4", JailPort: 80, Protocol: "tcp",
	}})
	if err != nil {
		t.Fatalf("RenderRedirects error: %v", err)
	}
	want := "rdr pass on em1 inet proto tcp from any to 192.0.2.10 port 8080 -> 10.0.0.4 port 80\n"
	if string(rules) != want {
		t.Errorf("rules = %q, want %q", rules, want)
	}
}

func TestRenderRedirectsAcceptsNoRules(t *testing.T) {
	rules, err := RenderRedirects("em0", nil)
	if err != nil {
		t.Fatalf("RenderRedirects error: %v", err)
	}
	if len(rules) != 0 {
		t.Errorf("rules = %q, want none", rules)
	}
}

func TestRenderRedirectsRejectsInvalidInputs(t *testing.T) {
	valid := Redirect{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}
	cases := []struct {
		name     string
		ifName   string
		redirect Redirect
	}{
		{name: "empty interface", ifName: "", redirect: valid},
		{name: "interface with a space", ifName: "em 0", redirect: valid},
		{name: "invalid host address", ifName: "em0", redirect: Redirect{HostIP: "nope", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}},
		{name: "invalid jail address", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "nope", JailPort: 80, Protocol: "tcp"}},
		{name: "host port zero", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 0, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}},
		{name: "host port too high", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 65536, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}},
		{name: "jail port zero", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 0, Protocol: "tcp"}},
		{name: "jail port too high", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 65536, Protocol: "tcp"}},
		{name: "unknown protocol", ifName: "em0", redirect: Redirect{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "icmp"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := RenderRedirects(testCase.ifName, []Redirect{testCase.redirect}); err == nil {
				t.Fatal("RenderRedirects returned no error")
			}
		})
	}
}

func TestApplyRedirectsLoadsTheJailAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake).WithExternalInterface("em0")

	report, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", []Redirect{{
		HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp",
	}})
	if err != nil {
		t.Fatalf("ApplyRedirects error: %v", err)
	}
	if report.Interface != "em0" {
		t.Errorf("report = %+v", report)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultPFCTLBinary ||
		strings.Join(calls[0].Args, " ") != "-a harry-potter/a1b2c3d4e5 -f -" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestApplyRedirectsFlushesWhenThereAreNoRules(t *testing.T) {
	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake)

	if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", nil); err != nil {
		t.Fatalf("ApplyRedirects error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "-a harry-potter/a1b2c3d4e5 -F all" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestApplyRedirectsIsRepeatable(t *testing.T) {
	fake := runner.NewFake(runner.Response{}, runner.Response{})
	adapter := NewPF(fake).WithExternalInterface("em0")
	redirects := []Redirect{{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}}

	for i := 0; i < 2; i++ {
		if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", redirects); err != nil {
			t.Fatalf("ApplyRedirects call %d error: %v", i+1, err)
		}
	}
	calls := fake.Calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want two", calls)
	}
	for _, call := range calls {
		if strings.Join(call.Args, " ") != "-a harry-potter/a1b2c3d4e5 -f -" {
			t.Errorf("call = %+v", call)
		}
	}
}

func TestApplyRedirectsRejectsAnInvalidJailOrInterface(t *testing.T) {
	adapter := NewPF(runner.NewFake()).WithExternalInterface("em0")
	if _, err := adapter.ApplyRedirects(context.Background(), "bad", []Redirect{{JailIP: "10.0.0.2", HostPort: 8080, JailPort: 80, Protocol: "tcp"}}); err == nil {
		t.Fatal("ApplyRedirects accepted an invalid jail id")
	}
	adapter = NewPF(runner.NewFake())
	if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", []Redirect{{JailIP: "10.0.0.2", HostPort: 8080, JailPort: 80, Protocol: "tcp"}}); err == nil {
		t.Fatal("ApplyRedirects accepted a missing external interface")
	}
}

func TestApplyRedirectsReportsFailures(t *testing.T) {
	redirects := []Redirect{{HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp"}}

	boom := errors.New("boom")
	adapter := NewPF(runner.NewFake(runner.Response{Err: boom})).WithExternalInterface("em0")
	if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", redirects); !errors.Is(err, boom) {
		t.Fatalf("ApplyRedirects error = %v, want boom", err)
	}

	adapter = NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pf not enabled")})).WithExternalInterface("em0")
	if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", redirects); !errors.Is(err, ErrPFDisabled) {
		t.Fatalf("ApplyRedirects error = %v, want ErrPFDisabled", err)
	}

	adapter = NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("syntax error")})).WithExternalInterface("em0")
	if _, err := adapter.ApplyRedirects(context.Background(), "a1b2c3d4e5", redirects); err == nil {
		t.Fatal("ApplyRedirects returned no error for a pf failure")
	}
}

func TestPruneRedirectsFlushesOnlyUnknownJailAnchors(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: []byte(`harry-potter/a1b2c3d4e5
ffffffffff
harry-potter/bad
other
`)},
		runner.Response{},
	)
	if err := NewPF(fake).PruneRedirects(context.Background(), map[string]bool{"a1b2c3d4e5": true}); err != nil {
		t.Fatalf("PruneRedirects error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 2 || strings.Join(calls[0].Args, " ") != "-a harry-potter -sA" {
		t.Fatalf("calls = %+v", calls)
	}
	if strings.Join(calls[1].Args, " ") != "-a harry-potter/ffffffffff -F all" {
		t.Errorf("prune call = %+v", calls[1])
	}
}

func TestPruneRedirectsToleratesDisabledPF(t *testing.T) {
	adapter := NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pf not enabled")}))
	if err := adapter.PruneRedirects(context.Background(), nil); err != nil {
		t.Fatalf("PruneRedirects error: %v", err)
	}
}

func TestPruneRedirectsToleratesAMissingAnchor(t *testing.T) {
	adapter := NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pfctl: anchor 'harry-potter' not found")}))
	if err := adapter.PruneRedirects(context.Background(), nil); err != nil {
		t.Fatalf("PruneRedirects error: %v", err)
	}
}

func TestPruneRedirectsReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	adapter := NewPF(runner.NewFake(runner.Response{Err: boom}))
	if err := adapter.PruneRedirects(context.Background(), nil); !errors.Is(err, boom) {
		t.Fatalf("PruneRedirects error = %v, want boom", err)
	}

	adapter = NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("syntax error")}))
	if err := adapter.PruneRedirects(context.Background(), nil); err == nil {
		t.Fatal("PruneRedirects returned no error for a pf failure")
	}

	adapter = NewPF(runner.NewFake(
		runner.Response{Stdout: []byte("harry-potter/ffffffffff\n")},
		runner.Response{ExitCode: 1, Stderr: []byte("syntax error")},
	))
	if err := adapter.PruneRedirects(context.Background(), nil); err == nil {
		t.Fatal("PruneRedirects returned no error for a failed flush")
	}
}

func TestRemoveRedirectsFlushesTheJailAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake)

	if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); err != nil {
		t.Fatalf("RemoveRedirects error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultPFCTLBinary ||
		strings.Join(calls[0].Args, " ") != "-a harry-potter/a1b2c3d4e5 -F all" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestRemoveRedirectsIsRepeatable(t *testing.T) {
	fake := runner.NewFake(runner.Response{}, runner.Response{})
	adapter := NewPF(fake)

	for i := 0; i < 2; i++ {
		if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); err != nil {
			t.Fatalf("RemoveRedirects call %d error: %v", i+1, err)
		}
	}
	if len(fake.Calls()) != 2 {
		t.Fatalf("calls = %+v, want two", fake.Calls())
	}
}

func TestRemoveRedirectsToleratesDisabledPF(t *testing.T) {
	adapter := NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pf not enabled")}))
	if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); err != nil {
		t.Fatalf("RemoveRedirects error: %v", err)
	}
}

func TestRemoveRedirectsReportsFailures(t *testing.T) {
	boom := errors.New("boom")
	adapter := NewPF(runner.NewFake(runner.Response{Err: boom}))
	if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); !errors.Is(err, boom) {
		t.Fatalf("RemoveRedirects error = %v, want boom", err)
	}

	adapter = NewPF(runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("syntax error")}))
	if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); err == nil {
		t.Fatal("RemoveRedirects returned no error")
	}

	adapter = NewPF(runner.NewFake())
	if err := adapter.RemoveRedirects(context.Background(), "bad"); err == nil {
		t.Fatal("RemoveRedirects accepted an invalid jail id")
	}
}
