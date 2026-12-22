package jail

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStateConstants(t *testing.T) {
	cases := map[string]State{
		"running":  StateRunning,
		"stopped":  StateStopped,
		"creating": StateCreating,
		"removing": StateRemoving,
		"paused":   StatePaused,
		"exited":   StateExited,
		"error":    StateError,
		"partial":  StatePartial,
	}
	for want, got := range cases {
		if string(got) != want {
			t.Errorf("State constant = %q, want %q", got, want)
		}
	}
}

func TestRuntimeModeConstants(t *testing.T) {
	cases := map[string]RuntimeMode{
		"entry-point": RuntimeEntryPoint,
		"run-control": RuntimeRunControl,
	}
	for want, got := range cases {
		if string(got) != want {
			t.Errorf("RuntimeMode constant = %q, want %q", got, want)
		}
	}
}

func TestNetworkModeConstants(t *testing.T) {
	if NetworkLoopbackAlias != "loopback-alias" {
		t.Errorf("NetworkLoopbackAlias = %q, want %q", NetworkLoopbackAlias, "loopback-alias")
	}
}

func TestRestartPolicyConstants(t *testing.T) {
	cases := map[string]RestartPolicy{
		"no":             RestartNo,
		"always":         RestartAlways,
		"on-failure":     RestartOnFailure,
		"unless-stopped": RestartUnlessStopped,
	}
	for want, got := range cases {
		if string(got) != want {
			t.Errorf("RestartPolicy constant = %q, want %q", got, want)
		}
	}
}

func TestJailJSONRoundtrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	j := Jail{
		ID:            "abc123",
		Name:          "test-jail",
		Image:         ImageRef{Identity: "freebsd:14.5-RELEASE@sha256:0000", Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:0000"},
		Hostname:      "test",
		State:         StateRunning,
		RuntimeMode:   RuntimeEntryPoint,
		NetworkMode:   NetworkLoopbackAlias,
		Address:       "10.0.0.2",
		Command:       []string{"/bin/sh"},
		RestartPolicy: RestartAlways,
		Dataset:       "zroot/azkaban/test-jail",
		ConfigPath:    "/var/db/harry-potter/test-jail.json",
		CreatedAt:     now,
	}

	data, err := json.Marshal(j)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded Jail
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if decoded.ID != j.ID {
		t.Errorf("ID = %q, want %q", decoded.ID, j.ID)
	}
	if decoded.State != j.State {
		t.Errorf("State = %q, want %q", decoded.State, j.State)
	}
	if decoded.RestartPolicy != j.RestartPolicy {
		t.Errorf("RestartPolicy = %q, want %q", decoded.RestartPolicy, j.RestartPolicy)
	}
	if decoded.Image != j.Image {
		t.Errorf("Image = %+v, want %+v", decoded.Image, j.Image)
	}
	if decoded.RuntimeMode != j.RuntimeMode {
		t.Errorf("RuntimeMode = %q, want %q", decoded.RuntimeMode, j.RuntimeMode)
	}
	if decoded.NetworkMode != j.NetworkMode {
		t.Errorf("NetworkMode = %q, want %q", decoded.NetworkMode, j.NetworkMode)
	}
	if decoded.Address != j.Address {
		t.Errorf("Address = %q, want %q", decoded.Address, j.Address)
	}
}

func TestImageJSONRoundtrip(t *testing.T) {
	image := Image{
		Identity:        "freebsd:14.5-RELEASE@sha256:0000",
		Repository:      "freebsd",
		Tag:             "14.5-RELEASE",
		Digest:          "sha256:0000",
		SourceURL:       "https://download.freebsd.org/releases/amd64/amd64/14.5-RELEASE/base.txz",
		Checksum:        "sha256:0000",
		SizeBytes:       123456789,
		Architecture:    "amd64",
		Release:         "14.5-RELEASE-p5",
		Dataset:         "zroot/azkaban/potions/freebsd_3A14.5-RELEASE_40sha256_3A0000",
		Snapshot:        "base",
		EncodingVersion: 1,
		CreatedAt:       time.Now().UTC().Truncate(time.Second),
	}

	data, err := json.Marshal(image)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded Image
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if decoded.Identity != image.Identity {
		t.Errorf("Identity = %q, want %q", decoded.Identity, image.Identity)
	}
	if decoded.SizeBytes != image.SizeBytes {
		t.Errorf("SizeBytes = %d, want %d", decoded.SizeBytes, image.SizeBytes)
	}
	if decoded.EncodingVersion != image.EncodingVersion {
		t.Errorf("EncodingVersion = %d, want %d", decoded.EncodingVersion, image.EncodingVersion)
	}
	if decoded.Snapshot != image.Snapshot {
		t.Errorf("Snapshot = %q, want %q", decoded.Snapshot, image.Snapshot)
	}
}

func TestMountConstants(t *testing.T) {
	cases := map[string]string{
		"volume": MountTypeVolume, "bind": MountTypeBind,
		"explicit": MountOriginExplicit, "volumes-from": MountOriginVolumesFrom,
		"image-volume": MountOriginImageVolume,
	}
	got := map[string]string{
		"volume": MountTypeVolume, "bind": MountTypeBind,
		"explicit": MountOriginExplicit, "volumes-from": MountOriginVolumesFrom,
		"image-volume": MountOriginImageVolume,
	}
	for want, value := range cases {
		if got[want] != value {
			t.Errorf("mount constant %q = %q, want %q", want, got[want], value)
		}
	}
}

func TestPhase3JSONRoundtrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	j := Jail{
		ID: "a1b2c3d4e5", Name: "demo", State: StateRunning,
		StopSignal: "SIGTERM", StopTimeout: 10,
		AppliedResources: ResourceConfig{CPUs: "1", Memory: "256m", PidsLimit: 64},
		Mounts: []Mount{{
			Source: "dataset", Destination: "/data", Type: MountTypeVolume,
			VolumeName: "data", Origin: MountOriginExplicit, ReadOnly: true,
		}},
		CreatedAt: now,
	}
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatalf("Jail Marshal error: %v", err)
	}
	var decoded Jail
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Jail Unmarshal error: %v", err)
	}
	if decoded.StopSignal != j.StopSignal || decoded.StopTimeout != j.StopTimeout ||
		decoded.AppliedResources != j.AppliedResources || len(decoded.Mounts) != 1 ||
		decoded.Mounts[0] != j.Mounts[0] {
		t.Errorf("decoded Jail = %+v, want %+v", decoded, j)
	}

	image := Image{
		Identity: "demo:latest@sha256:" + strings.Repeat("a", 64),
		Config: ImageConfig{
			StopSignal: "SIGQUIT",
			Healthcheck: &Healthcheck{
				Form: CommandShell, Command: "check", Interval: "30s",
				Timeout: "5s", StartPeriod: "0s", Retries: 3,
			},
			HealthcheckCleared: false,
			Volumes:            []string{"/data"},
		},
	}
	data, err = json.Marshal(image)
	if err != nil {
		t.Fatalf("Image Marshal error: %v", err)
	}
	var decodedImage Image
	if err := json.Unmarshal(data, &decodedImage); err != nil {
		t.Fatalf("Image Unmarshal error: %v", err)
	}
	if decodedImage.Config.StopSignal != image.Config.StopSignal ||
		decodedImage.Config.Healthcheck == nil ||
		decodedImage.Config.Healthcheck.Form != image.Config.Healthcheck.Form ||
		decodedImage.Config.Healthcheck.Command != image.Config.Healthcheck.Command ||
		decodedImage.Config.Healthcheck.Interval != image.Config.Healthcheck.Interval ||
		decodedImage.Config.Healthcheck.Timeout != image.Config.Healthcheck.Timeout ||
		decodedImage.Config.Healthcheck.StartPeriod != image.Config.Healthcheck.StartPeriod ||
		decodedImage.Config.Healthcheck.Retries != image.Config.Healthcheck.Retries ||
		len(decodedImage.Config.Volumes) != 1 || decodedImage.Config.Volumes[0] != "/data" {
		t.Errorf("decoded Image config = %+v", decodedImage.Config)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("raw unmarshal: %v", err)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw["config"], &config); err != nil {
		t.Fatalf("config unmarshal: %v", err)
	}
	for _, field := range []string{"stop_signal", "healthcheck", "volumes"} {
		if _, ok := config[field]; !ok {
			t.Errorf("config JSON missing %q: %s", field, data)
		}
	}

	volume := Volume{
		ID: "d1e2f3a4b5", Name: "data", Driver: "zfs", Dataset: "zroot/volumes/data",
		Mountpoint: "/zroot/volumes/data", SizeBytes: 1024, Anonymous: true,
		CreatedAt: now,
	}
	data, err = json.Marshal(volume)
	if err != nil {
		t.Fatalf("Volume Marshal error: %v", err)
	}
	var decodedVolume Volume
	if err := json.Unmarshal(data, &decodedVolume); err != nil {
		t.Fatalf("Volume Unmarshal error: %v", err)
	}
	if decodedVolume.ID != volume.ID || decodedVolume.Dataset != volume.Dataset ||
		decodedVolume.SizeBytes != volume.SizeBytes || decodedVolume.Anonymous != volume.Anonymous {
		t.Errorf("decoded Volume = %+v", decodedVolume)
	}
}

func TestJailOmitEmptyFields(t *testing.T) {
	j := Jail{
		ID:        "x",
		Name:      "minimal",
		Image:     ImageRef{Identity: "freebsd:14.5-RELEASE@sha256:0000"},
		Hostname:  "minimal",
		State:     StateStopped,
		Command:   []string{"/bin/sh"},
		CreatedAt: time.Now(),
	}

	data, err := json.Marshal(j)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	for _, field := range []string{"jid", "exit_code", "entrypoint", "user", "work_dir",
		"env", "labels", "mounts", "networks", "ports", "started_at", "finished_at",
		"stop_signal", "stop_timeout"} {
		if _, present := raw[field]; present {
			t.Errorf("field %q should be omitted when zero, but it was present in JSON", field)
		}
	}
}

func TestNetworkJSONRoundtrip(t *testing.T) {
	n := Network{
		ID:     "net1",
		Name:   "bridge0",
		Driver: "bridge",
		Subnet: "10.0.0.0/24",
		IPv6:   false,
	}

	data, err := json.Marshal(n)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded Network
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if decoded.Name != n.Name {
		t.Errorf("Name = %q, want %q", decoded.Name, n.Name)
	}
	if decoded.Driver != n.Driver {
		t.Errorf("Driver = %q, want %q", decoded.Driver, n.Driver)
	}
}

func TestVolumeJSONRoundtrip(t *testing.T) {
	v := Volume{
		Name:       "data",
		Driver:     "local",
		Mountpoint: "/var/db/harry-potter/volumes/data",
		Scope:      "local",
	}

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded Volume
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if decoded.Name != v.Name {
		t.Errorf("Name = %q, want %q", decoded.Name, v.Name)
	}
	if decoded.Mountpoint != v.Mountpoint {
		t.Errorf("Mountpoint = %q, want %q", decoded.Mountpoint, v.Mountpoint)
	}
}
