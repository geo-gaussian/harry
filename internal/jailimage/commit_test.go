package jailimage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestCommitSuccessWithChangesAndPause(t *testing.T) {
	fixture := newCommitFixture(t, func(f *commitFixture) {
		f.record.State = jail.StateRunning
		f.record.Mounts = []jail.Mount{{
			Destination: "/data", Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit,
		}}
		ctx := context.Background()
		if err := f.store.SaveJails(ctx, state.JailsFile{
			SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
		}); err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, f.root, "old", "new-content", 0o640)
		writeFixtureFile(t, f.root, "added", "added-content", 0o644)
		if err := os.MkdirAll(filepath.Join(f.root, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("old", filepath.Join(f.root, "link")); err != nil {
			t.Fatal(err)
		}
		f.setDiff(
			zfs.DiffEntry{Path: f.diffPath("/old"), Kind: DiffChanged},
			zfs.DiffEntry{Path: f.diffPath("/added"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/deleted"), Kind: DiffDeleted},
			zfs.DiffEntry{Path: f.diffPath("/dir"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/link"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/data/ignored"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/dev/ignored"), Kind: DiffAdded},
		)
	})
	image, err := fixture.ops.Commit(context.Background(), CommitOptions{
		Jail: "demo", Tag: "demo:latest", Author: "Jane <jane@example.com>",
		Message: "message SECRET=topsecret https://user:pass@example.invalid/x",
		Pause:   true, DatasetRoot: "tank/harry",
		Changes: []string{
			"ENV APP=1", "LABEL tier=web", "WORKDIR /app", "USER 0:0",
			"EXPOSE 8080", `SHELL ["/bin/sh", "-c"]`, "MAINTAINER Team",
			`ENTRYPOINT ["/bin/sh"]`, `CMD ["-c", "true"]`, "VOLUME /data",
			"STOPSIGNAL SIGTERM", "HEALTHCHECK --interval=10s --timeout=2s CMD true",
		},
	})
	if err != nil {
		t.Fatalf("Commit error: %v", err)
	}
	if image.Kind != jail.ImageBuilt || image.Repository != "demo" || image.Tag != "latest" ||
		image.BaseImage != fixture.base.Digest || len(image.Layers) != 1 ||
		image.Digest != image.Layers[0] || !strings.HasPrefix(image.Identity, "demo:latest@sha256:") ||
		image.Dataset != "tank/harry/layers/"+strings.TrimPrefix(image.Digest, "sha256:") ||
		image.Snapshot != "layer" || image.EncodingVersion != 1 {
		t.Fatalf("committed image = %+v", image)
	}
	config := image.Config
	if config.Env["BASE"] != "1" || config.Env["APP"] != "1" || config.Labels["tier"] != "web" ||
		config.WorkDir != "/app" || config.User != "0:0" || config.UserID == nil || *config.UserID != 0 ||
		config.GroupID == nil || *config.GroupID != 0 || len(config.Expose) != 1 || len(config.Shell) != 2 ||
		config.Maintainer != "Team" || config.Entrypoint == nil || config.Cmd == nil ||
		len(config.Volumes) != 1 || config.StopSignal != "SIGTERM" || config.Healthcheck == nil {
		t.Fatalf("committed config = %+v", config)
	}
	if config.Healthcheck.Interval != "10s" || config.Healthcheck.Timeout != "2s" || config.Healthcheck.Retries != 3 {
		t.Fatalf("healthcheck = %+v", config.Healthcheck)
	}
	images, err := fixture.store.LoadImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(images.Layers) != 1 || len(images.Images) != 2 {
		t.Fatalf("images state = %+v", images)
	}
	layer := images.Layers[0]
	if layer.Identity != image.Digest || layer.Parent != fixture.base.Digest || layer.Mode != "docker" ||
		layer.Dataset != image.Dataset || layer.Snapshot != "layer" || layer.CreatedAt.IsZero() ||
		layer.Instruction == "" || strings.Contains(layer.Instruction, "topsecret") ||
		strings.Contains(layer.Instruction, "user:pass") || !strings.Contains(layer.Instruction, "Jane") {
		t.Fatalf("layer = %+v", layer)
	}
	source, err := fixture.store.LoadJails(context.Background())
	if err != nil || source.Jails[0].State != jail.StateRunning {
		t.Fatalf("source jail changed: %+v, %v", source.Jails, err)
	}
	if !fixture.datasets.datasets[fixture.record.Dataset] || !fixture.datasets.datasets[layer.Dataset] {
		t.Fatalf("datasets = %+v", fixture.datasets.datasets)
	}
	if len(fixture.jails.calls) != 2 || strings.Join(fixture.jails.calls[0], " ") != "demo /bin/kill -STOP -1" ||
		strings.Join(fixture.jails.calls[1], " ") != "demo /bin/kill -CONT -1" {
		t.Fatalf("signal calls = %+v", fixture.jails.calls)
	}
	for _, key := range []string{"harry:layer", "harry:parent", "harry:mode"} {
		if fixture.datasets.properties[layer.Dataset+"|"+key] == "" {
			t.Errorf("missing property %s in %+v", key, fixture.datasets.properties)
		}
	}
	if len(fixture.store.events) != 1 || fixture.store.events[0].Action != "image.commit" ||
		fixture.store.events[0].Outcome != state.OutcomeSuccess || fixture.store.events[0].Subject != image.Identity {
		t.Errorf("events = %+v", fixture.store.events)
	}
}

func TestCommitDefaultTagReusesLayerAndReplacesTags(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	first, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Pause: true, DatasetRoot: "tank/harry"})
	if err != nil {
		t.Fatalf("first Commit error: %v", err)
	}
	if first.Repository != "demo" || first.Tag != "latest" {
		t.Fatalf("default tag = %s:%s", first.Repository, first.Tag)
	}
	beforeLayerCalls := countCalls(fixture.datasets.calls, "clone:")
	second, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Tag: "other:latest", DatasetRoot: "tank/harry"})
	if err != nil {
		t.Fatalf("second Commit error: %v", err)
	}
	if second.Digest != first.Digest || len(second.Layers) != 1 {
		t.Fatalf("second image = %+v, first = %+v", second, first)
	}
	if countCalls(fixture.datasets.calls, "clone:") != beforeLayerCalls {
		t.Errorf("layer reuse cloned again: %+v", fixture.datasets.calls)
	}
	images, err := fixture.store.LoadImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(images.Layers) != 1 || len(images.Images) != 3 {
		t.Fatalf("images = %+v", images)
	}
	third, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Tag: "other", DatasetRoot: "tank/harry"})
	if err != nil || third.Tag != "latest" {
		t.Fatalf("third Commit = %+v, %v", third, err)
	}
	images, _ = fixture.store.LoadImages(ctx)
	if len(images.Images) != 3 {
		t.Fatalf("duplicate tag was not replaced: %+v", images.Images)
	}

	if err := fixture.store.SaveImages(ctx, state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion, Images: images.Images, Layers: images.Layers,
	}); err != nil {
		t.Fatal(err)
	}
	delete(fixture.datasets.snapshots, first.Dataset+"@layer")
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Fatalf("missing layer snapshot error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); err != nil {
		t.Fatal(err)
	}
	fixture.datasets.snapshotExistsErr = errBoom
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Fatalf("snapshot check error = %v", err)
	}
}

func TestCommitPauseVariants(t *testing.T) {
	ctx := context.Background()
	for _, testCase := range []struct {
		name    string
		state   jail.State
		pause   bool
		signals int
	}{
		{name: "paused jail", state: jail.StatePaused, pause: true, signals: 0},
		{name: "pause disabled", state: jail.StateRunning, pause: false, signals: 0},
		{name: "stopped jail", state: jail.StateStopped, pause: true, signals: 0},
		{name: "exited jail", state: jail.StateExited, pause: true, signals: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCommitFixture(t, func(f *commitFixture) {
				f.record.State = testCase.state
				if err := f.store.SaveJails(ctx, state.JailsFile{
					SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
				}); err != nil {
					t.Fatal(err)
				}
			})
			if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Pause: testCase.pause,
				DatasetRoot: "tank/harry"}); err != nil {
				t.Fatalf("Commit error: %v", err)
			}
			if len(fixture.jails.calls) != testCase.signals {
				t.Fatalf("signals = %+v", fixture.jails.calls)
			}
		})
	}
}

func TestCommitNamedUserResolution(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	writeFixtureFile(t, fixture.root, "etc/passwd", "app:x:1000:1001::/home/app:/bin/sh\n", 0o644)
	writeFixtureFile(t, fixture.root, "etc/group", "staff:x:1001:\n", 0o644)
	image, err := fixture.ops.Commit(ctx, CommitOptions{
		Jail: "demo", DatasetRoot: "tank/harry", Changes: []string{"USER app"},
	})
	if err != nil {
		t.Fatalf("Commit error: %v", err)
	}
	if image.Config.User != "app" || image.Config.UserID == nil || *image.Config.UserID != 1000 ||
		image.Config.GroupID == nil || *image.Config.GroupID != 1001 {
		t.Fatalf("user config = %+v", image.Config)
	}

	fixture = newCommitFixture(t, nil)
	if _, err := fixture.ops.Commit(ctx, CommitOptions{
		Jail: "demo", DatasetRoot: "tank/harry", Changes: []string{"USER app"},
	}); err == nil || !strings.Contains(err.Error(), "passwd") {
		t.Fatalf("missing passwd error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	writeFixtureFile(t, fixture.root, "etc/passwd", "app:x:1000:1001::/home/app:/bin/sh\n", 0o644)
	if _, err := fixture.ops.Commit(ctx, CommitOptions{
		Jail: "demo", DatasetRoot: "tank/harry", Changes: []string{"USER app"},
	}); err == nil || !strings.Contains(err.Error(), "group") {
		t.Fatalf("missing group error = %v", err)
	}
}

func TestCommitValidationErrors(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	fixture := newCommitFixture(t, nil)
	if _, err := fixture.ops.Commit(cancelled, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Errorf("cancelled error = %v", err)
	}
	if _, err := fixture.ops.Commit(ctx, CommitOptions{DatasetRoot: "tank/harry"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("blank jail error = %v", err)
	}
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("blank root error = %v", err)
	}
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "missing", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		ErrJailNotFound,
	) {
		t.Errorf("missing jail error = %v", err)
	}
	for _, tag := range []string{"bad@digest", "bad tag", "Bad Tag"} {
		fixture = newCommitFixture(t, nil)
		if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Tag: tag, DatasetRoot: "tank/harry"}); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Errorf("tag %q error = %v", tag, err)
		}
	}
	for _, changes := range [][]string{
		{""},
		{"ENV X=1\x01"},
		{"RUN echo hi"},
		{"COPY a /b"},
		{"ENV"},
	} {
		fixture = newCommitFixture(t, nil)
		if _, err := fixture.ops.Commit(ctx,
			CommitOptions{Jail: "demo", DatasetRoot: "tank/harry", Changes: changes}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("changes %q error = %v", changes, err)
		}
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.record.State = jail.StateCreating
		_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
	})
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("creating state error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.setDiff(zfs.DiffEntry{Path: fixture.diffPath("/missing"), Kind: DiffAdded})
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("missing changed path error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	fixture.datasets.diffErr = errBoom
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("diff error = %v", err)
	}
}

func TestCommitLayerPreparationErrorsAndCleanup(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		configure func(*commitFixture)
		want      error
		check     func(*testing.T, *commitFixture)
	}{
		{name: "ensure dataset", configure: func(f *commitFixture) { f.datasets.ensureErr = errBoom }, want: errBoom},
		{name: "snapshot jail", configure: func(f *commitFixture) { f.datasets.snapshotErr = errBoom }, want: errBoom},
		{name: "send receive", configure: func(f *commitFixture) { f.datasets.sendReceiveErr = errBoom }, want: errBoom},
		{
			name:      "destroy temp snapshot",
			configure: func(f *commitFixture) { f.datasets.destroySnapshotErr = errBoom },
			want:      errBoom,
			check: func(t *testing.T, f *commitFixture) {
				if countCalls(f.datasets.calls, "destroy:tank/harry/layers/") == 0 {
					t.Errorf("layer not cleaned: %+v", f.datasets.calls)
				}
			},
		},
		{name: "set property", configure: func(f *commitFixture) {
			f.datasets.setPropertyErrAt, f.datasets.setPropertyErr = "harry:parent", errBoom
		}, want: errBoom},
		{name: "pause exec", configure: func(f *commitFixture) {
			f.record.State = jail.StateRunning
			_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
			f.jails.execErr = errBoom
		}, want: errBoom},
		{name: "pause exit", configure: func(f *commitFixture) {
			f.record.State = jail.StateRunning
			_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
			f.jails.execResult = runnerFailure("denied")
		}, want: errBoom},
		{name: "resume error", configure: func(f *commitFixture) {
			f.record.State = jail.StateRunning
			_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
			calls := 0
			f.jails.execHook = func(string, []string) (runner.Result, error) {
				calls++
				if calls == 2 {
					return runner.Result{}, errBoom
				}
				return runner.Result{}, nil
			}
		}, want: errBoom},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCommitFixture(t, testCase.configure)
			_, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Pause: true, DatasetRoot: "tank/harry"})
			if testCase.name == "pause exit" {
				if err == nil || !strings.Contains(err.Error(), "denied") {
					t.Fatalf("pause exit error = %v", err)
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("Commit error = %v, want %v", err, testCase.want)
			}
			if len(fixture.store.events) == 0 ||
				fixture.store.events[len(fixture.store.events)-1].Outcome != state.OutcomeFailure {
				t.Errorf("failure event missing: %+v", fixture.store.events)
			}
			if testCase.check != nil {
				testCase.check(t, fixture)
			}
		})
	}
}

func TestCommitCleanupErrorJoining(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, func(f *commitFixture) {
		f.datasets.destroyErr = errors.New("destroy failed")
		f.datasets.destroySnapshotErr = errors.New("snapshot cleanup failed")
		f.record.State = jail.StateRunning
		_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
		f.jails.execHook = func(_ string, command []string) (runner.Result, error) {
			if len(command) > 1 && command[1] == "-CONT" {
				return runner.Result{}, errors.New("resume failed")
			}
			return runner.Result{}, nil
		}
	})
	_, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", Pause: true, DatasetRoot: "tank/harry"})
	for _, want := range []string{"destroy failed", "snapshot cleanup failed", "resume failed"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("cleanup error = %v, missing %q", err, want)
		}
	}
	fixture.store.lockErr = errors.New("event lock")
	_, err = fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if err == nil || !strings.Contains(err.Error(), "event lock") {
		t.Fatalf("event lock error = %v", err)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.store.saveImagesErr = errBoom
		f.store.appendErr = errors.New("append failed")
	})
	_, err = fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "append failed") {
		t.Fatalf("append failure error = %v", err)
	}
}

func TestCommitRegistrationErrors(t *testing.T) {
	ctx := context.Background()
	// Lock failure.
	fixture := newCommitFixture(t, func(f *commitFixture) { f.store.lockErr = errors.New("locked") })
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); err == nil ||
		!strings.Contains(err.Error(), "locked") {
		t.Errorf("lock error = %v", err)
	}
	// Load images failure during registration.
	fixture = newCommitFixture(t, nil)
	fixture.store.loadImagesErr = errBoom
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("load images error = %v", err)
	}
	// Save images failure.
	fixture = newCommitFixture(t, func(f *commitFixture) { f.store.saveImagesErr = errBoom })
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("save images error = %v", err)
	}
	// Event failure restores previous images and destroys the new layer.
	fixture = newCommitFixture(t, func(f *commitFixture) { f.store.appendErr = errors.New("event failed") })
	_, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if err == nil || !strings.Contains(err.Error(), "event failed") {
		t.Fatalf("event failure error = %v", err)
	}
	images, loadErr := fixture.store.Store.LoadImages(ctx)
	if loadErr != nil || len(images.Images) != 1 || len(images.Layers) != 0 {
		t.Fatalf("images not restored: %+v, %v", images, loadErr)
	}
	if len(fixture.datasets.datasets) != 2 || !fixture.datasets.datasets[fixture.record.Dataset] ||
		!fixture.datasets.datasets["tank/harry/layers"] {
		t.Fatalf("datasets after cleanup = %+v", fixture.datasets.datasets)
	}
	// Event failure plus restore failure joins errors.
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.store.appendErr = errors.New("event failed")
		f.store.saveImagesHook = func(call int, _ state.ImagesFile) error {
			if call == 3 {
				return errors.New("restore failed")
			}
			return nil
		}
	})
	_, err = fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if err == nil || !strings.Contains(err.Error(), "event failed") || !strings.Contains(err.Error(), "restore failed") {
		t.Fatalf("restore failure error = %v", err)
	}
	// Failure event append error while cleaning a registration failure.
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.store.saveImagesErr = errBoom
		f.store.appendErr = errors.New("append failed")
	})
	_, err = fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "append failed") {
		t.Fatalf("failure event error = %v", err)
	}
}

func TestCommitRemainingErrorBranches(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, func(f *commitFixture) { f.datasets.mountpoints[f.record.Dataset] = "none" })
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("jailRoot error = %v", err)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.store.loadImagesErr, f.store.loadImagesErrAt = errBoom, 2
	})
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("second load images error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	first, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.datasets.snapshotExistsErr = errBoom
	fixture.datasets.snapshotExistsErrAt = first.Dataset + "@layer"
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("layer snapshot error = %v", err)
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.store.saveImagesErr = errBoom
		f.datasets.destroyErr = errors.New("destroy failed")
	})
	if _, err := fixture.ops.Commit(ctx, CommitOptions{Jail: "demo", DatasetRoot: "tank/harry"}); !errors.Is(
		err,
		errBoom,
	) ||
		!strings.Contains(err.Error(), "destroy failed") {
		t.Errorf("destroy join error = %v", err)
	}
}

func runnerFailure(message string) runner.Result {
	return runner.Result{ExitCode: 1, Stderr: []byte(message)}
}

func runnerResult(code int, stderr string) runner.Result {
	return runner.Result{ExitCode: code, Stderr: []byte(stderr)}
}

func countCalls(calls []string, prefix string) int {
	count := 0
	for _, call := range calls {
		if strings.HasPrefix(call, prefix) {
			count++
		}
	}
	return count
}
