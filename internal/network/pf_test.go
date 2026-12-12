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
	fake := runner.NewFake(runner.Response{Stdout: data})

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsTheBaseAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-present.txt")})

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsAChildAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-child.txt")})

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
	if !strings.Contains(err.Error(), `anchor "harry-potter/*"`) {
		t.Errorf("error %q does not name the line to add", err)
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

func TestVerifyAnchorReportsAnExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(runner.Response{Err: boom})

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry-potter"); !errors.Is(err, boom) {
		t.Fatalf("VerifyAnchor error = %v, want %v", err, boom)
	}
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

func TestRemoveRedirectsFlushesTheJailAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake)

	if err := adapter.RemoveRedirects(context.Background(), "a1b2c3d4e5"); err != nil {
		t.Fatalf("RemoveRedirects error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultPFCTLBinary ||
		strings.Join(calls[0].Args, " ") != "-a harry-potter/a1b2c3d4e5 -F rules" {
		t.Fatalf("calls = %+v", calls)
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
