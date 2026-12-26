package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestImagesHistoryBuiltImage(t *testing.T) {
	baseDigest := "sha256:" + testDigestA
	base := jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + baseDigest, Repository: "freebsd",
		Tag: "14.5-RELEASE", Digest: baseDigest, Kind: jail.ImagePulled,
		Dataset: "zroot/harry/images/base", Snapshot: "base",
	}
	layerOne := "sha256:" + strings.Repeat("b", 64)
	layerTwo := "sha256:" + strings.Repeat("c", 64)
	built := jail.Image{
		Identity: "demo:latest@" + layerTwo, Repository: "demo", Tag: "latest",
		Digest: layerTwo, Kind: jail.ImageBuilt, BaseImage: baseDigest,
		Layers: []string{layerOne, layerTwo}, Dataset: "zroot/harry/layers/c", Snapshot: "layer",
	}
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{base, built},
		Layers: []jail.Layer{
			{Identity: layerOne, Parent: baseDigest, Mode: "docker", Instruction: "COPY app /app",
				Dataset: "zroot/harry/layers/b", Snapshot: "layer"},
			{Identity: layerTwo, Parent: layerOne, Mode: "docker", Instruction: "ENV SECRET=value",
				Dataset: "zroot/harry/layers/c", Snapshot: "layer"},
		},
	}}
	service := NewImages(store, &fakeRunZFS{}, &stubReconciler{})

	entries, err := service.History(context.Background(), "demo")
	if err != nil {
		t.Fatalf("History error: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %+v, want 3", entries)
	}
	if entries[0].Layer != baseDigest || entries[0].Instruction != "FROM "+base.Identity {
		t.Errorf("base entry = %+v", entries[0])
	}
	if entries[1].Layer != layerOne || entries[1].Instruction != "COPY app /app" {
		t.Errorf("first layer = %+v", entries[1])
	}
	if entries[2].Layer != layerTwo || entries[2].Instruction != "ENV <redacted>" {
		t.Errorf("second layer = %+v", entries[2])
	}
	if strings.Contains(entries[2].Instruction, "SECRET") {
		t.Error("history leaked an ENV value")
	}
	if store.lockCalls != 0 || store.imagesSaves != 0 || store.appends != 0 {
		t.Errorf("history mutated state: lock=%d saves=%d appends=%d",
			store.lockCalls, store.imagesSaves, store.appends)
	}
}

func TestImagesHistoryPulledImageAndBaseFallback(t *testing.T) {
	digest := "sha256:" + testDigestA
	pulled := jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + digest, Repository: "freebsd",
		Tag: "14.5-RELEASE", Digest: digest, Kind: jail.ImagePulled,
	}
	legacy := jail.Image{Identity: "legacy:latest", Repository: "legacy", Tag: "latest"}
	missingBaseLayer := "sha256:" + strings.Repeat("d", 64)
	missingBase := "sha256:" + strings.Repeat("f", 64)
	built := jail.Image{
		Identity: "demo:latest@" + missingBaseLayer, Repository: "demo", Tag: "latest",
		Digest: missingBaseLayer, Kind: jail.ImageBuilt, BaseImage: missingBase,
		Layers: []string{missingBaseLayer}, Dataset: "zroot/harry/layers/d", Snapshot: "layer",
	}
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{pulled, legacy, built},
		Layers: []jail.Layer{{Identity: missingBaseLayer, Parent: digest, Mode: "docker",
			Instruction: "RUN echo hi", Dataset: "zroot/harry/layers/d", Snapshot: "layer"}},
	}}
	service := NewImages(store, &fakeRunZFS{}, nil)

	entries, err := service.History(context.Background(), "freebsd:14.5-RELEASE")
	if err != nil || len(entries) != 1 || entries[0].Layer != digest ||
		entries[0].Instruction != "FROM "+pulled.Identity {
		t.Fatalf("pulled History = %+v, %v", entries, err)
	}
	entries, err = service.History(context.Background(), "legacy")
	if err != nil || len(entries) != 1 || entries[0].Layer != legacy.Identity ||
		entries[0].Instruction != "FROM "+legacy.Identity {
		t.Fatalf("legacy History = %+v, %v", entries, err)
	}
	entries, err = service.History(context.Background(), "demo")
	if err != nil || len(entries) != 2 || entries[0].Layer != missingBase ||
		entries[0].Instruction != "FROM "+missingBase || entries[1].Instruction != "RUN echo hi" {
		t.Fatalf("built fallback History = %+v, %v", entries, err)
	}
}

func TestImagesHistoryRejectsMissingImageAndLayer(t *testing.T) {
	layer := "sha256:" + strings.Repeat("e", 64)
	built := jail.Image{
		Identity: "demo:latest@" + layer, Repository: "demo", Tag: "latest",
		Digest: layer, Kind: jail.ImageBuilt, BaseImage: "sha256:" + testDigestA,
		Layers: []string{layer}, Dataset: "zroot/harry/layers/e", Snapshot: "layer",
	}
	service := NewImages(&fakeRunStore{images: state.ImagesFile{Images: []jail.Image{built}}}, &fakeRunZFS{}, nil)
	if _, err := service.History(context.Background(), "missing"); !errors.Is(err, image.ErrImageNotFound) {
		t.Errorf("missing image error = %v, want ErrImageNotFound", err)
	}
	if _, err := service.History(context.Background(), "bad tag"); !errors.Is(err, image.ErrInvalidIdentity) {
		t.Errorf("invalid reference error = %v, want ErrInvalidIdentity", err)
	}
	if _, err := service.History(context.Background(), "demo"); !errors.Is(err, state.ErrStateCorrupt) ||
		!strings.Contains(err.Error(), "missing layer") {
		t.Errorf("missing layer error = %v, want ErrStateCorrupt naming the layer", err)
	}

	boom := errors.New("load")
	service = NewImages(&fakeRunStore{loadImagesErr: boom}, &fakeRunZFS{}, nil)
	if _, err := service.History(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Errorf("load error = %v, want boom", err)
	}
}

func TestRenderHistory(t *testing.T) {
	entries := []HistoryEntry{
		{Layer: "sha256:base", Instruction: "FROM freebsd:14.5-RELEASE"},
		{Layer: "sha256:layer", Instruction: "COPY app /app"},
	}
	var output bytes.Buffer
	if err := RenderHistory(&output, entries); err != nil {
		t.Fatalf("RenderHistory error: %v", err)
	}
	text := output.String()
	for _, want := range []string{"LAYER", "INSTRUCTION", "sha256:base", "FROM freebsd:14.5-RELEASE",
		"sha256:layer", "COPY app /app"} {
		if !strings.Contains(text, want) {
			t.Errorf("history output missing %q:\n%s", want, text)
		}
	}
	if err := RenderHistory(failingLifecycleWriter{}, entries); err == nil {
		t.Fatal("RenderHistory returned no error for a failing writer")
	}
	if got := historyInstruction("  env SECRET=x"); got != "ENV <redacted>" {
		t.Errorf("historyInstruction ENV = %q", got)
	}
	if got := historyInstruction("RUN echo hi"); got != "RUN echo hi" {
		t.Errorf("historyInstruction RUN = %q", got)
	}
}

func TestImagesHistoryExposesRuntimeDirectiveSummaries(t *testing.T) {
	baseDigest := "sha256:" + testDigestA
	layerOne := "sha256:" + strings.Repeat("b", 64)
	layerTwo := "sha256:" + strings.Repeat("c", 64)
	layerThree := "sha256:" + strings.Repeat("d", 64)
	base := jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + baseDigest, Repository: "freebsd",
		Tag: "14.5-RELEASE", Digest: baseDigest, Kind: jail.ImagePulled,
	}
	built := jail.Image{
		Identity: "demo:latest@" + layerThree, Repository: "demo", Tag: "latest",
		Digest: layerThree, Kind: jail.ImageBuilt, BaseImage: baseDigest,
		Layers: []string{layerOne, layerTwo, layerThree},
	}
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{base, built},
		Layers: []jail.Layer{
			{Identity: layerOne, Parent: baseDigest, Mode: "docker", Instruction: "VOLUME /data"},
			{Identity: layerTwo, Parent: layerOne, Mode: "docker", Instruction: "STOPSIGNAL SIGQUIT"},
			{Identity: layerThree, Parent: layerTwo, Mode: "docker", Instruction: "HEALTHCHECK NONE"},
		},
	}}
	service := NewImages(store, &fakeRunZFS{}, nil)
	entries, err := service.History(context.Background(), "demo")
	if err != nil || len(entries) != 4 {
		t.Fatalf("runtime history = %+v, %v", entries, err)
	}
	want := []string{"VOLUME /data", "STOPSIGNAL SIGQUIT", "HEALTHCHECK NONE"}
	for index, instruction := range want {
		entry := entries[index+1]
		if entry.Instruction != instruction || entry.Redacted {
			t.Errorf("runtime history entry %d = %+v, want %q", index, entry, instruction)
		}
	}
}

func TestImagesHistoryExposesLayerMetadata(t *testing.T) {
	baseDigest := "sha256:" + testDigestA
	layerDigest := "sha256:" + strings.Repeat("b", 64)
	created := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	base := jail.Image{
		Identity: "freebsd:14.5-RELEASE@" + baseDigest, Repository: "freebsd",
		Tag: "14.5-RELEASE", Digest: baseDigest, Kind: jail.ImagePulled,
		Dataset: "zroot/harry/images/base", Snapshot: "base", CreatedAt: created.Add(-time.Hour),
	}
	built := jail.Image{
		Identity: "demo:latest@" + layerDigest, Repository: "demo", Tag: "latest",
		Digest: layerDigest, Kind: jail.ImageBuilt, BaseImage: baseDigest,
		Layers: []string{layerDigest}, Dataset: "zroot/harry/layers/b", Snapshot: "layer",
	}
	store := &fakeRunStore{images: state.ImagesFile{
		Images: []jail.Image{base, built},
		Layers: []jail.Layer{{
			Identity: layerDigest, Parent: baseDigest, Mode: "docker", Instruction: "ENV SECRET=value",
			Dataset: "zroot/harry/layers/b", Snapshot: "layer", CreatedAt: created,
			Skipped: true, SkipPhase: "3",
		}},
	}}
	service := NewImages(store, &fakeRunZFS{}, nil)

	pulled, err := service.History(context.Background(), "freebsd:14.5-RELEASE")
	if err != nil || len(pulled) != 1 || pulled[0].CreatedAt == nil ||
		!pulled[0].CreatedAt.Equal(base.CreatedAt) {
		t.Fatalf("pulled history = %+v, %v", pulled, err)
	}
	entries, err := service.History(context.Background(), "demo")
	if err != nil || len(entries) != 2 {
		t.Fatalf("built history = %+v, %v", entries, err)
	}
	layer := entries[1]
	if layer.Parent != baseDigest || layer.CreatedAt == nil || !layer.CreatedAt.Equal(created) ||
		!layer.Skipped || layer.SkipPhase != "3" || !layer.Redacted || layer.Instruction != "ENV <redacted>" {
		t.Fatalf("layer entry = %+v", layer)
	}
}
