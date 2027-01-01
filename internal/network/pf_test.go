package network

// cspell:ignore PFILCTL

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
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

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsTheBaseAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-present.txt")}, redirectAnchorResponse())

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorFindsAChildAnchor(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-child.txt")}, redirectAnchorResponse())

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); err != nil {
		t.Fatalf("VerifyAnchor error: %v", err)
	}
}

func TestVerifyAnchorNamesTheMissingLines(t *testing.T) {
	fake := runner.NewFake(runner.Response{Stdout: fixture(t, "anchor-absent.txt")})

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry")
	if !errors.Is(err, ErrAnchorMissing) {
		t.Fatalf("VerifyAnchor error = %v, want ErrAnchorMissing", err)
	}
	for _, want := range []string{`nat-anchor "harry/*"`, `rdr-anchor "harry/*"`, `anchor "harry/*"`} {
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

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry")
	if !errors.Is(err, ErrAnchorMissing) {
		t.Fatalf("VerifyAnchor error = %v, want ErrAnchorMissing", err)
	}
	if !strings.Contains(err.Error(), `rdr-anchor "harry/*"`) {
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

			err := NewPF(fake).VerifyAnchor(context.Background(), "harry")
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
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); !errors.Is(err, ErrPFDisabled) {
		t.Fatalf("VerifyAnchor error = %v, want ErrPFDisabled", err)
	}
}

func TestVerifyAnchorReportsAnUnrelatedFailure(t *testing.T) {
	fake := runner.NewFake(runner.Response{
		ExitCode: 1,
		Stderr:   fixture(t, "pf-failure.txt"),
	})

	err := NewPF(fake).VerifyAnchor(context.Background(), "harry")
	if err == nil {
		t.Fatal("VerifyAnchor returned no error")
	}
	if errors.Is(err, ErrPFDisabled) || errors.Is(err, ErrAnchorMissing) {
		t.Errorf("error %v was misclassified", err)
	}
}

func TestVerifyAnchorReportsASyntaxError(t *testing.T) {
	fake := runner.NewFake(runner.Response{
		ExitCode: capturedExitCode(t, "pfctl-syntax-error.exit"),
		Stderr:   capturedFixture(t, "pfctl-syntax-error.txt"),
	})
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); !errors.Is(err, ErrPFSyntax) {
		t.Fatalf("VerifyAnchor error = %v, want ErrPFSyntax", err)
	}
}

func TestVerifyAnchorReportsARedirectFailure(t *testing.T) {
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{
			ExitCode: capturedExitCode(t, "pfctl-syntax-error.exit"),
			Stderr:   capturedFixture(t, "pfctl-syntax-error.txt"),
		},
	)
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); !errors.Is(err, ErrPFSyntax) {
		t.Fatalf("VerifyAnchor error = %v, want ErrPFSyntax", err)
	}
}

func TestVerifyAnchorReportsAnExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(runner.Response{Err: boom})

	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); !errors.Is(err, boom) {
		t.Fatalf("VerifyAnchor error = %v, want %v", err, boom)
	}
}

func TestVerifyAnchorReportsARedirectExecutionError(t *testing.T) {
	boom := errors.New("exec failed")
	fake := runner.NewFake(
		runner.Response{Stdout: fixture(t, "anchor-present.txt")},
		runner.Response{Err: boom},
	)
	if err := NewPF(fake).VerifyAnchor(context.Background(), "harry"); !errors.Is(err, boom) {
		t.Fatalf("VerifyAnchor error = %v, want %v", err, boom)
	}
}

func redirectAnchorResponse() runner.Response {
	return runner.Response{Stdout: []byte(
		"nat-anchor \"harry/*\" all\n" + "rdr-anchor \"harry/*\" all\n",
	)}
}

func TestPFUnavailable(t *testing.T) {
	cases := map[string]bool{
		"pfctl: pf not enabled":                             true,
		"pfctl: /dev/pf: No such file or directory":         true,
		"pfctl: no such file or directory":                  false,
		"pfctl: DIOCGETRULESETS: No such file or directory": false,
		"pfctl: DIOCGETRULES: Invalid argument":             false,
	}
	for stderr, want := range cases {
		if got := pfUnavailable(stderr); got != want {
			t.Errorf("pfUnavailable(%q) = %v, want %v", stderr, got, want)
		}
	}
}

func TestPFFailureClassifiesStderr(t *testing.T) {
	cases := []struct {
		name   string
		stderr []byte
		want   error
	}{
		{name: "disabled", stderr: fixture(t, "pf-not-enabled.txt"), want: ErrPFDisabled},
		{name: "syntax", stderr: capturedFixture(t, "pfctl-syntax-error.txt"), want: ErrPFSyntax},
		{name: "anchor", stderr: capturedFixture(t, "pfctl-anchor-missing.txt"), want: ErrAnchorMissing},
		{name: "anchor absent", stderr: []byte("anchor 'harry' does not exist"), want: ErrAnchorMissing},
		{name: "no such anchor", stderr: []byte("pfctl: no such anchor"), want: ErrAnchorMissing},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := pfFailure("test", testCase.stderr); !errors.Is(err, testCase.want) {
				t.Fatalf("pfFailure error = %v, want %v", err, testCase.want)
			}
		})
	}

	err := pfFailure("test", nil)
	if err == nil || !strings.Contains(err.Error(), "test: pfctl failed") {
		t.Fatalf("pfFailure error = %v, want the empty-stderr message", err)
	}
	for _, class := range []error{ErrPFDisabled, ErrPFSyntax, ErrAnchorMissing} {
		if errors.Is(err, class) {
			t.Errorf("empty stderr was misclassified as %v", class)
		}
	}
}

func TestPFAdapterBuildsScopedCommands(t *testing.T) {
	const jailID = "a1b2c3d4e5"
	redirects := []Redirect{{
		HostIP: "0.0.0.0", HostPort: 8080, JailIP: "10.0.0.2", JailPort: 80, Protocol: "tcp",
	}}
	cases := []struct {
		name      string
		responses []runner.Response
		run       func(*PFAdapter) error
		want      [][]string
		bins      []string
	}{
		{
			name: "verify anchor",
			responses: []runner.Response{
				{Stdout: fixture(t, "anchor-present.txt")},
				redirectAnchorResponse(),
			},
			run: func(a *PFAdapter) error { return a.VerifyAnchor(context.Background(), DefaultAnchor) },
			want: [][]string{
				{"-sA"},
				{"-sn"},
			},
		},
		{
			name:      "apply redirects",
			responses: []runner.Response{{}, {}, {}},
			run: func(a *PFAdapter) error {
				_, err := a.ApplyRedirects(context.Background(), jailID, redirects)
				return err
			},
			want: [][]string{
				{"-w", "net.pf.filter_local=1"},
				{"link", "-o", "pf:default-out", "inet-local"},
				{"-a", DefaultAnchor + "/" + jailID, "-f", "-"},
			},
			bins: []string{DefaultSysctlBinary, DefaultPFILCTLBinary, DefaultPFCTLBinary},
		},
		{
			name:      "list redirects",
			responses: []runner.Response{{Stdout: capturedFixture(t, "pfctl-sn.txt")}},
			run: func(a *PFAdapter) error {
				_, err := a.ListRedirects(context.Background(), jailID)
				return err
			},
			want: [][]string{{"-P", "-a", DefaultAnchor + "/" + jailID, "-sn"}},
		},
		{
			name:      "remove redirects",
			responses: []runner.Response{{}},
			run: func(a *PFAdapter) error {
				return a.RemoveRedirects(context.Background(), jailID)
			},
			want: [][]string{{"-a", DefaultAnchor + "/" + jailID, "-F", "all"}},
		},
		{
			name: "prune redirects",
			responses: []runner.Response{
				{Stdout: []byte(DefaultAnchor + "/" + jailID + "\n")},
				{},
			},
			run: func(a *PFAdapter) error {
				return a.PruneRedirects(context.Background(), nil)
			},
			want: [][]string{
				{"-a", DefaultAnchor, "-sA"},
				{"-a", DefaultAnchor + "/" + jailID, "-F", "all"},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := runner.NewFake(testCase.responses...)
			adapter := NewPF(fake).WithExternalInterface("em0")
			if err := testCase.run(adapter); err != nil {
				t.Fatalf("%s error: %v", testCase.name, err)
			}

			calls := fake.Calls()
			if len(calls) != len(testCase.want) {
				t.Fatalf("calls = %+v, want %d", calls, len(testCase.want))
			}
			for i, call := range calls {
				wantBinary := DefaultPFCTLBinary
				if len(testCase.bins) > i {
					wantBinary = testCase.bins[i]
				}
				if call.Name != wantBinary {
					t.Errorf("call %d binary = %q, want %q", i, call.Name, wantBinary)
				}
				if !reflect.DeepEqual(call.Args, testCase.want[i]) {
					t.Errorf("call %d args = %v, want %v", i, call.Args, testCase.want[i])
				}
			}
		})
	}
}
