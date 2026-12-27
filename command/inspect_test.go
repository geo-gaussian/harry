package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/zfs"
	"github.com/spf13/cobra"
)

type stubInspectService struct {
	entries []inspectEntry
	err     error
	calls   int
	refs    []string
	kind    string
	size    bool
}

func (s *stubInspectService) Inspect(_ context.Context, refs []string, kind string, size bool) ([]inspectEntry, error) {
	s.calls++
	s.refs = append([]string(nil), refs...)
	s.kind = kind
	s.size = size
	return append([]inspectEntry(nil), s.entries...), s.err
}

type fakeInspectZFS struct {
	zfs.Manager
	used    string
	err     error
	dataset string
	key     string
}

func (z *fakeInspectZFS) GetProperty(_ context.Context, dataset, key string) (string, error) {
	z.dataset = dataset
	z.key = key
	return z.used, z.err
}

func resetInspectFactory(t *testing.T) {
	t.Helper()
	old := inspectFactory
	t.Cleanup(func() { inspectFactory = old })
}

func observeJailFixture() jail.Jail {
	return jail.Jail{
		ID: "a1b2c3d4e5", Name: "web", State: jail.StateRunning, Dataset: "tank/jails/a1b2c3d4e5",
		Image: jail.ImageRef{Repository: "demo", Tag: "latest"}, Hostname: "web.example",
		Address: "10.0.0.2", RuntimeMode: jail.RuntimeEntryPoint,
		Command: []string{"/bin/sh"}, User: "app", WorkDir: "/app",
		Env: map[string]string{"SECRET": "do-not-print"}, Labels: map[string]string{"tier": "web"},
		Mounts: []jail.Mount{{Source: "dataset", Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: "data", Origin: jail.MountOriginExplicit}},
		Ports:            []jail.PortBinding{{HostIP: "127.0.0.1", HostPort: "8443", JailPort: "443", Protocol: "tcp"}},
		Resources:        jail.ResourceConfig{CPUs: "1", Memory: "256m"},
		AppliedResources: jail.ResourceConfig{CPUs: "1", Memory: "256m"}, RestartPolicy: jail.RestartNo,
	}
}

func observeImageFixture() jail.Image {
	return jail.Image{
		Identity: "demo:latest@sha256:" + strings.Repeat("a", 64), Repository: "demo", Tag: "latest",
		Digest: "sha256:" + strings.Repeat("a", 64), Kind: jail.ImageBuilt, BaseImage: "base:latest",
		Layers: []string{"sha256:" + strings.Repeat("b", 64)}, SizeBytes: 2048,
		Config: jail.ImageConfig{
			Env: map[string]string{"SECRET": "do-not-print"}, WorkDir: "/app", User: "app",
			Labels: map[string]string{"role": "web"}, Maintainer: "Ops",
			Healthcheck: &jail.Healthcheck{Form: jail.CommandShell, Command: "true",
				Interval: "30s", Timeout: "5s", StartPeriod: "0s", Retries: 3},
			Volumes: []string{"/data"},
		},
		CreatedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
	}
}

func observeVolumeOutputFixture() volumeOutputRecord {
	return volumeOutputRecord{
		Name: "data", ID: "dddddddddd", Driver: "zfs", Dataset: "tank/harry/volumes/dddddddddd",
		Mountpoint: "/tank/harry/volumes/dddddddddd", SizeBytes: 1024, Scope: "local",
		InUse: true, References: []string{"a1b2c3d4e5"},
	}
}

func TestInspectorResolvesKindsInArgumentOrder(t *testing.T) {
	ctx := context.Background()
	jails := &stubListService{records: []jail.Jail{observeJailFixture()}}
	images := &stubImagesService{records: []jail.Image{observeImageFixture()}}
	volumes := &stubVolumeService{list: []volumeOutputRecord{observeVolumeOutputFixture()}}
	inspect := &inspector{jails: jails, images: images, volumes: volumes}

	entries, err := inspect.Inspect(ctx, []string{"data", "web", "demo:latest"}, "", false)
	if err != nil {
		t.Fatalf("Inspect error: %v", err)
	}
	if len(entries) != 3 || entries[0].Type != "volume" || entries[0].Name != "data" ||
		entries[1].Type != "jail" || entries[1].Name != "web" ||
		entries[2].Type != "image" || !strings.HasPrefix(entries[2].Name, "demo:latest@") {
		t.Fatalf("entries = %+v", entries)
	}
	if !jails.all || jails.calls != 1 || images.listCalls != 1 || volumes.listCalls != 1 {
		t.Errorf("calls jails=%d/%v images=%d volumes=%d", jails.calls, jails.all, images.listCalls, volumes.listCalls)
	}

	onlyJails, err := inspect.Inspect(ctx, []string{"a1b2c3d4e5"}, "jail", false)
	if err != nil || len(onlyJails) != 1 || onlyJails[0].Name != "web" {
		t.Fatalf("jail inspect = %+v, %v", onlyJails, err)
	}
	onlyImages, err := inspect.Inspect(ctx, []string{"demo:latest"}, "image", false)
	if err != nil || len(onlyImages) != 1 || onlyImages[0].Type != "image" {
		t.Fatalf("image inspect = %+v, %v", onlyImages, err)
	}
	onlyVolumes, err := inspect.Inspect(ctx, []string{"dddddddddd"}, "volume", false)
	if err != nil || len(onlyVolumes) != 1 || onlyVolumes[0].Type != "volume" {
		t.Fatalf("volume inspect = %+v, %v", onlyVolumes, err)
	}
	if _, err := inspect.Inspect(ctx, []string{"web"}, "other", false); err == nil {
		t.Fatal("unknown inspect kind succeeded")
	}
}

func TestInspectorSizeAndErrors(t *testing.T) {
	ctx := context.Background()
	jailRecord := observeJailFixture()
	jails := &stubListService{records: []jail.Jail{jailRecord}}
	images := &stubImagesService{records: []jail.Image{observeImageFixture()}}
	volumes := &stubVolumeService{list: []volumeOutputRecord{observeVolumeOutputFixture()}}
	datasets := &fakeInspectZFS{used: "4096\n"}
	inspect := &inspector{jails: jails, images: images, volumes: volumes, datasets: datasets}
	entries, err := inspect.Inspect(ctx, []string{"web"}, "jail", true)
	if err != nil {
		t.Fatalf("sized Inspect error: %v", err)
	}
	record, ok := entries[0].Record.(jailOutputRecord)
	if !ok || record.SizeBytes == nil || *record.SizeBytes != 4096 {
		t.Fatalf("sized entry = %+v", entries[0])
	}
	if datasets.dataset != jailRecord.Dataset || datasets.key != "used" {
		t.Errorf("ZFS query dataset=%q key=%q", datasets.dataset, datasets.key)
	}
	failing := &inspector{jails: jails, images: images, volumes: volumes,
		datasets: &fakeInspectZFS{err: errors.New("zfs")}}
	if _, err := failing.Inspect(ctx, []string{"web"}, "jail", true); err == nil {
		t.Fatal("sized Inspect with ZFS failure returned no error")
	}

	if _, err := inspect.Inspect(ctx, []string{"missing"}, "", false); !errors.Is(err, errInspectNotFound) {
		t.Fatalf("missing error = %v", err)
	}
	if _, err := inspect.Inspect(ctx, []string{"bad tag"}, "image", false); err == nil {
		t.Fatal("invalid image ref succeeded")
	}

	ambiguousImages := &stubImagesService{records: []jail.Image{jail.Image{
		Identity: "dup:latest@sha256:" + strings.Repeat("a", 64), Repository: "dup", Tag: "latest",
		Digest: "sha256:" + strings.Repeat("a", 64), Kind: jail.ImagePulled,
	}, {
		Identity: "dup:latest@sha256:" + strings.Repeat("b", 64), Repository: "dup", Tag: "latest",
		Digest: "sha256:" + strings.Repeat("b", 64), Kind: jail.ImagePulled,
	}}}
	inspect = &inspector{jails: jails, images: ambiguousImages, volumes: volumes}
	if _, err := inspect.Inspect(ctx, []string{"dup:latest"}, "", false); !errors.Is(err, errInspectAmbiguous) {
		t.Fatalf("ambiguous image error = %v", err)
	}

	duplicateJails := &stubListService{records: []jail.Jail{jailRecord, jailRecord}}
	inspect = &inspector{jails: duplicateJails, images: images, volumes: volumes}
	if _, err := inspect.Inspect(ctx, []string{"web"}, "jail", false); !errors.Is(err, errInspectAmbiguous) {
		t.Fatalf("ambiguous jail error = %v", err)
	}
	duplicateVolumes := &stubVolumeService{list: []volumeOutputRecord{
		observeVolumeOutputFixture(), observeVolumeOutputFixture(),
	}}
	inspect = &inspector{jails: jails, images: images, volumes: duplicateVolumes}
	if _, err := inspect.Inspect(ctx, []string{"data"}, "volume", false); !errors.Is(err, errInspectAmbiguous) {
		t.Fatalf("ambiguous volume error = %v", err)
	}

	boom := errors.New("boom")
	if _, err := (&inspector{jails: &stubListService{err: boom}}).Inspect(
		ctx, []string{"web"}, "jail", false); !errors.Is(err, boom) {
		t.Fatalf("jail load error = %v", err)
	}
	if _, err := (&inspector{images: &stubImagesService{listErr: boom}}).Inspect(
		ctx, []string{"demo:latest"}, "image", false); !errors.Is(err, boom) {
		t.Fatalf("image load error = %v", err)
	}
	if _, err := (&inspector{volumes: &stubVolumeService{listErr: boom}}).Inspect(
		ctx, []string{"data"}, "volume", false); !errors.Is(err, boom) {
		t.Fatalf("volume load error = %v", err)
	}

	for _, testCase := range []struct {
		name     string
		datasets zfs.Manager
		used     string
		zfsErr   error
		record   any
		wantErr  bool
		entryID  string
	}{
		{name: "zfs error", datasets: &fakeInspectZFS{err: boom}, wantErr: true},
		{name: "invalid size", datasets: &fakeInspectZFS{used: "bad"}, wantErr: true},
		{name: "negative size", datasets: &fakeInspectZFS{used: "-1"}, wantErr: true},
		{name: "nil datasets", datasets: nil},
		{name: "wrong record", datasets: &fakeInspectZFS{}, record: "bad", wantErr: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			entry := inspectEntry{Type: "jail", Name: "web", Record: jailOutput(jailRecord), dataset: jailRecord.Dataset}
			if testCase.record != nil {
				entry.Record = testCase.record
			}
			subject := &inspector{datasets: testCase.datasets}
			got, err := subject.jailWithSize(ctx, entry)
			if testCase.wantErr {
				if err == nil {
					t.Fatal("jailWithSize returned no error")
				}
				return
			}
			if err != nil || got.Name != "web" {
				t.Fatalf("jailWithSize = %+v, %v", got, err)
			}
		})
	}
	emptyID := inspectEntry{Type: "jail", Name: "web", Record: jailOutputRecord{}}
	if _, err := (&inspector{datasets: &fakeInspectZFS{}}).jailWithSize(ctx, emptyID); err != nil {
		t.Fatalf("empty id size error = %v", err)
	}
}

func TestInspectHandlersFormatsAndErrors(t *testing.T) {
	resetInspectFactory(t)
	service := &stubInspectService{entries: []inspectEntry{
		{Type: "jail", Name: "web", Record: jailOutput(observeJailFixture())},
		{Type: "image", Name: observeImageFixture().Identity, Record: imageOutput(observeImageFixture())},
		{Type: "volume", Name: "data", Record: observeVolumeOutputFixture()},
	}}
	inspectFactory = func() (inspectService, error) { return service, nil }
	newCommand := func(name string, size bool) *cobra.Command {
		command := &cobra.Command{Use: name}
		command.Flags().StringP("format", "f", "", "")
		if size {
			command.Flags().BoolP("size", "s", false, "")
		}
		return command
	}

	t.Run("json", func(t *testing.T) {
		command := newCommand("inspect", true)
		out := &bytes.Buffer{}
		command.SetOut(out)
		_ = command.Flags().Set("format", "json")
		_ = command.Flags().Set("size", "true")
		if err := runInspect(command, []string{"web", "demo:latest", "data"}); err != nil {
			t.Fatalf("runInspect error: %v", err)
		}
		var decoded []map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("decode inspect JSON: %v\n%s", err, out.String())
		}
		if len(decoded) != 3 || decoded[0]["type"] != "jail" || decoded[1]["type"] != "image" ||
			decoded[2]["type"] != "volume" || decoded[0]["workdir"] != "/app" ||
			decoded[1]["config"].(map[string]any)["maintainer"] != "Ops" ||
			strings.Contains(out.String(), "do-not-print") {
			t.Fatalf("inspect JSON = %s", out.String())
		}
		if !service.size || service.kind != "" || strings.Join(service.refs, ",") != "web,demo:latest,data" {
			t.Errorf("service = %+v", service)
		}
	})

	t.Run("table and template", func(t *testing.T) {
		command := newCommand("inspect", false)
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runInspect(command, []string{"web", "demo:latest", "data"}); err != nil {
			t.Fatalf("inspect table error: %v", err)
		}
		requireObserveText(
			t,
			out.String(),
			"TYPE",
			"NAME",
			"SUMMARY",
			"jail",
			"web",
			"running",
			"demo:latest",
			"image",
			"volume",
			"data",
		)
		service.entries = []inspectEntry{{Type: "jail", Name: "web", Record: jailOutput(observeJailFixture())}}
		templateOut := &bytes.Buffer{}
		command.SetOut(templateOut)
		_ = command.Flags().Set("format", "{{.type}} {{.name}}")
		if err := runInspect(command, []string{"web"}); err != nil || templateOut.String() != "jail web\n" {
			t.Fatalf("inspect template err=%v out=%q", err, templateOut.String())
		}
		service.entries = []inspectEntry{
			{Type: "jail", Name: "web", Record: jailOutput(observeJailFixture())},
			{Type: "image", Name: observeImageFixture().Identity, Record: imageOutput(observeImageFixture())},
			{Type: "volume", Name: "data", Record: observeVolumeOutputFixture()},
		}
	})

	for _, grouped := range []struct {
		name string
		run  func(*cobra.Command, []string) error
		kind string
		args []string
	}{
		{name: "jail", run: runJailInspect, kind: "jail", args: []string{"web"}},
		{name: "image", run: runImageInspect, kind: "image", args: []string{"demo:latest"}},
	} {
		t.Run(grouped.name, func(t *testing.T) {
			service.kind = ""
			command := newCommand(grouped.name, grouped.name == "jail")
			service.entries = []inspectEntry{{
				Type: grouped.kind, Name: "web", Record: map[string]any{},
			}}
			command.SetOut(&bytes.Buffer{})
			if grouped.kind == "jail" {
				service.entries[0].Record = jailOutput(observeJailFixture())
			} else {
				service.entries[0].Record = imageOutput(observeImageFixture())
			}
			if err := grouped.run(command, grouped.args); err != nil {
				t.Fatalf("%s inspect error: %v", grouped.name, err)
			}
			if service.kind != grouped.kind {
				t.Errorf("%s kind = %q", grouped.name, service.kind)
			}
		})
	}

	command := newCommand("inspect", true)
	command.SetOut(&bytes.Buffer{})
	if err := runInspect(command, nil); err == nil {
		t.Fatal("inspect accepted no targets")
	}
	if service.calls == 0 {
		t.Fatal("stub service was not called")
	}
	boom := errors.New("boom")
	resetInspectFactory(t)
	inspectFactory = func() (inspectService, error) { return nil, boom }
	if err := runInspect(command, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetInspectFactory(t)
	inspectFactory = func() (inspectService, error) { return &stubInspectService{err: boom}, nil }
	if err := runInspect(command, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetInspectFactory(t)
	inspectFactory = func() (inspectService, error) { return service, nil }
	invalid := newCommand("inspect", false)
	_ = invalid.Flags().Set("format", "{{")
	service.calls = 0
	if err := runInspect(invalid, []string{"web"}); err == nil || service.calls != 0 {
		t.Fatalf("invalid format error=%v calls=%d", err, service.calls)
	}
	service.calls = 0
	service.err = errInspectNotFound
	if err := runInspect(command, []string{"missing"}); !errors.Is(err, errInspectNotFound) {
		t.Fatalf("service missing error = %v", err)
	}
	service.err = nil
	failing := newCommand("inspect", false)
	failing.SetOut(failingWriter{})
	if err := runInspect(failing, []string{"web"}); err == nil {
		t.Fatal("write failure returned no error")
	}
	service.entries = []inspectEntry{{Type: "jail", Name: "web", Record: jailOutput(observeJailFixture())}}
	jailCommandTest := newCommand("jail", true)
	jailCommandTest.SetOut(&bytes.Buffer{})
	if err := runJailInspect(jailCommandTest, []string{"web"}); err != nil {
		t.Fatalf("grouped jail table error: %v", err)
	}
	service.entries = []inspectEntry{{Type: "image", Name: "demo:latest", Record: imageOutput(observeImageFixture())}}
	imageCommandTest := newCommand("image", false)
	imageCommandTest.SetOut(&bytes.Buffer{})
	if err := runImageInspect(imageCommandTest, []string{"demo:latest"}); err != nil {
		t.Fatalf("grouped image table error: %v", err)
	}
}

func TestImageInspectReportsRuntimeDirectiveMetadata(t *testing.T) {
	resetInspectFactory(t)
	active := observeImageFixture()
	active.Digest = "sha256:" + strings.Repeat("a", 64)
	active.Identity = "demo:latest@" + active.Digest
	active.Config.StopSignal = "SIGQUIT"
	active.Config.Volumes = []string{"/data", "/var/lib/app"}
	active.Config.Healthcheck = &jail.Healthcheck{
		Form: jail.CommandExec, Args: []string{"/bin/check", "--quiet"},
		Interval: "1m0s", Timeout: "5s", StartPeriod: "0s", Retries: 0,
	}
	cleared := active
	cleared.Digest = "sha256:" + strings.Repeat("c", 64)
	cleared.Identity = "child:latest@" + cleared.Digest
	cleared.Repository = "child"
	cleared.Config.Healthcheck = nil
	cleared.Config.HealthcheckCleared = true
	entries := []inspectEntry{
		{Type: "image", Name: active.Identity, Record: imageOutput(active)},
		{Type: "image", Name: cleared.Identity, Record: imageOutput(cleared)},
	}
	service := &stubInspectService{entries: entries}
	inspectFactory = func() (inspectService, error) { return service, nil }

	t.Run("table reports active and cleared healthchecks", func(t *testing.T) {
		command := &cobra.Command{Use: "image"}
		command.Flags().StringP("format", "f", "", "")
		out := &bytes.Buffer{}
		command.SetOut(out)
		if err := runImageInspect(command, []string{"demo:latest", "child:latest"}); err != nil {
			t.Fatalf("runImageInspect table error: %v", err)
		}
		requireObserveText(t, out.String(),
			"STOP_SIGNAL", "VOLUMES", "SIGQUIT", "/data,/var/lib/app",
			"exec /bin/check --quiet interval=1m0s timeout=5s start_period=0s retries=0",
			"NONE (cleared)", "SECRET=***",
		)
		if strings.Contains(out.String(), "do-not-print") {
			t.Fatalf("image table leaked an ENV value:\n%s", out.String())
		}
	})

	t.Run("JSON and template expose normalized metadata", func(t *testing.T) {
		jsonCommand := &cobra.Command{Use: "inspect"}
		jsonCommand.Flags().StringP("format", "f", "", "")
		jsonOut := &bytes.Buffer{}
		jsonCommand.SetOut(jsonOut)
		_ = jsonCommand.Flags().Set("format", "json")
		if err := runInspect(jsonCommand, []string{"demo:latest", "child:latest"}); err != nil {
			t.Fatalf("runInspect JSON error: %v", err)
		}
		if strings.Contains(jsonOut.String(), "do-not-print") {
			t.Fatalf("image JSON leaked an ENV value:\n%s", jsonOut.String())
		}
		var decoded []map[string]any
		if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
			t.Fatalf("decode inspect JSON: %v\n%s", err, jsonOut.String())
		}
		activeConfig := decoded[0]["config"].(map[string]any)
		healthcheck := activeConfig["healthcheck"].(map[string]any)
		if activeConfig["stop_signal"] != "SIGQUIT" ||
			activeConfig["healthcheck_cleared"] != false ||
			healthcheck["retries"].(float64) != 0 ||
			healthcheck["interval"] != "1m0s" ||
			len(activeConfig["volumes"].([]any)) != 2 {
			t.Fatalf("active image config = %+v", activeConfig)
		}
		clearedConfig := decoded[1]["config"].(map[string]any)
		if clearedConfig["healthcheck"] != nil || clearedConfig["healthcheck_cleared"] != true {
			t.Fatalf("cleared image config = %+v", clearedConfig)
		}

		templateCommand := &cobra.Command{Use: "inspect"}
		templateCommand.Flags().StringP("format", "f", "", "")
		templateOut := &bytes.Buffer{}
		templateCommand.SetOut(templateOut)
		_ = templateCommand.Flags().Set("format", "{{.config.stop_signal}} {{.config.healthcheck.retries}}")
		service.entries = entries[:1]
		if err := runInspect(templateCommand, []string{"demo:latest"}); err != nil {
			t.Fatalf("runInspect active template error: %v", err)
		}
		if templateOut.String() != "SIGQUIT 0\n" {
			t.Fatalf("active image inspect template = %q", templateOut.String())
		}
		clearedTemplate := &cobra.Command{Use: "inspect"}
		clearedTemplate.Flags().StringP("format", "f", "", "")
		clearedOut := &bytes.Buffer{}
		clearedTemplate.SetOut(clearedOut)
		_ = clearedTemplate.Flags().Set("format", "{{.config.healthcheck_cleared}}")
		service.entries = entries[1:]
		if err := runInspect(clearedTemplate, []string{"child:latest"}); err != nil {
			t.Fatalf("runInspect cleared template error: %v", err)
		}
		if clearedOut.String() != "true\n" {
			t.Fatalf("cleared image inspect template = %q", clearedOut.String())
		}
		service.entries = entries
	})

	t.Run("grouped and top-level image inspection match", func(t *testing.T) {
		top := &cobra.Command{Use: "inspect"}
		top.Flags().StringP("format", "f", "", "")
		topOut := &bytes.Buffer{}
		top.SetOut(topOut)
		_ = top.Flags().Set("format", "json")
		if err := runInspect(top, []string{"demo:latest"}); err != nil {
			t.Fatalf("top-level image inspect error: %v", err)
		}
		grouped := &cobra.Command{Use: "image"}
		grouped.Flags().StringP("format", "f", "", "")
		groupedOut := &bytes.Buffer{}
		grouped.SetOut(groupedOut)
		_ = grouped.Flags().Set("format", "json")
		if err := runImageInspect(grouped, []string{"demo:latest"}); err != nil {
			t.Fatalf("grouped image inspect error: %v", err)
		}
		if topOut.String() != groupedOut.String() {
			t.Fatalf("grouped image inspect differs:\ntop:\n%s\ngrouped:\n%s", topOut.String(), groupedOut.String())
		}
	})

	command := &cobra.Command{Use: "image"}
	command.Flags().StringP("format", "f", "", "")
	out := &bytes.Buffer{}
	command.SetOut(out)
	if err := runImageInspect(command, []string{"demo:latest", "child:latest"}); err != nil {
		t.Fatalf("grouped image table error: %v", err)
	}
	requireObserveText(t, out.String(), "HEALTHCHECK", "NONE (cleared)")
}

func TestInspectFactoryBuildsServiceAndReportsErrors(t *testing.T) {
	defaultFactory := inspectFactory
	resetInspectFactory(t)

	oldList, oldImages, oldVolume := listFactory, imagesFactory, volumeFactory
	t.Cleanup(func() {
		listFactory, imagesFactory, volumeFactory = oldList, oldImages, oldVolume
	})
	boom := errors.New("boom")
	listFactory = func() (listService, error) { return nil, boom }
	if _, err := defaultFactory(); !errors.Is(err, boom) {
		t.Fatalf("list factory error = %v", err)
	}
	listFactory = func() (listService, error) { return &stubListService{}, nil }
	imagesFactory = func() (imagesService, error) { return nil, boom }
	if _, err := defaultFactory(); !errors.Is(err, boom) {
		t.Fatalf("images factory error = %v", err)
	}
	imagesFactory = func() (imagesService, error) { return &stubImagesService{}, nil }
	volumeFactory = func() (volumeService, error) { return nil, boom }
	if _, err := defaultFactory(); !errors.Is(err, boom) {
		t.Fatalf("volume factory error = %v", err)
	}
	volumeFactory = func() (volumeService, error) { return &stubVolumeService{}, nil }
	service, err := defaultFactory()
	if err != nil || service == nil {
		t.Fatalf("inspectFactory = %v, %v", service, err)
	}
}

func TestInspectFormattingHelpers(t *testing.T) {
	if got := joinNonEmpty(" ", "", "a", "b"); got != "a b" || joinNonEmpty(" ", "", " ") != "-" {
		t.Errorf("joinNonEmpty = %q", got)
	}
	cases := []struct {
		row  map[string]any
		want string
	}{
		{row: map[string]any{"type": "jail", "state": "running", "image": "demo:latest", "address": "10.0.0.2"},
			want: "running demo:latest 10.0.0.2"},
		{row: map[string]any{"type": "image", "identity": "demo:latest", "kind": "built", "digest": "sha256:a"},
			want: "demo:latest built sha256:a"},
		{row: map[string]any{"type": "volume", "mountpoint": "/mnt", "driver": "zfs"}, want: "/mnt zfs"},
		{row: map[string]any{"type": "other"}, want: "-"},
	}
	for _, testCase := range cases {
		if got := inspectSummaryCell(testCase.row); got != testCase.want {
			t.Errorf("inspectSummaryCell(%v) = %q, want %q", testCase.row, got, testCase.want)
		}
	}
	fallback := inspectSummaryCell(map[string]any{"type": "image", "repository": "demo", "tag": "latest"})
	if fallback != "demo:latest" {
		t.Errorf("inspectSummaryCell fallback = %q", fallback)
	}

	type sample struct {
		Tagged    string `json:"tagged"`
		Ignored   string `json:"-"`
		Untagged  string
		EmptyName string `json:",omitempty"`
	}
	fields := recordFields(sample{Tagged: "a", Ignored: "b", Untagged: "c", EmptyName: "d"})
	if fields["tagged"] != "a" || fields["untagged"] != "c" || fields["emptyname"] != "d" || len(fields) != 3 {
		t.Errorf("recordFields = %+v", fields)
	}
	if len(inspectColumns("jail")) == 0 || len(inspectColumns("image")) == 0 ||
		len(inspectColumns("volume")) == 0 || len(inspectColumns("")) == 0 {
		t.Error("inspectColumns returned empty columns")
	}
}

func requireObserveText(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}
