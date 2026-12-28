package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubPruneService struct {
	report  lifecycle.PruneReport
	err     error
	hook    func(context.Context, lifecycle.PruneOptions) (lifecycle.PruneReport, error)
	options lifecycle.PruneOptions
	calls   int
}

func (s *stubPruneService) Prune(ctx context.Context, options lifecycle.PruneOptions) (lifecycle.PruneReport, error) {
	s.calls++
	s.options = options
	if s.hook != nil {
		return s.hook(ctx, options)
	}
	return s.report, s.err
}

type failingPruneReader struct{ err error }

func (r failingPruneReader) Read([]byte) (int, error) { return 0, r.err }

func resetJailPrune(t *testing.T) {
	t.Helper()
	oldFactory, oldTerminal := pruneFactory, stdinIsTerminal
	t.Cleanup(func() {
		pruneFactory, stdinIsTerminal = oldFactory, oldTerminal
		viper.Reset()
		jailPruneCommand.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = jailPruneCommand.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		jailPruneCommand.SetOut(nil)
		jailPruneCommand.SetErr(nil)
		jailPruneCommand.SetIn(nil)
		jailPruneCommand.SetContext(context.Background())
	})
	jailPruneCommand.Flags().VisitAll(func(flag *pflag.Flag) {
		if flag.Changed {
			_ = jailPruneCommand.Flags().Set(flag.Name, flag.DefValue)
			flag.Changed = false
		}
	})
	jailPruneCommand.SetOut(&bytes.Buffer{})
	jailPruneCommand.SetErr(nil)
	jailPruneCommand.SetIn(nil)
	jailPruneCommand.SetContext(context.Background())
	stdinIsTerminal = func() bool { return false }
}

func TestJailPruneCommandRegistered(t *testing.T) {
	if jailPruneCommand.RunE == nil || !hasFlag(jailPruneCommand, "force") ||
		!hasFlag(jailPruneCommand, "filter") || jailPruneCommand.Args == nil {
		t.Fatal("jail prune command is not fully registered")
	}
}

func TestJailPruneForceRunsAndPrintsRemoved(t *testing.T) {
	resetJailPrune(t)
	service := &stubPruneService{report: lifecycle.PruneReport{Removed: []jail.Jail{
		{ID: "a1b2c3d4e5", Name: "one"}, {ID: "bbbbbbbbbb", Name: "two"},
	}}}
	pruneFactory = func() (pruneService, error) { return service, nil }
	if err := jailPruneCommand.Flags().Set("force", "true"); err != nil {
		t.Fatal(err)
	}
	if err := jailPruneCommand.Flags().Set("filter", "state=stopped"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	jailPruneCommand.SetOut(out)
	if err := runJailPrune(jailPruneCommand, nil); err != nil {
		t.Fatalf("runJailPrune error: %v", err)
	}
	if service.calls != 1 || !service.options.Force || service.options.Filter != "state=stopped" ||
		service.options.Interactive || service.options.Confirm != nil {
		t.Errorf("prune options = %+v calls=%d", service.options, service.calls)
	}
	if out.String() != "a1b2c3d4e5 one\nbbbbbbbbbb two\n" {
		t.Errorf("prune output = %q", out.String())
	}
}

func TestJailPruneValidationAndFactoryErrors(t *testing.T) {
	resetJailPrune(t)
	if err := runJailPrune(jailPruneCommand, []string{"extra"}); err == nil {
		t.Fatal("runJailPrune accepted arguments")
	}
	boom := errors.New("boom")
	pruneFactory = func() (pruneService, error) { return nil, boom }
	if err := runJailPrune(jailPruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetJailPrune(t)
	service := &stubPruneService{err: boom}
	pruneFactory = func() (pruneService, error) { return service, nil }
	if err := runJailPrune(jailPruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
}

func TestJailPruneInteractiveConfirmation(t *testing.T) {
	readBoom := errors.New("read")
	cases := []struct {
		name     string
		input    io.Reader
		cancel   bool
		readErr  error
		want     bool
		wantErr  error
		wantText string
	}{
		{name: "yes", input: bytes.NewBufferString("yes\n"), want: true, wantText: "Remove 1 stopped jail(s)? [y/N]: "},
		{name: "no", input: bytes.NewBufferString("n\n"), want: false, wantText: "Remove 1 stopped jail(s)? [y/N]: "},
		{name: "y eof", input: bytes.NewBufferString(" Y "), want: true, wantText: "Remove 1 stopped jail(s)? [y/N]: "},
		{name: "cancel", input: bytes.NewBufferString(""), cancel: true, want: false, wantErr: context.Canceled},
		{
			name:     "read error",
			input:    failingPruneReader{err: readBoom},
			want:     false,
			wantErr:  readBoom,
			wantText: "reading confirmation",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetJailPrune(t)
			stdinIsTerminal = func() bool { return true }
			out := &bytes.Buffer{}
			jailPruneCommand.SetOut(out)
			if testCase.input != nil {
				jailPruneCommand.SetIn(testCase.input)
			}
			ctx := context.Background()
			if testCase.cancel {
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelCtx
				jailPruneCommand.SetContext(ctx)
			}
			service := &stubPruneService{
				hook: func(callCtx context.Context, options lifecycle.PruneOptions) (lifecycle.PruneReport, error) {
					if options.Confirm == nil {
						return lifecycle.PruneReport{}, errors.New("missing confirm")
					}
					ok, err := options.Confirm(callCtx, []jail.Jail{{ID: "a1b2c3d4e5", Name: "demo"}})
					if err != nil {
						return lifecycle.PruneReport{}, err
					}
					if ok != testCase.want {
						t.Errorf("confirm = %v, want %v", ok, testCase.want)
					}
					if ok {
						return lifecycle.PruneReport{Removed: []jail.Jail{{ID: "a1b2c3d4e5", Name: "demo"}}}, nil
					}
					return lifecycle.PruneReport{}, nil
				},
			}
			pruneFactory = func() (pruneService, error) { return service, nil }
			err := runJailPrune(jailPruneCommand, nil)
			if testCase.wantErr != nil && !errors.Is(err, testCase.wantErr) {
				t.Fatalf("runJailPrune error = %v, want %v", err, testCase.wantErr)
			}
			if testCase.wantErr == nil && err != nil {
				t.Fatalf("runJailPrune error: %v", err)
			}
			output := out.String()
			if testCase.wantErr == nil && testCase.wantText != "" && !strings.Contains(output, testCase.wantText) {
				t.Errorf("stdout = %q, want %q", output, testCase.wantText)
			}
			if testCase.wantErr != nil && testCase.wantText != "" && !strings.Contains(err.Error(), testCase.wantText) {
				t.Errorf("error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

func TestJailPruneNonInteractivePassesOptions(t *testing.T) {
	resetJailPrune(t)
	stdinIsTerminal = func() bool { return false }
	service := &stubPruneService{}
	pruneFactory = func() (pruneService, error) { return service, nil }
	if err := runJailPrune(jailPruneCommand, nil); err != nil {
		t.Fatalf("runJailPrune error: %v", err)
	}
	if service.options.Confirm != nil || service.options.Interactive {
		t.Errorf("non-interactive options = %+v", service.options)
	}
}

func TestPruneFactoryBuildsAService(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := pruneFactory()
	if err != nil || service == nil {
		t.Fatalf("pruneFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := pruneFactory(); err == nil {
		t.Fatal("pruneFactory accepted invalid configuration")
	}
}
