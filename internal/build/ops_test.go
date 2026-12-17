package build

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

func TestAbsolutePathFailureBranches(t *testing.T) {
	old := absolutePath
	absolutePath = func(string) (string, error) { return "", errors.New("abs failed") }
	defer func() { absolutePath = old }()
	if _, err := NewContextReader("relative", jailfile.ModeDocker); err == nil {
		t.Error("NewContextReader accepted an unresolvable relative root")
	}
	if _, err := resolveDestination("relative", "/app"); err == nil {
		t.Error("resolveDestination accepted an unresolvable relative root")
	}
	tarData := makeTar(t, tarSpec{name: "file", body: "x"})
	if err := NewArchiveHandler().Extract(context.Background(), bytes.NewReader(tarData), "relative",
		ExtractOptions{Mode: jailfile.ModeDocker}); err == nil {
		t.Error("Extract accepted an unresolvable relative destination")
	}
	reader := &DirectoryReader{root: t.TempDir(), mode: jailfile.ModeDocker, ops: defaultFileOps()}
	if _, err := ApplyCopy(context.Background(), reader, jailfile.Instruction{
		Kind: "COPY", Args: []string{"file", "/out"},
	}, ApplyOptions{Mode: jailfile.ModeDocker, DestinationRoot: "relative",
		ops: ownerTrackingOps(new([]ownershipRecord))}); err == nil {
		t.Error("ApplyCopy accepted an unresolvable image root")
	}
}

func TestFileOperationHelpers(t *testing.T) {
	ops := defaultFileOps()
	if ops == nil || ops.open == nil || ops.create == nil {
		t.Fatal("defaultFileOps has nil file operations")
	}
	if effectiveFileOps(nil) == nil {
		t.Error("effectiveFileOps(nil) returned nil")
	}
	custom := &fileOps{}
	if effectiveFileOps(custom) != custom {
		t.Error("effectiveFileOps did not keep the provided operations")
	}

	path := filepath.Join(t.TempDir(), "file")
	writer, err := createOSFile(path, 0o600)
	if err != nil {
		t.Fatalf("createOSFile error: %v", err)
	}
	if _, err := writer.Write([]byte("data")); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	reader, err := openOSFile(path)
	if err != nil {
		t.Fatalf("openOSFile error: %v", err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close reader: %v", err)
	}
	if string(data) != "data" {
		t.Errorf("read data = %q, want data", data)
	}
	if _, err := openOSFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("openOSFile accepted a missing file")
	}
	if _, err := createOSFile(filepath.Join(t.TempDir(), "missing", "file"), 0o600); err == nil {
		t.Error("createOSFile accepted a missing directory")
	}
}
