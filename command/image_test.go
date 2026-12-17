package command

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/spf13/cobra"
)

func TestImageCommandUse(t *testing.T) {
	if imageCommand.Use != "image" {
		t.Errorf("imageCommand.Use = %q, want 'image'", imageCommand.Use)
	}
}

func TestImageCommandHasImgAlias(t *testing.T) {
	if !hasAlias(imageCommand, "img") {
		t.Error("alias 'img' not found in imageCommand.Aliases")
	}
}

func TestImageSubcommands(t *testing.T) {
	for _, name := range []string{
		"build", "history", "import", "inspect", "load",
		"ls", "prune", "pull", "push", "rm", "save", "tag",
	} {
		if !hasSubcommand(imageCommand, name) {
			t.Errorf("subcommand %q not found on imageCommand", name)
		}
	}
}

func TestImageListAliases(t *testing.T) {
	if !hasAlias(imageListCommand, "list") {
		t.Error("alias 'list' not found in imageListCommand.Aliases")
	}
}

func TestImageRemoveAliases(t *testing.T) {
	if !hasAlias(imageRemoveCommand, "remove") {
		t.Error("alias 'remove' not found in imageRemoveCommand.Aliases")
	}
}

func TestImageBuildFlags(t *testing.T) {
	for _, flag := range []string{"file", "tag", "no-cache", "build-arg", "platform", "pull", "quiet", "target"} {
		if !hasFlag(imageBuildCommand, flag) {
			t.Errorf("flag --%s not registered on imageBuildCommand", flag)
		}
	}
}

func TestImageListFlags(t *testing.T) {
	for _, flag := range []string{"all", "digests", "filter", "format", "no-trunc", "quiet"} {
		if !hasFlag(imageListCommand, flag) {
			t.Errorf("flag --%s not registered on imageListCommand", flag)
		}
	}
}

func TestImagePullFlags(t *testing.T) {
	for _, flag := range []string{"all-tags", "disable-content-trust", "platform", "quiet"} {
		if !hasFlag(imagePullCommand, flag) {
			t.Errorf("flag --%s not registered on imagePullCommand", flag)
		}
	}
}

func TestImagePushFlags(t *testing.T) {
	for _, flag := range []string{"all-tags", "disable-content-trust", "quiet"} {
		if !hasFlag(imagePushCommand, flag) {
			t.Errorf("flag --%s not registered on imagePushCommand", flag)
		}
	}
}

func TestImageRemoveFlags(t *testing.T) {
	for _, flag := range []string{"force", "no-prune"} {
		if !hasFlag(imageRemoveCommand, flag) {
			t.Errorf("flag --%s not registered on imageRemoveCommand", flag)
		}
	}
}

func TestImageSaveFlags(t *testing.T) {
	if !hasFlag(imageSaveCommand, "output") {
		t.Error("flag --output not registered on imageSaveCommand")
	}
}

func TestImageLoadFlags(t *testing.T) {
	for _, flag := range []string{"input", "quiet"} {
		if !hasFlag(imageLoadCommand, flag) {
			t.Errorf("flag --%s not registered on imageLoadCommand", flag)
		}
	}
}

func TestTagCommandsUseRunTag(t *testing.T) {
	if imageTagCommand.RunE == nil || tagCommand.RunE == nil {
		t.Fatal("tag command has no RunE handler")
	}
	resetImages(t)
	identity := "demo:v1@sha256:" + strings.Repeat("b", 64)
	service := &stubImagesService{tagged: jail.Image{Identity: identity}}
	imagesFactory = func() (imagesService, error) { return service, nil }
	command := &cobra.Command{Use: "tag"}
	stdout := &bytes.Buffer{}
	command.SetOut(stdout)

	if err := runTag(command, []string{"demo:latest", "demo:v1"}); err != nil {
		t.Fatalf("runTag error: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != identity {
		t.Errorf("stdout = %q, want %q", stdout.String(), identity)
	}
	if service.tagCalls != 1 || service.tagSource != "demo:latest" || service.tagTarget != "demo:v1" {
		t.Errorf("tag calls=%d source=%q target=%q", service.tagCalls, service.tagSource, service.tagTarget)
	}
}

func TestRunTagRejectsArgumentsAndReportsErrors(t *testing.T) {
	resetImages(t)
	boom := errors.New("boom")
	if err := runTag(&cobra.Command{}, nil); err == nil {
		t.Fatal("runTag accepted no arguments")
	}
	imagesFactory = func() (imagesService, error) { return nil, boom }
	if err := runTag(&cobra.Command{}, []string{"source", "target"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v, want boom", err)
	}
	imagesFactory = func() (imagesService, error) {
		return &stubImagesService{tagErr: boom}, nil
	}
	if err := runTag(&cobra.Command{}, []string{"source", "target"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v, want boom", err)
	}
}
