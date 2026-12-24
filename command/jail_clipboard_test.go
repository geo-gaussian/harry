package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubCopyService struct {
	src, dst string
	options  lifecycle.CopyOptions
	err      error
	calls    int
}

func (s *stubCopyService) Copy(_ context.Context, src, dst string, options lifecycle.CopyOptions) error {
	s.calls++
	s.src, s.dst, s.options = src, dst, options
	return s.err
}

type stubAttachService struct {
	ref     string
	options lifecycle.AttachOptions
	err     error
	calls   int
}

func (s *stubAttachService) Attach(_ context.Context, ref string, options lifecycle.AttachOptions) error {
	s.calls++
	s.ref, s.options = ref, options
	return s.err
}

type stubTopService struct {
	ref    string
	args   []string
	output string
	err    error
	calls  int
}

func (s *stubTopService) Top(_ context.Context, ref string, args []string, w io.Writer) error {
	s.calls++
	s.ref, s.args = ref, append([]string(nil), args...)
	if s.output != "" && w != nil {
		_, _ = io.WriteString(w, s.output)
	}
	return s.err
}

func resetClipboardCommands(t *testing.T) {
	t.Helper()
	oldCopy, oldAttach, oldTop := copyFactory, attachFactory, topFactory
	oldReconcile := reconcileFactory
	t.Cleanup(func() {
		copyFactory, attachFactory, topFactory = oldCopy, oldAttach, oldTop
		reconcileFactory = oldReconcile
		viper.Reset()
		for _, command := range []*cobra.Command{
			jailCopyCommand, copyCommand, jailAttachCommand, attachCommand,
			jailTopCommand, topCommand,
		} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
			command.SetIn(nil)
		}
	})
	for _, command := range []*cobra.Command{
		jailCopyCommand, copyCommand, jailAttachCommand, attachCommand,
		jailTopCommand, topCommand,
	} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
		command.SetErr(nil)
		command.SetIn(nil)
	}
}

func TestCopyCommandHandler(t *testing.T) {
	resetClipboardCommands(t)
	service := &stubCopyService{}
	copyFactory = func() (copyService, error) { return service, nil }
	for flag, value := range map[string]string{"archive": "true", "follow-link": "true", "quiet": "true"} {
		if err := jailCopyCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	input := bytes.NewBufferString("input")
	jailCopyCommand.SetIn(input)
	out := &bytes.Buffer{}
	jailCopyCommand.SetOut(out)
	if err := runCopy(jailCopyCommand, []string{"demo:/a", "/tmp/b"}); err != nil {
		t.Fatalf("runCopy error: %v", err)
	}
	if service.calls != 1 || service.src != "demo:/a" || service.dst != "/tmp/b" ||
		!service.options.Archive || !service.options.FollowLink || !service.options.Quiet ||
		service.options.Stdin != input || service.options.Stdout != out {
		t.Errorf("copy service call = %+v", service)
	}
	if err := runCopy(jailCopyCommand, []string{"only-one"}); err == nil {
		t.Fatal("runCopy accepted one argument")
	}
	boom := errors.New("boom")
	service.err = boom
	if err := runCopy(copyCommand, []string{"demo:/a", "/tmp/b"}); !errors.Is(err, boom) {
		t.Fatalf("copy service error = %v", err)
	}
	copyFactory = func() (copyService, error) { return nil, boom }
	if err := runCopy(copyCommand, []string{"demo:/a", "/tmp/b"}); !errors.Is(err, boom) {
		t.Fatalf("copy factory error = %v", err)
	}
}

func TestAttachCommandHandler(t *testing.T) {
	resetClipboardCommands(t)
	service := &stubAttachService{}
	attachFactory = func() (attachService, error) { return service, nil }
	if !hasFlag(jailAttachCommand, "sig-proxy") || attachCommand.Flags().Lookup("sig-proxy").DefValue != "true" {
		t.Fatal("attach sig-proxy default is not true")
	}
	if err := runAttach(jailAttachCommand, []string{"demo"}); err != nil {
		t.Fatalf("runAttach default error: %v", err)
	}
	if service.calls != 1 || service.ref != "demo" || !service.options.SigProxy || service.options.NoStdin || service.options.DetachKeys != "" {
		t.Errorf("default attach call = %+v", service)
	}
	for flag, value := range map[string]string{"detach-keys": "ctrl-p", "no-stdin": "true", "sig-proxy": "false"} {
		if err := attachCommand.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := runAttach(attachCommand, []string{"demo"}); err != nil {
		t.Fatalf("runAttach flags error: %v", err)
	}
	if service.options.DetachKeys != "ctrl-p" || !service.options.NoStdin || service.options.SigProxy {
		t.Errorf("attach options = %+v", service.options)
	}
	if err := runAttach(jailAttachCommand, nil); err == nil {
		t.Fatal("runAttach accepted no jail")
	}
	if err := runAttach(jailAttachCommand, []string{"a", "b"}); err == nil {
		t.Fatal("runAttach accepted two jails")
	}
	boom := errors.New("boom")
	service.err = boom
	if err := runAttach(jailAttachCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("attach service error = %v", err)
	}
	attachFactory = func() (attachService, error) { return nil, boom }
	if err := runAttach(jailAttachCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("attach factory error = %v", err)
	}
}

func TestTopCommandHandler(t *testing.T) {
	resetClipboardCommands(t)
	service := &stubTopService{output: "PID COMMAND\n1 sleep\n"}
	topFactory = func() (topService, error) { return service, nil }
	out := &bytes.Buffer{}
	jailTopCommand.SetOut(out)
	if err := runTop(jailTopCommand, []string{"demo", "-ax", "-o", "pid"}); err != nil {
		t.Fatalf("runTop error: %v", err)
	}
	if service.calls != 1 || service.ref != "demo" || strings.Join(service.args, " ") != "-ax -o pid" ||
		out.String() != "PID COMMAND\n1 sleep\n" {
		t.Errorf("top call args=%v out=%q", service.args, out.String())
	}
	if err := jailTopCommand.ParseFlags([]string{"demo", "-o", "pid,args"}); err != nil {
		t.Fatalf("top ParseFlags error: %v", err)
	}
	if got := jailTopCommand.Flags().Args(); strings.Join(got, " ") != "demo -o pid,args" {
		t.Errorf("top flags args = %v", got)
	}
	resetClipboardCommands(t)
	service = &stubTopService{}
	topFactory = func() (topService, error) { return service, nil }
	if err := topCommand.ParseFlags([]string{"demo", "-ax"}); err != nil {
		t.Fatalf("shorthand ParseFlags error: %v", err)
	}
	if got := topCommand.Flags().Args(); strings.Join(got, " ") != "demo -ax" {
		t.Errorf("shorthand flags args = %v", got)
	}
	if err := runTop(jailTopCommand, nil); err == nil {
		t.Fatal("runTop accepted no jail")
	}
	boom := errors.New("boom")
	service.err = boom
	if err := runTop(topCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("top service error = %v", err)
	}
	topFactory = func() (topService, error) { return nil, boom }
	if err := runTop(topCommand, []string{"demo"}); !errors.Is(err, boom) {
		t.Fatalf("top factory error = %v", err)
	}
}

func TestClipboardFactories(t *testing.T) {
	resetClipboardCommands(t)
	oldReconcile := reconcileFactory
	t.Cleanup(func() { reconcileFactory = oldReconcile; viper.Reset() })
	viper.Reset()
	reconcileFactory = func() (reconcileService, error) { return &stubReconciler{}, nil }
	if service, err := copyFactory(); err != nil || service == nil {
		t.Fatalf("copyFactory = %v, %v", service, err)
	}
	if service, err := attachFactory(); err != nil || service == nil {
		t.Fatalf("attachFactory = %v, %v", service, err)
	}
	if service, err := topFactory(); err != nil || service == nil {
		t.Fatalf("topFactory = %v, %v", service, err)
	}
	viper.Set("stop", "invalid")
	if _, err := copyFactory(); err == nil {
		t.Fatal("copyFactory accepted invalid configuration")
	}
	viper.Reset()
	boom := errors.New("boom")
	reconcileFactory = func() (reconcileService, error) { return nil, boom }
	if _, err := copyFactory(); !errors.Is(err, boom) {
		t.Fatalf("copyFactory reconcile error = %v", err)
	}
}
