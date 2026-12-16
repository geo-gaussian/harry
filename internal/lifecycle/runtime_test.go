package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func builtRunImage() jail.Image {
	image := testRunImage()
	uid, gid := 1000, 1001
	image.Identity = "demo:latest@sha256:" + strings.Repeat("d", 64)
	image.Repository = "demo"
	image.Tag = "latest"
	image.Digest = "sha256:" + strings.Repeat("d", 64)
	image.Kind = jail.ImageBuilt
	image.Config = jail.ImageConfig{
		Env:        map[string]string{"APP": "demo"},
		WorkDir:    "/app",
		User:       "app:app",
		UserID:     &uid,
		GroupID:    &gid,
		Labels:     map[string]string{"org.example.role": "web"},
		Maintainer: "Jane Doe",
		Entrypoint: &jail.CommandSpec{Form: jail.CommandExec, Args: []string{"/app/server"}},
		Cmd:        &jail.CommandSpec{Form: jail.CommandExec, Args: []string{"--serve"}},
	}
	return image
}

func TestRunBuiltImageAppliesMetadata(t *testing.T) {
	fixture := newRunFixture(t)
	image := builtRunImage()
	fixture.store.images = state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{image}}
	fixture.options.Command = nil

	record, err := fixture.runner.Run(context.Background(), "demo:latest", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !reflect.DeepEqual(record.Command, []string{"/app/server", "--serve"}) {
		t.Errorf("Command = %v", record.Command)
	}
	if record.User != "app:app" || record.WorkDir != "/app" || record.Env["APP"] != "demo" ||
		record.Labels["org.example.role"] != "web" {
		t.Errorf("record metadata = %+v", record)
	}
	params := fixture.jails.params
	if params.Env["APP"] != "demo" || params.WorkDir != "/app" || params.UserID == nil ||
		params.GroupID == nil || *params.UserID != 1000 || *params.GroupID != 1001 {
		t.Errorf("params = %+v", params)
	}
	script, err := os.ReadFile(filepath.Join(fixture.datasets.mountpoint, ".harry-potter-start"))
	if err != nil {
		t.Fatalf("reading start script: %v", err)
	}
	for _, want := range []string{"/usr/bin/env", "APP=demo", "/usr/sbin/chroot", "-u", "1000", "-g", "1001", "/app", "/app/server"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("start script missing %q:\n%s", want, script)
		}
	}
}

func TestRunBuiltImageRuntimeArgsReplaceCmd(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.store.images = state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{builtRunImage()}}
	fixture.options.Command = []string{"--verbose", "--port", "9090"}

	record, err := fixture.runner.Run(context.Background(), "demo:latest", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	want := []string{"/app/server", "--verbose", "--port", "9090"}
	if !reflect.DeepEqual(record.Command, want) {
		t.Errorf("Command = %v, want %v", record.Command, want)
	}
}

func TestRunBuiltImageRejectsMissingCommandBeforeMutation(t *testing.T) {
	fixture := newRunFixture(t)
	image := builtRunImage()
	image.Config = jail.ImageConfig{Labels: map[string]string{"role": "empty"}}
	fixture.store.images = state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{image}}
	fixture.options.Command = nil

	_, err := fixture.runner.Run(context.Background(), "demo:latest", fixture.options)
	if err == nil || !strings.Contains(err.Error(), "no command to run") {
		t.Fatalf("Run error = %v, want no command error", err)
	}
	if len(fixture.datasets.clones) != 0 || len(fixture.addresses.adds) != 0 ||
		fixture.jails.starts != 0 || fixture.store.jailsSaves != 0 ||
		fixture.store.portsSaves != 0 || fixture.store.appends != 0 {
		t.Errorf("missing command mutated state or host resources")
	}
}

func TestRunBuiltImageRejectsUnresolvedUserBeforeMutation(t *testing.T) {
	fixture := newRunFixture(t)
	image := builtRunImage()
	image.Config.User = "alice"
	image.Config.UserID = nil
	image.Config.GroupID = nil
	fixture.store.images = state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{image}}
	fixture.options.Command = nil

	_, err := fixture.runner.Run(context.Background(), "demo:latest", fixture.options)
	if err == nil || !strings.Contains(err.Error(), "resolved IDs") {
		t.Fatalf("Run error = %v, want resolved IDs error", err)
	}
	if len(fixture.datasets.clones) != 0 || len(fixture.addresses.adds) != 0 || fixture.jails.starts != 0 {
		t.Error("unresolved user mutated host resources")
	}
}

func TestRunBuiltImageAttachedWrapsMetadata(t *testing.T) {
	fixture := newRunFixture(t)
	attachJailList(fixture)
	fixture.store.images = state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{builtRunImage()}}
	fixture.options.Attach = true
	fixture.options.Command = nil
	fixture.jails.execResult.ExitCode = 0

	record, err := fixture.runner.Run(context.Background(), "demo:latest", fixture.options)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if record.State != jail.StateExited {
		t.Errorf("record state = %s", record.State)
	}
	command := fixture.jails.execCommand
	joined := strings.Join(command, " ")
	if len(command) < 8 || command[0] != "/usr/bin/env" || command[1] != "APP=demo" ||
		command[2] != "/usr/sbin/chroot" || !strings.Contains(joined, "/app /app/server --serve") {
		t.Errorf("attached exec command = %v", command)
	}
	if !strings.Contains(joined, "-u 1000 -g 1001") {
		t.Errorf("attached exec command has no user mapping: %v", command)
	}
}

func TestRunRejectsInvalidCommandInAttachedMode(t *testing.T) {
	fixture := newRunFixture(t)
	fixture.options.Attach = true
	fixture.options.Command = []string{"/bin/sh", "exit\n3"}
	_, err := fixture.runner.Run(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err == nil || !strings.Contains(err.Error(), "control characters") {
		t.Fatalf("Run error = %v, want control character error", err)
	}
	if len(fixture.datasets.clones) != 0 || fixture.jails.starts != 0 {
		t.Error("invalid attached command mutated host resources")
	}
}

func TestRunPlanAttachCommandReportsInvalidMetadata(t *testing.T) {
	plan := runPlan{launch: jail.LaunchOptions{WorkDir: "relative"}}
	if _, err := plan.attachCommand([]string{"/bin/sh"}); err == nil || !strings.Contains(err.Error(), "wrapping") {
		t.Fatalf("attachCommand error = %v", err)
	}
}

func TestAttachRollsBackWhenCommandWrappingFails(t *testing.T) {
	fixture := newRunFixture(t)
	plan := runPlan{
		record: jail.Jail{
			ID:         "a1b2c3d4e5",
			Name:       "hp-a1b2c3d4e5",
			Dataset:    "zroot/azkaban/jails/a1b2c3d4e5",
			ConfigPath: filepath.Join(fixture.options.DataDir, "jails", "a1b2c3d4e5.conf"),
		},
		launch: jail.LaunchOptions{WorkDir: "relative"},
	}
	if _, err := fixture.runner.attach(context.Background(), plan,
		jail.Jail{Name: "hp-a1b2c3d4e5"}); err == nil {
		t.Fatal("attach returned no error for invalid metadata")
	}
	if len(fixture.datasets.destroyed) != 1 || len(fixture.addresses.removes) != 1 {
		t.Errorf("rollback destroyed=%v removed=%v", fixture.datasets.destroyed, fixture.addresses.removes)
	}
}
