package command

import (
	"strings"
	"testing"
)

func TestRemoveImageCommandUse(t *testing.T) {
	if !strings.HasPrefix(removeImageCommand.Use, "rmi") {
		t.Errorf("removeImageCommand.Use = %q, want prefix 'rmi'", removeImageCommand.Use)
	}
}

func TestBuildCommandFlags(t *testing.T) {
	for _, flag := range []string{"file", "tag", "no-cache", "build-arg", "platform", "pull", "quiet", "target"} {
		if !hasFlag(buildCommand, flag) {
			t.Errorf("flag --%s not registered on buildCommand", flag)
		}
	}
}

func TestImagesCommandFlags(t *testing.T) {
	for _, flag := range []string{"all", "digests", "filter", "format", "no-trunc", "quiet"} {
		if !hasFlag(imagesCommand, flag) {
			t.Errorf("flag --%s not registered on imagesCommand", flag)
		}
	}
}

func TestPullCommandFlags(t *testing.T) {
	for _, flag := range []string{"all-tags", "disable-content-trust", "platform", "quiet"} {
		if !hasFlag(pullCommand, flag) {
			t.Errorf("flag --%s not registered on pullCommand", flag)
		}
	}
}

func TestPushCommandFlags(t *testing.T) {
	for _, flag := range []string{"all-tags", "disable-content-trust", "quiet"} {
		if !hasFlag(pushCommand, flag) {
			t.Errorf("flag --%s not registered on pushCommand", flag)
		}
	}
}
