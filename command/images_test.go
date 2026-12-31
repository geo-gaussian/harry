package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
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

func TestImagesRejectsUnsupportedFlags(t *testing.T) {
	resetImages(t)
	if err := imagesCommand.Flags().Set("no-trunc", "true"); err != nil {
		t.Fatalf("set no-trunc: %v", err)
	}
	if err := runImages(imagesCommand, nil); err == nil {
		t.Fatal("runImages accepted --no-trunc")
	}
	for _, name := range []string{"all", "digests", "filter"} {
		resetImages(t)
		if name == "filter" {
			if err := imagesCommand.Flags().Set(name, "x"); err != nil {
				t.Fatal(err)
			}
		} else if err := imagesCommand.Flags().Set(name, "true"); err != nil {
			t.Fatal(err)
		}
		if err := runImages(imagesCommand, nil); err == nil {
			t.Fatalf("runImages accepted --%s", name)
		}
	}
}

func TestImagesStructuredFormatsQuietAndRedaction(t *testing.T) {
	resetImages(t)
	record := jail.Image{
		Identity: "demo:latest@sha256:" + strings.Repeat("a", 64), Repository: "demo", Tag: "latest",
		Digest: "sha256:" + strings.Repeat("a", 64), Kind: jail.ImageBuilt, BaseImage: "base:latest",
		Layers: []string{"sha256:" + strings.Repeat("b", 64)}, SizeBytes: 2048,
		Architecture: "amd64", Release: "14.5-RELEASE", SourceURL: "https://example.invalid/base",
		Checksum: "sha256:" + strings.Repeat("c", 64), CreatedAt: time.Now().UTC().Add(-time.Hour),
		Config: jail.ImageConfig{
			Env: map[string]string{"SECRET": "do-not-print"}, Expose: []string{"80/tcp"},
			WorkDir: "/app", User: "app", Shell: []string{"/bin/sh"},
			Entrypoint: &jail.CommandSpec{Form: jail.CommandExec, Args: []string{"/app"}},
			Cmd:        &jail.CommandSpec{Form: jail.CommandShell, Command: "serve"},
			Labels:     map[string]string{"role": "web"}, Maintainer: "Ops <ops@example.invalid>",
			StopSignal: "SIGTERM", Healthcheck: &jail.Healthcheck{Form: jail.CommandShell, Command: "true",
				Interval: "30s", Timeout: "5s", StartPeriod: "0s", Retries: 3},
			Volumes: []string{"/data"},
		},
		Labels: map[string]string{"legacy": "yes"},
	}
	service := &stubImagesService{records: []jail.Image{record}}
	imagesFactory = func() (imagesService, error) { return service, nil }
	newCommand := func() *cobra.Command {
		command := &cobra.Command{Use: "images"}
		addImageListFlags(command)
		return command
	}

	formats := []struct {
		flag  string
		check func(t *testing.T, output string)
	}{
		{flag: "json", check: func(t *testing.T, output string) {
			if strings.Contains(output, "do-not-print") {
				t.Fatalf("image JSON leaked secret: %s", output)
			}
			var decoded []map[string]any
			if err := json.Unmarshal([]byte(output), &decoded); err != nil {
				t.Fatalf("decode image JSON: %v\n%s", err, output)
			}
			config := decoded[0]["config"].(map[string]any)
			if decoded[0]["identity"] != record.Identity || decoded[0]["kind"] != "built" ||
				config["env"].(map[string]any)["SECRET"] != "***" ||
				config["labels"].(map[string]any)["role"] != "web" ||
				config["maintainer"] != "Ops <ops@example.invalid>" ||
				config["stop_signal"] != "SIGTERM" ||
				config["healthcheck_cleared"] != false ||
				config["healthcheck"].(map[string]any)["interval"] != "30s" ||
				config["healthcheck"].(map[string]any)["timeout"] != "5s" ||
				config["healthcheck"].(map[string]any)["start_period"] != "0s" ||
				config["healthcheck"].(map[string]any)["retries"].(float64) != 3 ||
				config["volumes"].([]any)[0] != "/data" {
				t.Fatalf("image JSON = %s", output)
			}
			if len(decoded[0]["layers"].([]any)) != 1 || len(config["expose"].([]any)) != 1 ||
				len(config["shell"].([]any)) != 1 {
				t.Fatalf("image JSON lists = %s", output)
			}
		}},
		{flag: "{{.identity}} {{.config.workdir}} {{.config.env.SECRET}}", check: func(t *testing.T, output string) {
			want := record.Identity + " /app ***\n"
			if output != want {
				t.Fatalf("image template = %q, want %q", output, want)
			}
		}},
		{flag: "{{.config.stop_signal}} {{.config.healthcheck.form}} {{.config.healthcheck.retries}} {{.config.volumes}}",
			check: func(t *testing.T, output string) {
				want := "SIGTERM shell 3 [/data]\n"
				if output != want {
					t.Fatalf("image directive template = %q, want %q", output, want)
				}
			}},
	}
	for _, testCase := range formats {
		command := newCommand()
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := command.Flags().Set("format", testCase.flag); err != nil {
			t.Fatal(err)
		}
		if err := runImages(command, nil); err != nil {
			t.Fatalf("images format %q error: %v", testCase.flag, err)
		}
		testCase.check(t, out.String())
	}

	quietCommand := newCommand()
	quiet := &bytes.Buffer{}
	quietCommand.SetOut(quiet)
	if err := quietCommand.Flags().Set("quiet", "true"); err != nil {
		t.Fatal(err)
	}
	if err := runImages(quietCommand, nil); err != nil || quiet.String() != record.Identity+"\n" {
		t.Fatalf("images quiet err=%v out=%q", err, quiet.String())
	}
	quietJSONCommand := newCommand()
	quietJSON := &bytes.Buffer{}
	quietJSONCommand.SetOut(quietJSON)
	_ = quietJSONCommand.Flags().Set("quiet", "true")
	_ = quietJSONCommand.Flags().Set("format", "json")
	if err := runImages(quietJSONCommand, nil); err != nil ||
		!strings.Contains(quietJSON.String(), `"identity":"`+record.Identity+`"`) {
		t.Fatalf("images quiet JSON err=%v out=%q", err, quietJSON.String())
	}

	calls := 0
	imagesFactory = func() (imagesService, error) { calls++; return service, nil }
	invalidCommand := newCommand()
	_ = invalidCommand.Flags().Set("format", "{{")
	if err := runImages(invalidCommand, nil); err == nil || calls != 0 {
		t.Fatalf("invalid format error=%v calls=%d", err, calls)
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

func TestImagesFactoryReportsHelperErrors(t *testing.T) {
	resetImages(t)
	oldClient, oldZFS, oldJail := newHelperClient, newImagesZFSClient, newImagesJailClient
	t.Cleanup(func() {
		newHelperClient, newImagesZFSClient, newImagesJailClient = oldClient, oldZFS, oldJail
	})
	boom := errors.New("helper")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := imagesFactory(); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newImagesZFSClient = func(*helper.Client) (*helper.ClientZFS, error) { return nil, boom }
	if _, err := imagesFactory(); !errors.Is(err, boom) {
		t.Fatalf("zfs client error = %v", err)
	}
	newImagesZFSClient = oldZFS
	newImagesJailClient = func(*helper.Client) (*helper.ClientJail, error) { return nil, boom }
	if _, err := imagesFactory(); !errors.Is(err, boom) {
		t.Fatalf("jail client error = %v", err)
	}
}
