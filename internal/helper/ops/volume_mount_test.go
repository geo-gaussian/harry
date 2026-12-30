package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
)

func TestVolumeHandlerMountAndUnmount(t *testing.T) {
	ctx := context.Background()
	backend := &fakeVolumeBackend{}
	registry, framework, _ := volumeHandlerFixture(t, backend)
	saveVolumeOwnership(t, framework,
		volumeOwnershipRecord("abcdef0123", "data", 1000),
		volumeOwnershipRecord("1234567890", "foreign", 2000),
		volumeOwnershipRecord("fedcba9876", strings.Repeat("a", 250), 1000),
	)
	_ = framework
	volumeMounts := []jail.Mount{
		{Source: "/tank/harry/volumes/data", Destination: "/data", Type: jail.MountTypeVolume,
			VolumeName: "data"},
		{Source: "/srv/data", Destination: "/bind", Type: jail.MountTypeBind},
	}
	result, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	})
	if err != nil || result == nil || backend.mountRoot != "/tank/harry/jails/demo" ||
		len(backend.validateMounts) != 2 || backend.validatePeer.UID != 1000 {
		t.Fatalf("mount = %+v, %v backend=%+v", result, err, backend)
	}
	backend.mountRoot = ""
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Mounts: volumeMounts, ValidateOnly: true,
	}); err != nil || backend.mountRoot != "" {
		t.Fatalf("validate-only mount = %v root=%q", err, backend.mountRoot)
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
		ValidateOnly: true,
	}); err != nil {
		t.Fatalf("validate-only with root = %v", err)
	}
	invalidMounts := []struct {
		params helper.VolumeMountParams
		code   protocol.ErrorCode
	}{
		{helper.VolumeMountParams{DatasetRoot: "outside", Root: "/tank/harry/jails/demo"},
			protocol.CodeUnauthorized},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "relative"},
			protocol.CodeInvalidPath},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/"},
			protocol.CodeInvalidPath},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/other"},
			protocol.CodeUnauthorized},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/\x00"},
			protocol.CodeInvalidPath},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "relative", ValidateOnly: true},
			protocol.CodeInvalidPath},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeVolume, VolumeName: "", Source: "/tank/harry/volumes/data",
			Destination: "/data",
		}}}, protocol.CodeInvalidArgument},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeVolume, VolumeName: "missing", Source: "/tank/harry/volumes/missing",
			Destination: "/data",
		}}}, protocol.CodeNotFound},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeVolume, VolumeName: "foreign", Source: "/tank/harry/volumes/foreign",
			Destination: "/data",
		}}}, protocol.CodeNotOwner},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeVolume, VolumeName: "data", Source: "/tank/harry/volumes/other",
			Destination: "/data",
		}}}, protocol.CodeInvalidArgument},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeBind, Source: "/srv/data", Destination: "/bind", VolumeName: "data",
		}}}, protocol.CodeInvalidArgument},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: "unsupported", Source: "/srv/data", Destination: "/bind",
		}}}, protocol.CodeInvalidArgument},
		{helper.VolumeMountParams{DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: []jail.Mount{{
			Type: jail.MountTypeVolume, VolumeName: strings.Repeat("a", 250),
			Source: "/tank/harry/volumes/" + strings.Repeat("a", 250), Destination: "/data",
		}}}, protocol.CodeInvalidArgument},
	}
	for _, tc := range invalidMounts {
		if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", tc.params); errorCodeOf(
			err,
		) != tc.code {
			t.Fatalf("invalid mount %+v = %v", tc.params, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("volume.mount", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("mount decode error = %v", err)
	}
	backend.validateErr = errors.New("validate failed")
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	}); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("validate backend error = %v", err)
	}
	backend.validateErr = nil
	backend.mountErr = volume.ErrInvalidMount
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("mount backend error = %v", err)
	}
	backend.mountErr = nil
	unlock, err := framework.Locks().Acquire(ctx, "volume:mount:/tank/harry/jails/demo")
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := volumeDispatch(t, registry, canceled, 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled mount = %v", err)
	}
	unlock()
	backend.unmountErr = errors.New("unmount failed")
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.unmount", helper.VolumeUnmountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	}); errorCodeOf(err) != protocol.CodeInternal || backend.unmountRoot != "/tank/harry/jails/demo" {
		t.Fatalf("unmount error = %v root=%q", err, backend.unmountRoot)
	}
	backend.unmountErr = nil
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.unmount", helper.VolumeUnmountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo", Mounts: volumeMounts,
	}); err != nil {
		t.Fatalf("unmount = %v", err)
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.unmount", helper.VolumeUnmountParams{
		DatasetRoot: "outside", Root: "/tank/harry/jails/demo",
	}); errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("invalid unmount dataset = %v", err)
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.unmount", helper.VolumeUnmountParams{
		DatasetRoot: "tank/harry", Root: "relative",
	}); errorCodeOf(err) != protocol.CodeInvalidPath {
		t.Fatalf("invalid unmount root = %v", err)
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("volume.unmount", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("unmount decode error = %v", err)
	}
}

func TestVolumeHandlerMountCorruptOwnership(t *testing.T) {
	backend := &fakeVolumeBackend{}
	registry, _, dir := volumeHandlerFixture(t, backend)
	if err := os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := volumeDispatch(t, registry, context.Background(), 1000, "volume.mount", helper.VolumeMountParams{
		DatasetRoot: "tank/harry", Root: "/tank/harry/jails/demo",
	}); err == nil {
		t.Fatal("corrupt ownership mount succeeded")
	}
}
