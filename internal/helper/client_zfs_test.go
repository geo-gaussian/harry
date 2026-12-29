package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestZFSClientOperations(t *testing.T) {
	var seen []string
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		seen = append(seen, request.Operation)
		results := map[string]string{
			"zfs.ensure_dataset":  `{"created":true}`,
			"zfs.exists":          `{"exists":true}`,
			"zfs.list":            `{"datasets":["zroot/harry"]}`,
			"zfs.snapshot":        `{}`,
			"zfs.snapshot_exists": `{"exists":false}`,
			"zfs.list_snapshots":  `{"snapshots":["base"]}`,
			"zfs.clone":           `{}`,
			"zfs.diff":            `{"entries":[{"path":"/a","kind":"added"},{"path":"/b","kind":"deleted"}]}`,
			"zfs.mount":           `{}`,
			"zfs.unmount":         `{}`,
			"zfs.destroy":         `{}`,
			"zfs.rename":          `{}`,
			"zfs.get_property":    `{"value":"yes"}`,
			"zfs.set_property":    `{}`,
		}
		result, exists := results[request.Operation]
		if !exists {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			OK: true, Result: json.RawMessage(result),
		})
	})
	if _, err := NewZFSClient(nil); err == nil {
		t.Fatal("nil client accepted")
	}
	zfsClient, err := NewZFSClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if created, err := zfsClient.EnsureDataset(ctx, "zroot/harry"); err != nil || !created {
		t.Fatalf("EnsureDataset = %t, %v", created, err)
	}
	if exists, err := zfsClient.Exists(ctx, "zroot/harry"); err != nil || !exists {
		t.Fatalf("Exists = %t, %v", exists, err)
	}
	if list, err := zfsClient.List(ctx); err != nil || len(list) != 1 || list[0] != "zroot/harry" {
		t.Fatalf("List = %v, %v", list, err)
	}
	if err := zfsClient.Snapshot(ctx, "zroot/harry", "base"); err != nil {
		t.Fatal(err)
	}
	if exists, err := zfsClient.SnapshotExists(ctx, "zroot/harry", "base"); err != nil || exists {
		t.Fatalf("SnapshotExists = %t, %v", exists, err)
	}
	if list, err := zfsClient.ListSnapshots(ctx, "zroot/harry"); err != nil || len(list) != 1 || list[0] != "base" {
		t.Fatalf("ListSnapshots = %v, %v", list, err)
	}
	if err := zfsClient.Clone(ctx, "zroot/harry@base", "zroot/harry/clone"); err != nil {
		t.Fatal(err)
	}
	entries, err := zfsClient.DiffEntries(ctx, "zroot/harry@base", "zroot/harry/clone")
	if err != nil || len(entries) != 2 || entries[0].Kind != "added" || entries[1].Path != "/b" {
		t.Fatalf("DiffEntries = %+v, %v", entries, err)
	}
	paths, err := zfsClient.Diff(ctx, "zroot/harry@base", "zroot/harry/clone")
	if err != nil || strings.Join(paths, ",") != "/a,/b" {
		t.Fatalf("Diff = %v, %v", paths, err)
	}
	for name, call := range map[string]func() error{
		"mount":   func() error { return zfsClient.Mount(ctx, "zroot/harry") },
		"unmount": func() error { return zfsClient.Unmount(ctx, "zroot/harry", true) },
		"destroy": func() error { return zfsClient.Destroy(ctx, "zroot/harry", false) },
		"rename":  func() error { return zfsClient.Rename(ctx, "zroot/harry", "zroot/harry2") },
		"set":     func() error { return zfsClient.SetProperty(ctx, "zroot/harry", "harry:mode", "docker") },
	} {
		if err := call(); err != nil {
			t.Fatalf("%s = %v", name, err)
		}
	}
	if value, err := zfsClient.GetProperty(ctx, "zroot/harry", "mounted"); err != nil || value != "yes" {
		t.Fatalf("GetProperty = %q, %v", value, err)
	}
	if len(seen) != 15 {
		t.Fatalf("operations seen = %d %v", len(seen), seen)
	}
}

func TestZFSClientErrorMapping(t *testing.T) {
	cases := []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeNotFound, zfs.ErrNotFound},
		{protocol.CodeConflict, zfs.ErrExists},
		{protocol.CodeBusy, zfs.ErrBusy},
		{protocol.CodeUnauthorized, zfs.ErrPermission},
	}
	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
				request, ok := readClientRequest(conn)
				if !ok {
					return
				}
				writeProto(conn, protocol.Response{
					Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
					Error: &protocol.ErrorDetail{Code: tc.code, Message: "failure"},
				})
			})
			zfsClient, err := NewZFSClient(client)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := zfsClient.Exists(context.Background(), "zroot/harry"); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad"},
		})
	})
	zfsClient, _ := NewZFSClient(client)
	if _, err := zfsClient.Exists(context.Background(), "x"); err == nil {
		t.Fatal("detail error ignored")
	} else if detail, ok := protocol.AsErrorDetail(err); !ok || detail.Code != protocol.CodeInvalidArgument {
		t.Fatalf("detail error = %v", err)
	}
	if _, err := zfsClient.DiffEntries(context.Background(), "a@b", "c"); err == nil {
		t.Fatal("DiffEntries ignored error")
	}
	if _, err := zfsClient.Diff(context.Background(), "a@b", "c"); err == nil {
		t.Fatal("Diff ignored error")
	}
	missing, _ := NewClient(ClientOptions{SocketPath: "/tmp/hp-zfs-missing.sock"})
	missingZFS, _ := NewZFSClient(missing)
	if _, err := missingZFS.Exists(context.Background(), "x"); !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("unavailable error = %v", err)
	}
}
