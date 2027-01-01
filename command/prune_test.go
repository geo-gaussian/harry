package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubImagePruneService struct {
	report  lifecycle.ImagePruneReport
	err     error
	hook    func(context.Context, lifecycle.ImagePruneOptions) (lifecycle.ImagePruneReport, error)
	options lifecycle.ImagePruneOptions
	calls   int
}

func (s *stubImagePruneService) Prune(
	ctx context.Context,
	options lifecycle.ImagePruneOptions,
) (lifecycle.ImagePruneReport, error) {
	s.calls++
	s.options = options
	if s.hook != nil {
		return s.hook(ctx, options)
	}
	return s.report, s.err
}

type stubSystemPruneService struct {
	report  observe.PruneReport
	err     error
	hook    func(context.Context, observe.PruneOptions) (observe.PruneReport, error)
	options observe.PruneOptions
	calls   int
}

func (s *stubSystemPruneService) Prune(ctx context.Context, options observe.PruneOptions) (observe.PruneReport, error) {
	s.calls++
	s.options = options
	if s.hook != nil {
		return s.hook(ctx, options)
	}
	return s.report, s.err
}

type pruneFailAfterWriter struct {
	remaining int
}

func (w *pruneFailAfterWriter) Write(data []byte) (int, error) {
	if w.remaining <= 0 {
		return 0, errors.New("write failed")
	}
	w.remaining--
	return len(data), nil
}

func resetPruneCommands(t *testing.T) {
	t.Helper()
	oldImageFactory, oldSystemFactory, oldTerminal := imagePruneFactory, systemPruneFactory, stdinIsTerminal
	t.Cleanup(func() {
		imagePruneFactory, systemPruneFactory, stdinIsTerminal = oldImageFactory, oldSystemFactory, oldTerminal
		for _, command := range []*cobra.Command{imagePruneCommand, systemPruneCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
			command.SetIn(nil)
			command.SetContext(context.Background())
		}
	})
	for _, command := range []*cobra.Command{imagePruneCommand, systemPruneCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
		command.SetErr(nil)
		command.SetIn(nil)
		command.SetContext(context.Background())
	}
	stdinIsTerminal = func() bool { return false }
}

func TestPruneCommandsRegistered(t *testing.T) {
	if imagePruneCommand.RunE == nil || imagePruneCommand.Args == nil || systemPruneCommand.RunE == nil ||
		systemPruneCommand.Args == nil {
		t.Fatal("prune command handler or argument validation is missing")
	}
}

func TestImagePruneForceOptionsOutputAndErrors(t *testing.T) {
	resetPruneCommands(t)
	identityA := "demo:latest@sha256:" + strings.Repeat("a", 64)
	identityB := "other:latest"
	service := &stubImagePruneService{report: lifecycle.ImagePruneReport{
		Removed:        []jail.Image{{Identity: identityA}, {Identity: identityB}},
		ReclaimedBytes: 2048,
	}}
	imagePruneFactory = func() (imagePruneService, error) { return service, nil }
	for flag, value := range map[string]string{"all": "true", "filter": "until=24h", "force": "true"} {
		if err := imagePruneCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	out := &bytes.Buffer{}
	imagePruneCommand.SetOut(out)
	if err := runImagePrune(imagePruneCommand, nil); err != nil {
		t.Fatalf("runImagePrune error: %v", err)
	}
	want := "image demo:latest@sha256:aaaaaaaaaaaa\nimage other:latest\nReclaimed 2.0KB\n"
	if out.String() != want || service.calls != 1 || !service.options.All || !service.options.Force ||
		service.options.Filter != "until=24h" || service.options.Interactive || service.options.Confirm != nil {
		t.Fatalf("output=%q options=%+v calls=%d", out.String(), service.options, service.calls)
	}

	boom := errors.New("boom")
	service.err = boom
	imagePruneCommand.SetOut(&bytes.Buffer{})
	if err := runImagePrune(imagePruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	for _, remaining := range []int{0, 2} {
		service.err = nil
		imagePruneCommand.SetOut(&pruneFailAfterWriter{remaining: remaining})
		if err := runImagePrune(imagePruneCommand, nil); err == nil ||
			!strings.Contains(err.Error(), "image prune: writing output") {
			t.Fatalf("writer remaining=%d error = %v", remaining, err)
		}
	}
	service.err = boom
	imagePruneCommand.SetOut(failingWriter{})
	if err := runImagePrune(imagePruneCommand, nil); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "image prune: writing output") {
		t.Fatalf("joined writer error = %v", err)
	}
}

func TestImagePruneValidationFactoryAndNonInteractive(t *testing.T) {
	resetPruneCommands(t)
	calls := 0
	imagePruneFactory = func() (imagePruneService, error) {
		calls++
		return &stubImagePruneService{}, nil
	}
	if err := runImagePrune(imagePruneCommand, []string{"extra"}); err == nil || calls != 0 {
		t.Fatalf("extra args error=%v calls=%d", err, calls)
	}
	boom := errors.New("boom")
	imagePruneFactory = func() (imagePruneService, error) { return nil, boom }
	if err := runImagePrune(imagePruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	service := &stubImagePruneService{}
	imagePruneFactory = func() (imagePruneService, error) { return service, nil }
	imagePruneCommand.SetOut(&bytes.Buffer{})
	if err := runImagePrune(imagePruneCommand, nil); err != nil {
		t.Fatalf("non-interactive error = %v", err)
	}
	if service.options.Confirm != nil || service.options.Interactive {
		t.Fatalf("non-interactive options = %+v", service.options)
	}
}

func TestImagePruneInteractiveConfirmation(t *testing.T) {
	cases := []struct {
		name    string
		input   io.Reader
		cancel  bool
		want    bool
		wantErr string
	}{
		{name: "yes", input: bytes.NewBufferString("yes\n"), want: true},
		{name: "no", input: bytes.NewBufferString("n\n"), want: false},
		{name: "y eof", input: bytes.NewBufferString(" Y "), want: true},
		{name: "cancel", cancel: true, wantErr: "canceled"},
		{name: "read error", input: failingPruneReader{err: errors.New("read")}, wantErr: "reading confirmation"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetPruneCommands(t)
			stdinIsTerminal = func() bool { return true }
			out := &bytes.Buffer{}
			imagePruneCommand.SetOut(out)
			if testCase.input != nil {
				imagePruneCommand.SetIn(testCase.input)
			}
			ctx := context.Background()
			if testCase.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				imagePruneCommand.SetContext(ctx)
			}
			service := &stubImagePruneService{
				hook: func(callCtx context.Context, options lifecycle.ImagePruneOptions) (lifecycle.ImagePruneReport, error) {
					if options.Confirm == nil {
						return lifecycle.ImagePruneReport{}, errors.New("missing confirm")
					}
					ok, err := options.Confirm(callCtx, []jail.Image{{Identity: "demo:latest"}})
					if testCase.wantErr != "" {
						if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
							t.Fatalf("confirm error = %v, want %q", err, testCase.wantErr)
						}
						return lifecycle.ImagePruneReport{}, err
					}
					if err != nil || ok != testCase.want {
						t.Fatalf("confirm = %v, %v; want %v", ok, err, testCase.want)
					}
					return lifecycle.ImagePruneReport{}, nil
				},
			}
			imagePruneFactory = func() (imagePruneService, error) { return service, nil }
			err := runImagePrune(imagePruneCommand, nil)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("error = %v, want %q", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("runImagePrune error: %v", err)
			}
			wantPrompt := "Remove 1 unused image(s)? [y/N]: "
			if !strings.Contains(out.String(), wantPrompt) {
				t.Errorf("prompt = %q, want %q", out.String(), wantPrompt)
			}
		})
	}
}

func TestImagePruneFactoryDefault(t *testing.T) {
	oldImages := imagesFactory
	t.Cleanup(func() {
		imagesFactory = oldImages
		viper.Reset()
	})
	viper.Reset()
	service, err := imagePruneFactory()
	if err != nil || service == nil {
		t.Fatalf("imagePruneFactory = %v, %v", service, err)
	}
	boom := errors.New("boom")
	imagesFactory = func() (imagesService, error) { return nil, boom }
	if _, err := imagePruneFactory(); !errors.Is(err, boom) {
		t.Fatalf("images factory error = %v", err)
	}
	imagesFactory = func() (imagesService, error) { return &stubImagesService{}, nil }
	if _, err := imagePruneFactory(); err == nil || !strings.Contains(err.Error(), "does not support prune") {
		t.Fatalf("unsupported images service error = %v", err)
	}
}

func TestSystemPruneForceOptionsOutputAndErrors(t *testing.T) {
	resetPruneCommands(t)
	identity := "demo:latest@sha256:" + strings.Repeat("a", 64)
	report := observe.PruneReport{
		Images:         []jail.Image{{Identity: identity}},
		Volumes:        []jail.Volume{{Name: "alpha"}},
		Jails:          []jail.Jail{{ID: "a1b2c3d4e5", Name: "old"}},
		ReclaimedBytes: 3072, ReclaimedKnown: true,
	}
	service := &stubSystemPruneService{report: report}
	systemPruneFactory = func() (systemPruneService, error) { return service, nil }
	for flag, value := range map[string]string{
		"all": "true", "filter": "label=env=dev", "force": "true", "volumes": "true",
	} {
		if err := systemPruneCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	out := &bytes.Buffer{}
	systemPruneCommand.SetOut(out)
	if err := runSystemPrune(systemPruneCommand, nil); err != nil {
		t.Fatalf("runSystemPrune error: %v", err)
	}
	want := "image demo:latest@sha256:aaaaaaaaaaaa\nvolume alpha\njail a1b2c3d4e5 old\nReclaimed 3.0KB\n"
	if out.String() != want || service.calls != 1 || !service.options.All || !service.options.Volumes ||
		!service.options.Force || service.options.Filter != "label=env=dev" ||
		service.options.Interactive || service.options.Confirm != nil {
		t.Fatalf("output=%q options=%+v calls=%d", out.String(), service.options, service.calls)
	}

	boom := errors.New("boom")
	service.err = boom
	systemPruneCommand.SetOut(&bytes.Buffer{})
	if err := runSystemPrune(systemPruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	service.err = nil
	service.report = observe.PruneReport{
		Images: []jail.Image{{Identity: identity}}, Volumes: []jail.Volume{{Name: "alpha"}},
		Jails: []jail.Jail{{ID: "a1b2c3d4e5", Name: "old"}},
	}
	systemPruneCommand.SetOut(&bytes.Buffer{})
	if err := runSystemPrune(systemPruneCommand, nil); err != nil {
		t.Fatalf("unavailable report error: %v", err)
	}
	unavailable := &bytes.Buffer{}
	systemPruneCommand.SetOut(unavailable)
	if err := runSystemPrune(systemPruneCommand, nil); err != nil ||
		!strings.HasSuffix(unavailable.String(), "Reclaimed unavailable\n") {
		t.Fatalf("unavailable output=%q err=%v", unavailable.String(), err)
	}
	service.report = observe.PruneReport{}
	empty := &bytes.Buffer{}
	systemPruneCommand.SetOut(empty)
	if err := runSystemPrune(systemPruneCommand, nil); err != nil || empty.Len() != 0 {
		t.Fatalf("empty output=%q err=%v", empty.String(), err)
	}
	for _, remaining := range []int{0, 1, 2, 3} {
		service.report = report
		systemPruneCommand.SetOut(&pruneFailAfterWriter{remaining: remaining})
		if err := runSystemPrune(systemPruneCommand, nil); err == nil ||
			!strings.Contains(err.Error(), "system prune: writing output") {
			t.Fatalf("writer remaining=%d error = %v", remaining, err)
		}
	}
	service.report = observe.PruneReport{
		Images: []jail.Image{{Identity: identity}}, ReclaimedKnown: false,
	}
	systemPruneCommand.SetOut(&pruneFailAfterWriter{remaining: 1})
	if err := runSystemPrune(systemPruneCommand, nil); err == nil ||
		!strings.Contains(err.Error(), "system prune: writing output") {
		t.Fatalf("unavailable writer error = %v", err)
	}
	service.report = report
	service.err = boom
	systemPruneCommand.SetOut(failingWriter{})
	if err := runSystemPrune(systemPruneCommand, nil); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "system prune: writing output") {
		t.Fatalf("joined system writer error = %v", err)
	}
}

func TestSystemPruneValidationFactoryAndNonInteractive(t *testing.T) {
	resetPruneCommands(t)
	calls := 0
	systemPruneFactory = func() (systemPruneService, error) {
		calls++
		return &stubSystemPruneService{}, nil
	}
	if err := runSystemPrune(systemPruneCommand, []string{"extra"}); err == nil || calls != 0 {
		t.Fatalf("extra args error=%v calls=%d", err, calls)
	}
	boom := errors.New("boom")
	systemPruneFactory = func() (systemPruneService, error) { return nil, boom }
	if err := runSystemPrune(systemPruneCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	service := &stubSystemPruneService{}
	systemPruneFactory = func() (systemPruneService, error) { return service, nil }
	systemPruneCommand.SetOut(&bytes.Buffer{})
	if err := runSystemPrune(systemPruneCommand, nil); err != nil {
		t.Fatalf("non-interactive error = %v", err)
	}
	if service.options.Confirm != nil || service.options.Interactive {
		t.Fatalf("non-interactive options = %+v", service.options)
	}
}

func TestSystemPruneInteractiveConfirmation(t *testing.T) {
	cases := []struct {
		name    string
		input   io.Reader
		cancel  bool
		want    bool
		wantErr string
	}{
		{name: "yes", input: bytes.NewBufferString("yes\n"), want: true},
		{name: "no", input: bytes.NewBufferString("no\n"), want: false},
		{name: "cancel", cancel: true, wantErr: "canceled"},
		{name: "read error", input: failingPruneReader{err: errors.New("read")}, wantErr: "reading confirmation"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetPruneCommands(t)
			stdinIsTerminal = func() bool { return true }
			out := &bytes.Buffer{}
			systemPruneCommand.SetOut(out)
			if testCase.input != nil {
				systemPruneCommand.SetIn(testCase.input)
			}
			ctx := context.Background()
			if testCase.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				systemPruneCommand.SetContext(ctx)
			}
			service := &stubSystemPruneService{
				hook: func(callCtx context.Context, options observe.PruneOptions) (observe.PruneReport, error) {
					if options.Confirm == nil {
						return observe.PruneReport{}, errors.New("missing confirm")
					}
					targets := []observe.PruneTarget{
						{Kind: observe.PruneKindImage, Name: "demo:latest"},
						{Kind: observe.PruneKindJail, Name: "old"},
						{Kind: observe.PruneKindVolume, Name: "alpha"},
					}
					ok, err := options.Confirm(callCtx, targets)
					if testCase.wantErr != "" {
						if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
							t.Fatalf("confirm error = %v, want %q", err, testCase.wantErr)
						}
						return observe.PruneReport{}, err
					}
					if err != nil || ok != testCase.want {
						t.Fatalf("confirm = %v, %v; want %v", ok, err, testCase.want)
					}
					return observe.PruneReport{}, nil
				},
			}
			systemPruneFactory = func() (systemPruneService, error) { return service, nil }
			err := runSystemPrune(systemPruneCommand, nil)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("error = %v, want %q", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("runSystemPrune error: %v", err)
			}
			wantPrompt := "Remove 3 resource(s) (1 image(s), 1 jail(s), 1 volume(s))? [y/N]: "
			if !strings.Contains(out.String(), wantPrompt) {
				t.Errorf("prompt = %q, want %q", out.String(), wantPrompt)
			}
		})
	}
}

func TestSystemPruneFactoryDefault(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := systemPruneFactory()
	if err != nil || service == nil {
		t.Fatalf("systemPruneFactory = %v, %v", service, err)
	}
	viper.Set("zfs.enabled", "not-a-boolean")
	if _, err := systemPruneFactory(); err == nil {
		t.Fatal("systemPruneFactory accepted invalid config")
	}
}

func TestSystemPruneFactoryHelperErrors(t *testing.T) {
	resetLifecycleHelperSeams(t)
	oldObserve := newSystemPruneObserveClient
	t.Cleanup(func() { newSystemPruneObserveClient = oldObserve; viper.Reset() })
	viper.Reset()
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := systemPruneFactory(); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newSystemPruneObserveClient = func(*helper.Client, state.Store, string) (*helper.ClientObserve, error) {
		return nil, boom
	}
	if _, err := systemPruneFactory(); !errors.Is(err, boom) {
		t.Fatalf("observe client error = %v", err)
	}
}
