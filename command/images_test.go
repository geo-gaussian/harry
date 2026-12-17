package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/lifecycle"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubImagesService struct {
	records      []jail.Image
	listErr      error
	removed      []jail.Image
	removeErr    error
	refs         []string
	listCalls    int
	rmiCalls     int
	tagCalls     int
	tagSource    string
	tagTarget    string
	tagged       jail.Image
	tagErr       error
	history      []lifecycle.HistoryEntry
	historyRef   string
	historyErr   error
	historyCalls int
}

func (s *stubImagesService) List(context.Context) ([]jail.Image, error) {
	s.listCalls++
	return append([]jail.Image(nil), s.records...), s.listErr
}

func (s *stubImagesService) RemoveAll(_ context.Context, refs []string) ([]jail.Image, error) {
	s.rmiCalls++
	s.refs = append([]string(nil), refs...)
	return append([]jail.Image(nil), s.removed...), s.removeErr
}

func (s *stubImagesService) Tag(_ context.Context, source, target string) (jail.Image, error) {
	s.tagCalls++
	s.tagSource = source
	s.tagTarget = target
	return s.tagged, s.tagErr
}

func (s *stubImagesService) History(_ context.Context, ref string) ([]lifecycle.HistoryEntry, error) {
	s.historyCalls++
	s.historyRef = ref
	return append([]lifecycle.HistoryEntry(nil), s.history...), s.historyErr
}

func resetImages(t *testing.T) {
	t.Helper()

	oldFactory := imagesFactory
	t.Cleanup(func() {
		imagesFactory = oldFactory
		for _, command := range []*cobra.Command{imagesCommand, imageListCommand, removeImageCommand, imageRemoveCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(nil)
			command.SetErr(nil)
		}
	})
	imagesCommand.SetOut(&bytes.Buffer{})
	removeImageCommand.SetOut(&bytes.Buffer{})
}

func TestImagesAndRmiAreRegistered(t *testing.T) {
	if !hasSubcommand(rootCommand, "images") {
		t.Fatal("images is not registered on the root command")
	}
	if !hasSubcommand(rootCommand, "rmi") {
		t.Fatal("rmi is not registered on the root command")
	}
	if !hasSubcommand(imageCommand, "ls") {
		t.Fatal("ls is not registered on the image command")
	}
	if !hasSubcommand(imageCommand, "rm") {
		t.Fatal("rm is not registered on the image command")
	}
	if imagesCommand.RunE == nil || imageListCommand.RunE == nil {
		t.Error("an image list command has no handler")
	}
	if removeImageCommand.RunE == nil || imageRemoveCommand.RunE == nil {
		t.Error("an image remove command has no handler")
	}
}

func TestImagesPrintsTheTable(t *testing.T) {
	resetImages(t)
	service := &stubImagesService{records: []jail.Image{{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("a", 64),
		SizeBytes:  1024,
	}}}
	imagesFactory = func() (imagesService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	imagesCommand.SetOut(stdout)
	if err := runImages(imagesCommand, nil); err != nil {
		t.Fatalf("runImages error: %v", err)
	}
	for _, want := range []string{"IDENTITY", "freebsd:14.5-RELEASE@sha256:aaaaaaaa", "sha256:aaaaaaaaaaaa", "1.0KB"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout.String())
		}
	}
	if service.listCalls != 1 {
		t.Errorf("listCalls = %d, want 1", service.listCalls)
	}
}

func TestImagesRejectsFlags(t *testing.T) {
	resetImages(t)
	if err := imagesCommand.Flags().Set("format", "{{.ID}}"); err != nil {
		t.Fatalf("set format: %v", err)
	}
	if err := runImages(imagesCommand, nil); err == nil {
		t.Fatal("runImages returned no error")
	}
}

func TestImagesRejectsArguments(t *testing.T) {
	resetImages(t)
	if err := runImages(imagesCommand, []string{"freebsd"}); err == nil {
		t.Fatal("runImages accepted an argument")
	}
}

func TestImagesReportsFactoryFailure(t *testing.T) {
	resetImages(t)
	boom := errors.New("config")
	imagesFactory = func() (imagesService, error) { return nil, boom }

	if err := runImages(imagesCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runImages error = %v, want boom", err)
	}
}

func TestImagesReportsServiceFailure(t *testing.T) {
	resetImages(t)
	boom := errors.New("load")
	imagesFactory = func() (imagesService, error) { return &stubImagesService{listErr: boom}, nil }

	if err := runImages(imagesCommand, nil); !errors.Is(err, boom) {
		t.Fatalf("runImages error = %v, want boom", err)
	}
}

func TestImagesReportsRenderFailure(t *testing.T) {
	resetImages(t)
	imagesFactory = func() (imagesService, error) { return &stubImagesService{}, nil }
	imagesCommand.SetOut(failingWriter{})

	if err := runImages(imagesCommand, nil); err == nil {
		t.Fatal("runImages returned no error")
	}
}

func TestRmiPrintsRemovedImages(t *testing.T) {
	resetImages(t)
	identity := "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64)
	service := &stubImagesService{removed: []jail.Image{{Identity: identity}}}
	imagesFactory = func() (imagesService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	removeImageCommand.SetOut(stdout)
	if err := runRmi(removeImageCommand, []string{"freebsd:14.5-RELEASE"}); err != nil {
		t.Fatalf("runRmi error: %v", err)
	}
	if !strings.Contains(stdout.String(), "freebsd:14.5-RELEASE@sha256:bbbbbbbbbbbb") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if service.rmiCalls != 1 || len(service.refs) != 1 || service.refs[0] != "freebsd:14.5-RELEASE" {
		t.Errorf("calls=%d refs=%v", service.rmiCalls, service.refs)
	}
}

func TestRmiPrintsSuccessesAndReturnsFailures(t *testing.T) {
	resetImages(t)
	boom := errors.New("not found")
	service := &stubImagesService{
		removed:   []jail.Image{{Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("c", 64)}},
		removeErr: boom,
	}
	imagesFactory = func() (imagesService, error) { return service, nil }

	stdout := &bytes.Buffer{}
	removeImageCommand.SetOut(stdout)
	err := runRmi(removeImageCommand, []string{"freebsd:14.5-RELEASE", "freebsd:14.4-RELEASE"})
	if !errors.Is(err, boom) {
		t.Fatalf("runRmi error = %v, want boom", err)
	}
	if !strings.Contains(stdout.String(), "freebsd:14.5-RELEASE@sha256:cccccccccccc") {
		t.Errorf("successful removal was not printed: %q", stdout.String())
	}
}

func TestRmiRejectsFlagsAndEmptyArguments(t *testing.T) {
	resetImages(t)
	if err := removeImageCommand.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set force: %v", err)
	}
	if err := runRmi(removeImageCommand, []string{"freebsd:14.5-RELEASE"}); err == nil {
		t.Fatal("runRmi accepted --force")
	}
	if err := removeImageCommand.Flags().Set("force", "false"); err != nil {
		t.Fatalf("reset force: %v", err)
	}
	removeImageCommand.Flags().Lookup("force").Changed = false
	if err := runRmi(removeImageCommand, nil); err == nil {
		t.Fatal("runRmi accepted no arguments")
	}
}

func TestRmiReportsFactoryFailure(t *testing.T) {
	resetImages(t)
	boom := errors.New("config")
	imagesFactory = func() (imagesService, error) { return nil, boom }

	if err := runRmi(removeImageCommand, []string{"freebsd:14.5-RELEASE"}); !errors.Is(err, boom) {
		t.Fatalf("runRmi error = %v, want boom", err)
	}
}

func TestImagesFactoryBuildsAService(t *testing.T) {
	resetImages(t)

	service, err := imagesFactory()
	if err != nil {
		t.Fatalf("imagesFactory error: %v", err)
	}
	if service == nil {
		t.Fatal("imagesFactory returned nil")
	}
}

func TestImagesFactoryReportsConfigFailure(t *testing.T) {
	resetImages(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "not-a-boolean")

	if _, err := imagesFactory(); err == nil {
		t.Fatal("imagesFactory returned no error")
	}
}
