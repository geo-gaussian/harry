package ops

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

func TestJailBackendCopyStreamAndTreeRoundTrip(t *testing.T) {
	ctx := context.Background()
	operations, _, datasets, _ := jailBackendFixture(t)
	source := t.TempDir()
	datasets.mountpoints["tank/src"] = source
	writeJailBackendFile(t, filepath.Join(source, "etc", "a"), "content")
	if err := os.Symlink("a", filepath.Join(source, "etc", "link")); err != nil {
		t.Fatal(err)
	}
	var stream bytes.Buffer
	if err := operations.CopyOut(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/src", Path: "/etc", Direction: "out", Stream: true,
	}, &stream); err != nil {
		t.Fatalf("CopyOut stream = %v", err)
	}
	dest := t.TempDir()
	datasets.mountpoints["tank/dest"] = dest
	if err := operations.CopyIn(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/dest", Path: "/restored", Direction: "in", Stream: true,
	}, bytes.NewReader(stream.Bytes()), -1, -1); err != nil {
		t.Fatalf("CopyIn stream = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "restored", "etc", "a")); err != nil ||
		string(data) != "content" {
		t.Fatalf("stream restored = %q, %v", data, err)
	}
	var tree bytes.Buffer
	if err := operations.CopyOut(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/src", Path: "/etc", Direction: "out",
	}, &tree); err != nil {
		t.Fatalf("CopyOut tree = %v", err)
	}
	if err := operations.CopyIn(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/dest", Path: "/tree", Direction: "in", BaseName: "etc",
	}, bytes.NewReader(tree.Bytes()), -1, -1); err != nil {
		t.Fatalf("CopyIn tree = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "tree", "a")); err != nil ||
		string(data) != "content" {
		t.Fatalf("tree restored = %q, %v", data, err)
	}
	if got := joinJailCopyPath("/", "/x/y"); got != "/x/y" {
		t.Fatalf("joinJailCopyPath root = %q", got)
	}
	if err := operations.CopyIn(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/dest", Path: "/bad", Direction: "in",
	}, bytes.NewReader([]byte("bad")), -1, -1); err == nil {
		t.Fatal("invalid tree archive accepted")
	}
	if err := operations.CopyOut(ctx, helper.JailCopyParams{
		Ref: "demo", Dataset: "tank/src", Path: "/missing", Direction: "out", Stream: true,
	}, &stream); err == nil {
		t.Fatal("missing copy source accepted")
	}
}

func TestJailBackendCopyErrors(t *testing.T) {
	ctx := context.Background()
	operations, _, datasets, _ := jailBackendFixture(t)
	if err := operations.CopyIn(
		cancelledContext(), helper.JailCopyParams{}, nil, -1, -1,
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled CopyIn = %v", err)
	}
	if err := operations.CopyOut(
		cancelledContext(), helper.JailCopyParams{}, nil,
	); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled CopyOut = %v", err)
	}
	datasets.mounted["tank/no"] = "no"
	if err := operations.CopyIn(
		ctx, helper.JailCopyParams{Dataset: "tank/no"}, bytes.NewReader(nil), -1, -1,
	); !protocolDetailCode(err, protocol.CodeUnavailable) {
		t.Fatalf("unmounted CopyIn = %v", err)
	}
	if err := operations.CopyOut(
		ctx, helper.JailCopyParams{Dataset: "tank/no"}, &bytes.Buffer{},
	); !protocolDetailCode(err, protocol.CodeUnavailable) {
		t.Fatalf("unmounted CopyOut = %v", err)
	}
	datasets.defaultMountpoint = "relative"
	if err := operations.CopyIn(
		ctx, helper.JailCopyParams{Dataset: "tank/x"}, bytes.NewReader(nil), -1, -1,
	); !protocolDetailCode(err, protocol.CodeInvalidPath) {
		t.Fatalf("bad mountpoint CopyIn = %v", err)
	}
	if err := operations.CopyOut(
		ctx, helper.JailCopyParams{Dataset: "tank/x"}, &bytes.Buffer{},
	); !protocolDetailCode(err, protocol.CodeInvalidPath) {
		t.Fatalf("bad mountpoint CopyOut = %v", err)
	}
}

func writeJailBackendFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
