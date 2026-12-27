package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

var transferBoom = errors.New("boom")

type stubExportService struct {
	jailID string
	output string
	err    error
	calls  int
}

func (s *stubExportService) Export(_ context.Context, jailID string, w io.Writer) error {
	s.calls++
	s.jailID = jailID
	if s.output != "" {
		if _, err := io.WriteString(w, s.output); err != nil {
			return err
		}
	}
	return s.err
}

type stubImportService struct {
	record  jail.Image
	options jailimage.ImportOptions
	stdin   string
	err     error
	calls   int
}

func (s *stubImportService) Import(_ context.Context, options jailimage.ImportOptions) (jail.Image, error) {
	s.calls++
	s.options = options
	if options.Stdin != nil {
		data, err := io.ReadAll(options.Stdin)
		if err != nil {
			return jail.Image{}, err
		}
		s.stdin = string(data)
	}
	return s.record, s.err
}

func resetTransferCommandFlags() {
	for _, command := range []*cobra.Command{
		exportCommand, jailExportCommand, importCommand, imageImportCommand,
	} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
		command.SetIn(strings.NewReader(""))
	}
}

func resetTransferCommands(t *testing.T) {
	t.Helper()
	oldExport, oldImport := exportFactory, importFactory
	t.Cleanup(func() {
		exportFactory, importFactory = oldExport, oldImport
		resetTransferCommandFlags()
	})
	resetTransferCommandFlags()
	exportFactory = func() (exportService, error) { return &stubExportService{}, nil }
	importFactory = func() (importService, jailimage.ImportOptions, error) {
		return &stubImportService{}, jailimage.ImportOptions{DatasetRoot: "tank/harry"}, nil
	}
}

func TestExportImportCommandsAndFactories(t *testing.T) {
	for _, command := range []*cobra.Command{exportCommand, jailExportCommand} {
		if !hasFlag(command, "output") || command.RunE == nil {
			t.Errorf("%s flags/output handler missing", command.Name())
		}
	}
	for _, command := range []*cobra.Command{importCommand, imageImportCommand} {
		for _, flag := range []string{"change", "message", "platform"} {
			if !hasFlag(command, flag) {
				t.Errorf("%s missing --%s", command.Name(), flag)
			}
		}
		if command.RunE == nil {
			t.Errorf("%s handler missing", command.Name())
		}
	}
	if !mutatingCommands["export"] || !mutatingCommands["import"] {
		t.Error("export or import is not marked as mutating")
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	export, err := exportFactory()
	if err != nil || export == nil {
		t.Fatalf("exportFactory = %v, %v", export, err)
	}
	importer, options, err := importFactory()
	if err != nil || importer == nil || options.DatasetRoot != "zroot/harry" {
		t.Fatalf("importFactory = %v, %+v, %v", importer, options, err)
	}
	viper.Set("zfs.enabled", "invalid")
	if _, err := exportFactory(); err == nil {
		t.Fatal("exportFactory accepted invalid config")
	}
	if _, _, err := importFactory(); err == nil {
		t.Fatal("importFactory accepted invalid config")
	}
}

func TestExportHandlerWritesStreamAndAtomicFile(t *testing.T) {
	resetTransferCommands(t)
	service := &stubExportService{output: "tar-stream"}
	exportFactory = func() (exportService, error) { return service, nil }
	out := &bytes.Buffer{}
	exportCommand.SetOut(out)
	if err := runExport(exportCommand, []string{"web"}); err != nil {
		t.Fatalf("runExport stream error: %v", err)
	}
	if service.jailID != "web" || service.calls != 1 || out.String() != "tar-stream" {
		t.Errorf("stream export = %+v / %q", service, out.String())
	}
	jailExportCommand.SetOut(out)
	if err := runExport(jailExportCommand, []string{"api"}); err != nil || service.jailID != "api" {
		t.Errorf("grouped export error=%v jail=%q", err, service.jailID)
	}

	resetTransferCommands(t)
	service = &stubExportService{output: "archive-bytes"}
	exportFactory = func() (exportService, error) { return service, nil }
	dir := t.TempDir()
	target := filepath.Join(dir, "export.tar")
	if err := exportCommand.Flags().Set("output", target); err != nil {
		t.Fatal(err)
	}
	if err := runExport(exportCommand, []string{"web"}); err != nil {
		t.Fatalf("runExport file error: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "archive-bytes" {
		t.Fatalf("exported file = %q, %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "export.tar" {
		t.Errorf("export directory residue = %+v, %v", entries, err)
	}

	resetTransferCommands(t)
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := &stubExportService{output: "partial", err: transferBoom}
	exportFactory = func() (exportService, error) { return failed, nil }
	if err := exportCommand.Flags().Set("output", target); err != nil {
		t.Fatal(err)
	}
	if err := runExport(exportCommand, []string{"web"}); !errors.Is(err, transferBoom) {
		t.Fatalf("runExport partial error = %v", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "old" {
		t.Errorf("failed export replaced existing file: %q", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("failed export left temporary file: %+v", entries)
	}
}

func TestExportHandlerValidationsAndErrors(t *testing.T) {
	resetTransferCommands(t)
	for _, args := range [][]string{nil, {}, {"a", "b"}} {
		if err := runExport(exportCommand, args); err == nil {
			t.Errorf("runExport accepted args %v", args)
		}
	}
	if err := exportCommand.Flags().Set("output", ""); err != nil {
		t.Fatal(err)
	}
	if err := runExport(exportCommand, []string{"web"}); err == nil || !strings.Contains(err.Error(), "requires a path") {
		t.Errorf("blank output error = %v", err)
	}
	resetTransferCommandFlags()
	custom := &cobra.Command{Use: "export"}
	custom.Flags().Bool("extra", false, "")
	_ = custom.Flags().Set("extra", "true")
	if err := rejectExportFlags(custom); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("rejectExportFlags error = %v", err)
	}
	if err := runExport(custom, []string{"web"}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("runExport unsupported flag error = %v", err)
	}

	resetTransferCommands(t)
	boom := errors.New("boom")
	exportFactory = func() (exportService, error) { return nil, boom }
	if err := runExport(exportCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Errorf("exportFactory error = %v", err)
	}
	resetTransferCommands(t)
	service := &stubExportService{err: boom}
	exportFactory = func() (exportService, error) { return service, nil }
	if err := runExport(exportCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Errorf("export service error = %v", err)
	}
	resetTransferCommands(t)
	service = &stubExportService{output: "x"}
	exportFactory = func() (exportService, error) { return service, nil }
	exportCommand.SetOut(failingWriter{})
	if err := runExport(exportCommand, []string{"web"}); err == nil {
		t.Error("export stdout failure returned no error")
	}
}

func TestWriteExportFileFailurePaths(t *testing.T) {
	oldCreate, oldRename := createExportTemp, renameExportFile
	t.Cleanup(func() { createExportTemp, renameExportFile = oldCreate, oldRename })

	createExportTemp = func(string, string) (exportFile, error) { return nil, transferBoom }
	if err := writeExportFile(filepath.Join(t.TempDir(), "out.tar"), func(io.Writer) error { return nil }); !errors.Is(
		err,
		transferBoom,
	) {
		t.Errorf("create temp error = %v", err)
	}
	createExportTemp = oldCreate
	renameExportFile = oldRename
	dir := t.TempDir()
	target := filepath.Join(dir, "out.tar")
	if err := writeExportFile(target, func(io.Writer) error { return transferBoom }); !errors.Is(err, transferBoom) {
		t.Errorf("write error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("write failure left files: %+v", entries)
	}

	createExportTemp = func(dir, pattern string) (exportFile, error) {
		file, err := os.CreateTemp(dir, pattern)
		if err != nil {
			return nil, err
		}
		return closeFailExportFile{File: file}, nil
	}
	if err := writeExportFile(target, func(w io.Writer) error {
		_, err := io.WriteString(w, "data")
		return err
	}); !errors.Is(err, transferBoom) {
		t.Errorf("close error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("close failure left files: %+v", entries)
	}

	createExportTemp = oldCreate
	renameExportFile = func(string, string) error { return transferBoom }
	if err := writeExportFile(target, func(w io.Writer) error {
		_, err := io.WriteString(w, "data")
		return err
	}); !errors.Is(err, transferBoom) {
		t.Errorf("rename error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("rename failure left files: %+v", entries)
	}
}

type closeFailExportFile struct {
	*os.File
}

func (f closeFailExportFile) Close() error { return transferBoom }

func TestImportHandlerPassesOptionsAndPrintsIdentity(t *testing.T) {
	resetTransferCommands(t)
	service := &stubImportService{record: jail.Image{Identity: "demo:v1@sha256:abc"}}
	importFactory = func() (importService, jailimage.ImportOptions, error) {
		return service, jailimage.ImportOptions{DatasetRoot: "tank/harry"}, nil
	}
	importCommand.SetIn(strings.NewReader("archive-stdin"))
	if err := importCommand.Flags().Set("change", "ENV A=1,LABEL x=y"); err != nil {
		t.Fatal(err)
	}
	if err := importCommand.Flags().Set("message", "imported"); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	importCommand.SetOut(out)
	if err := runImport(importCommand, []string{"archive.tar", "demo:v1"}); err != nil {
		t.Fatalf("runImport error: %v", err)
	}
	if out.String() != "demo:v1@sha256:abc\n" || service.calls != 1 ||
		service.options.Source != "archive.tar" || service.options.Tag != "demo:v1" ||
		service.options.Message != "imported" || service.options.DatasetRoot != "tank/harry" ||
		strings.Join(service.options.Changes, "|") != "ENV A=1|LABEL x=y" ||
		service.stdin != "archive-stdin" {
		t.Errorf("import output=%q options=%+v stdin=%q", out.String(), service.options, service.stdin)
	}
	resetTransferCommandFlags()
	imageImportCommand.SetIn(strings.NewReader("second"))
	if err := runImport(imageImportCommand, []string{"-"}); err != nil {
		t.Fatalf("grouped runImport error: %v", err)
	}
	if service.calls != 2 || service.options.Tag != "" || service.options.Source != "-" || service.stdin != "second" {
		t.Errorf("grouped import options=%+v stdin=%q", service.options, service.stdin)
	}
}

func TestImportHandlerValidationsAndErrors(t *testing.T) {
	resetTransferCommands(t)
	for _, args := range [][]string{nil, {}, {"a", "b", "c"}} {
		if err := runImport(importCommand, args); err == nil {
			t.Errorf("runImport accepted args %v", args)
		}
	}
	custom := &cobra.Command{Use: "import"}
	custom.Flags().Bool("extra", false, "")
	_ = custom.Flags().Set("extra", "true")
	if err := rejectImportFlags(custom); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("rejectImportFlags error = %v", err)
	}
	if err := runImport(custom, []string{"file"}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("runImport unsupported flag error = %v", err)
	}
	if err := importCommand.Flags().Set("platform", "linux/amd64"); err != nil {
		t.Fatal(err)
	}
	if err := runImport(importCommand, []string{"file"}); err == nil || !strings.Contains(err.Error(), "--platform") {
		t.Errorf("platform rejection error = %v", err)
	}

	resetTransferCommands(t)
	boom := errors.New("boom")
	importFactory = func() (importService, jailimage.ImportOptions, error) {
		return nil, jailimage.ImportOptions{}, boom
	}
	if err := runImport(importCommand, []string{"file"}); !errors.Is(err, boom) {
		t.Errorf("importFactory error = %v", err)
	}
	resetTransferCommands(t)
	service := &stubImportService{err: boom}
	importFactory = func() (importService, jailimage.ImportOptions, error) {
		return service, jailimage.ImportOptions{DatasetRoot: "tank/harry"}, nil
	}
	if err := runImport(importCommand, []string{"file"}); !errors.Is(err, boom) {
		t.Errorf("import service error = %v", err)
	}
	resetTransferCommands(t)
	service = &stubImportService{record: jail.Image{Identity: "demo@sha256:abc"}}
	importFactory = func() (importService, jailimage.ImportOptions, error) {
		return service, jailimage.ImportOptions{DatasetRoot: "tank/harry"}, nil
	}
	importCommand.SetOut(failingWriter{})
	if err := runImport(importCommand, []string{"file"}); err == nil {
		t.Error("import stdout failure returned no error")
	}
}
