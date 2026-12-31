package build

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestBuildBootstrapContext(t *testing.T) {
	config := jail.ImageConfig{Env: map[string]string{"APP": "one"}}
	bootstrap := newBuildBootstrapContext(config)
	if !bootstrap.DefaultApplied || bootstrap.OverrideSource != "default" ||
		bootstrap.RuntimeEnv["ASSUME_ALWAYS_YES"] != "yes" ||
		bootstrap.RuntimeEnv["APP"] != "one" {
		t.Fatalf("default bootstrap = %+v", bootstrap)
	}
	if _, exists := bootstrap.ImageEnv["ASSUME_ALWAYS_YES"]; exists {
		t.Fatalf("image env gained default: %+v", bootstrap.ImageEnv)
	}
	bootstrap.RuntimeEnv["APP"] = "changed"
	if config.Env["APP"] != "one" || bootstrap.ImageEnv["APP"] != "one" ||
		bootstrap.RuntimeEnv["ASSUME_ALWAYS_YES"] != "yes" {
		t.Fatalf("bootstrap maps shared state: config=%v context=%+v", config.Env, bootstrap)
	}
	empty := newBuildBootstrapContext(jail.ImageConfig{})
	if !empty.DefaultApplied || empty.ImageEnv != nil || len(empty.RuntimeEnv) != 1 {
		t.Fatalf("empty bootstrap = %+v", empty)
	}
	for _, value := range []string{"no", "", "yes", "custom"} {
		override := newBuildBootstrapContext(jail.ImageConfig{Env: map[string]string{
			"ASSUME_ALWAYS_YES": value,
		}})
		if override.DefaultApplied || override.OverrideSource != "image" ||
			override.RuntimeEnv["ASSUME_ALWAYS_YES"] != value ||
			override.ImageEnv["ASSUME_ALWAYS_YES"] != value {
			t.Errorf("image override %q = %+v", value, override)
		}
	}
}

func TestBuildBootstrapContextOutcome(t *testing.T) {
	context := BuildBootstrapContext{}
	context.finish(nil, 0)
	if context.StepOutcome != "success" {
		t.Fatalf("success outcome = %q", context.StepOutcome)
	}
	context.finish(nil, 1)
	if context.StepOutcome != "failure" {
		t.Fatalf("exit failure outcome = %q", context.StepOutcome)
	}
	context.finish(errors.New("run"), 0)
	if context.StepOutcome != "failure" {
		t.Fatalf("error outcome = %q", context.StepOutcome)
	}
}

func TestEngineInjectsBuildBootstrapEnvironment(t *testing.T) {
	t.Run("default shell and exec cache identity", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "bootstrap-default.jailfile")
		first, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil {
			t.Fatalf("first Build error: %v", err)
		}
		if len(h.jails.specs) != 2 {
			t.Fatalf("jail specs = %+v", h.jails.specs)
		}
		for index, spec := range h.jails.specs {
			if spec.Env["ASSUME_ALWAYS_YES"] != "yes" {
				t.Errorf("spec %d env = %v", index, spec.Env)
			}
		}
		if strings.Join(h.jails.specs[0].Command, " ") != "/bin/sh -c /bin/echo shell-default" ||
			strings.Join(h.jails.specs[1].Command, " ") != "/bin/echo exec-default" {
			t.Errorf("commands changed: %+v", h.jails.specs)
		}
		if _, exists := first.Image.Config.Env["ASSUME_ALWAYS_YES"]; exists {
			t.Errorf("image env persisted default: %+v", first.Image.Config.Env)
		}
		assertBootstrapNotPersisted(t, h)
		eventsBefore := len(h.events())
		second, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil || second.Identity != first.Identity {
			t.Fatalf("cache hit Build = %+v, %v; want identity %s", second, err, first.Identity)
		}
		if len(h.jails.specs) != 2 {
			t.Fatalf("cache hit started build jails: %+v", h.jails.specs)
		}
		newEvents := h.events()[eventsBefore:]
		hits, steps := 0, 0
		for _, event := range newEvents {
			if event.Action == state.ActionBuildHit {
				hits++
			}
			if event.Action == state.ActionBuildStep {
				steps++
			}
		}
		if hits != 2 || steps != 0 {
			t.Fatalf("cache hit events: hits=%d steps=%d events=%+v", hits, steps, newEvents)
		}
	})
	t.Run("image env override", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "bootstrap-image-override.jailfile")
		result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil {
			t.Fatalf("Build error: %v", err)
		}
		if len(h.jails.specs) != 2 {
			t.Fatalf("jail specs = %+v", h.jails.specs)
		}
		for _, spec := range h.jails.specs {
			if spec.Env["ASSUME_ALWAYS_YES"] != "no" {
				t.Errorf("override env = %v", spec.Env)
			}
		}
		if result.Image.Config.Env["ASSUME_ALWAYS_YES"] != "no" {
			t.Errorf("image override metadata = %+v", result.Image.Config.Env)
		}
	})
	t.Run("command override", func(t *testing.T) {
		h := newEngineHarness(t)
		h.useFixture(t, "bootstrap-command-override.jailfile")
		result, err := h.engine.Build(context.Background(), h.options("demo:latest"))
		if err != nil {
			t.Fatalf("Build error: %v", err)
		}
		if len(h.jails.specs) != 2 {
			t.Fatalf("jail specs = %+v", h.jails.specs)
		}
		for _, spec := range h.jails.specs {
			if spec.Env["ASSUME_ALWAYS_YES"] != "yes" {
				t.Errorf("default env = %v", spec.Env)
			}
			if !strings.Contains(strings.Join(spec.Command, " "), "ASSUME_ALWAYS_YES=no") {
				t.Errorf("command override lost: %+v", spec.Command)
			}
		}
		if _, exists := result.Image.Config.Env["ASSUME_ALWAYS_YES"]; exists {
			t.Errorf("command override persisted: %+v", result.Image.Config.Env)
		}
	})
}

func assertBootstrapNotPersisted(t *testing.T, h *engineHarness) {
	t.Helper()
	events, err := os.ReadFile(filepath.Join(h.dataDir, state.EventsName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	images, err := os.ReadFile(filepath.Join(h.dataDir, state.ImagesName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(events), "ASSUME_ALWAYS_YES") ||
		strings.Contains(string(images), "ASSUME_ALWAYS_YES") {
		t.Fatalf("bootstrap persisted in state: events=%s images=%s", events, images)
	}
	encoded, err := json.Marshal(h.events())
	if err != nil || strings.Contains(string(encoded), "ASSUME_ALWAYS_YES") {
		t.Fatalf("bootstrap persisted in event records: %s, %v", encoded, err)
	}
}
