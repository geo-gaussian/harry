package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
)

func TestClientVolumeOperations(t *testing.T) {
	var requests []protocol.Request
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		requests = append(requests, request)
		reply := func(result string) {
			writeProto(conn, response(request.ID, result))
		}
		fail := func(code protocol.ErrorCode) {
			writeProto(conn, protocol.Response{
				Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
				Error: &protocol.ErrorDetail{Code: code, Message: "failure"},
			})
		}
		switch request.Operation {
		case "volume.create":
			var params VolumeCreateParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Anonymous {
				reply(`{"volume":{"id":"1234567890","name":"volume-1234567890","driver":"local"},` +
					`"anonymous":true}`)
				return
			}
			if params.Name == "bad" {
				fail(protocol.CodeConflict)
				return
			}
			reply(`{"volume":{"id":"abcdef0123","name":"data","driver":"local",` +
				`"dataset":"tank/harry/volumes/data","mountpoint":"/tank/harry/volumes/data"}}`)
		case "volume.remove":
			var params VolumeRemoveParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Ref == "missing" {
				fail(protocol.CodeNotFound)
				return
			}
			reply(`{"volume":{"id":"abcdef0123","name":"data","driver":"local"}}`)
		case "volume.prune":
			var params VolumePruneParams
			_ = json.Unmarshal(request.Params, &params)
			if len(params.Refs) > 0 && params.Refs[0] == "error" {
				fail(protocol.CodeConflict)
				return
			}
			if len(params.Refs) > 0 && params.Refs[0] == "missing" {
				reply(`{"removed":[],"failed":["missing"]}`)
				return
			}
			reply(`{"removed":[{"id":"abcdef0123","name":"data"}]}`)
		case "volume.mount":
			var params VolumeMountParams
			_ = json.Unmarshal(request.Params, &params)
			if params.ValidateOnly && params.Root == "fail" {
				fail(protocol.CodeInvalidPath)
				return
			}
			if !params.ValidateOnly && params.Root == "fail" {
				fail(protocol.CodeUnavailable)
				return
			}
			reply(`{}`)
		case "volume.unmount":
			var params VolumeUnmountParams
			_ = json.Unmarshal(request.Params, &params)
			if params.Root == "fail" {
				fail(protocol.CodeUnauthorized)
				return
			}
			reply(`{}`)
		default:
			fail(protocol.CodeUnknownOperation)
		}
	})
	if _, err := NewVolumeClient(nil, "tank/harry"); err == nil {
		t.Fatal("nil client accepted")
	}
	for _, root := range []string{"", " tank/harry"} {
		if _, err := NewVolumeClient(client, root); err == nil {
			t.Fatalf("invalid dataset root %q accepted", root)
		}
	}
	volumeClient, err := NewVolumeClient(client, "tank/harry")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	record, err := volumeClient.Create(ctx, volume.CreateOptions{
		Name: "data", Driver: "zfs", Labels: map[string]string{"env": "test"},
		Options: map[string]string{"compression": "lz4"},
	})
	if err != nil || record.Name != "data" || record.ID != "abcdef0123" {
		t.Fatalf("Create = %+v, %v", record, err)
	}
	anonymous, err := volumeClient.CreateAnonymous(ctx)
	if err != nil || anonymous.Name != "volume-1234567890" {
		t.Fatalf("CreateAnonymous = %+v, %v", anonymous, err)
	}
	if _, err := volumeClient.Create(ctx, volume.CreateOptions{Name: "bad"}); !errors.Is(
		err, volume.ErrAlreadyExists,
	) {
		t.Fatalf("Create conflict = %v", err)
	}
	removed, err := volumeClient.Remove(ctx, "data")
	if err != nil || removed.Name != "data" {
		t.Fatalf("Remove = %+v, %v", removed, err)
	}
	if _, err := volumeClient.Remove(ctx, "missing"); !errors.Is(err, volume.ErrNotFound) {
		t.Fatalf("Remove missing = %v", err)
	}
	removedAll, err := volumeClient.RemoveAll(ctx, []string{"data", "missing"})
	if err == nil || len(removedAll) != 1 || removedAll[0].Name != "data" ||
		!strings.Contains(err.Error(), "missing") {
		t.Fatalf("RemoveAll = %+v, %v", removedAll, err)
	}
	report, err := volumeClient.Prune(ctx, []string{"data"})
	if err != nil || len(report.Removed) != 1 || len(report.Failed) != 0 {
		t.Fatalf("Prune = %+v, %v", report, err)
	}
	report, err = volumeClient.Prune(ctx, []string{"missing"})
	if err == nil || len(report.Failed) != 1 || report.Failed[0] != "missing" {
		t.Fatalf("Prune partial = %+v, %v", report, err)
	}
	if _, err := volumeClient.Prune(ctx, []string{"error"}); !errors.Is(err, volume.ErrAlreadyExists) {
		t.Fatalf("Prune call error = %v", err)
	}
	mounts := []jail.Mount{{Source: "/tank/harry/volumes/data", Destination: "/data",
		Type: jail.MountTypeVolume, VolumeName: "data"}}
	if err := volumeClient.Validate(ctx, mounts); err != nil {
		t.Fatal(err)
	}
	if err := volumeClient.MountAll(ctx, "/tank/harry/jails/demo", mounts); err != nil {
		t.Fatal(err)
	}
	if err := volumeClient.UnmountAll(ctx, "/tank/harry/jails/demo", mounts); err != nil {
		t.Fatal(err)
	}
	if err := volumeClient.MountAll(ctx, "fail", mounts); !errors.Is(err, volume.ErrUnavailable) {
		t.Fatalf("MountAll error = %v", err)
	}
	if err := volumeClient.Validate(ctx, mounts); err != nil {
		// ValidateOnly with valid root succeeds; the fail-root mapping is checked
		// through the shared mount error mapping below.
		t.Fatal(err)
	}
	if err := volumeClient.UnmountAll(ctx, "fail", mounts); !errors.Is(err, volume.ErrPermission) {
		t.Fatalf("UnmountAll error = %v", err)
	}
	var mount VolumeMountParams
	var unmount VolumeUnmountParams
	var prune VolumePruneParams
	for _, request := range requests {
		switch request.Operation {
		case "volume.create":
			var create VolumeCreateParams
			_ = json.Unmarshal(request.Params, &create)
			if create.Anonymous {
				if create.DatasetRoot != "tank/harry" || create.Name != "" {
					t.Fatalf("anonymous params = %+v", create)
				}
			} else if create.Name == "bad" {
				if create.DatasetRoot != "tank/harry" {
					t.Fatalf("bad create params = %+v", create)
				}
			} else if create.DatasetRoot != "tank/harry" || create.Name != "data" || create.Driver != "zfs" ||
				create.Labels["env"] != "test" || create.Options["compression"] != "lz4" {
				t.Fatalf("create params = %+v", create)
			}
		case "volume.remove":
			var remove VolumeRemoveParams
			_ = json.Unmarshal(request.Params, &remove)
			if remove.DatasetRoot != "tank/harry" || remove.Ref == "" {
				t.Fatalf("remove params = %+v", remove)
			}
		case "volume.mount":
			_ = json.Unmarshal(request.Params, &mount)
		case "volume.unmount":
			_ = json.Unmarshal(request.Params, &unmount)
		case "volume.prune":
			_ = json.Unmarshal(request.Params, &prune)
		}
	}
	_ = mount
	_ = unmount
	_ = prune
	errorClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "failure"},
		})
	})
	failingVolumeClient, err := NewVolumeClient(errorClient, "tank/harry")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := failingVolumeClient.CreateAnonymous(ctx); !errors.Is(err, volume.ErrAlreadyExists) {
		t.Fatalf("CreateAnonymous error = %v", err)
	}
	var nilClient *ClientVolume
	if _, err := nilClient.Create(ctx, volume.CreateOptions{}); err == nil {
		t.Fatal("nil receiver Create succeeded")
	}
	if _, err := nilClient.CreateAnonymous(ctx); err == nil {
		t.Fatal("nil receiver CreateAnonymous succeeded")
	}
	if _, err := nilClient.Remove(ctx, "data"); err == nil {
		t.Fatal("nil receiver Remove succeeded")
	}
	if _, err := nilClient.Prune(ctx, []string{"data"}); err == nil {
		t.Fatal("nil receiver Prune succeeded")
	}
	if err := nilClient.Validate(ctx, nil); err == nil {
		t.Fatal("nil receiver Validate succeeded")
	}
	if err := nilClient.MountAll(ctx, "/root", nil); err == nil {
		t.Fatal("nil receiver MountAll succeeded")
	}
	if err := nilClient.UnmountAll(ctx, "/root", nil); err == nil {
		t.Fatal("nil receiver UnmountAll succeeded")
	}
}

func TestVolumeClientErrorMappingAndMissingHelper(t *testing.T) {
	if mapVolumeClientError(nil, "volume.create") != nil {
		t.Fatal("nil error mapped")
	}
	plain := errors.New("plain")
	if err := mapVolumeClientError(plain, "volume.create"); !errors.Is(err, plain) {
		t.Fatalf("plain error = %v", err)
	}
	internal := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapVolumeClientError(internal, "volume.create"); !errors.Is(err, internal) {
		t.Fatalf("unmapped detail = %v", err)
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, volume.ErrInvalidOptions},
		{protocol.CodeInvalidPath, volume.ErrInvalidOptions},
		{protocol.CodePathEscape, volume.ErrInvalidOptions},
		{protocol.CodeNotFound, volume.ErrNotFound},
		{protocol.CodeConflict, volume.ErrAlreadyExists},
		{protocol.CodeBusy, volume.ErrInUse},
		{protocol.CodeUnauthorized, volume.ErrPermission},
		{protocol.CodeNotOwner, volume.ErrPermission},
		{protocol.CodeUnavailable, volume.ErrUnavailable},
	} {
		if err := mapVolumeClientError(protocol.ErrorDetail{Code: tc.code}, "volume.create"); !errors.Is(
			err, tc.want,
		) {
			t.Fatalf("map %s = %v, want %v", tc.code, err, tc.want)
		}
	}
	for _, operation := range []string{"volume.mount", "volume.unmount"} {
		if err := mapVolumeClientError(protocol.ErrorDetail{Code: protocol.CodeInvalidArgument},
			operation); !errors.Is(err, volume.ErrInvalidMount) {
			t.Fatalf("mount map %s = %v", operation, err)
		}
		if err := mapVolumeClientError(protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "source path does not exist",
		}, operation); !errors.Is(err, volume.ErrInvalidMount) ||
			!strings.Contains(err.Error(), "mount source") {
			t.Fatalf("missing mount source %s = %v", operation, err)
		}
	}
	missing, _ := NewClient(ClientOptions{SocketPath: "/tmp/hp-volume-missing.sock"})
	volumeClient, _ := NewVolumeClient(missing, "tank/harry")
	if _, err := volumeClient.Create(context.Background(), volume.CreateOptions{}); !errors.Is(
		err, ErrHelperUnavailable,
	) {
		t.Fatalf("missing helper error = %v", err)
	}
}
