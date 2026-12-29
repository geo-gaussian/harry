package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	imagepkg "github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeImageStream struct {
	input         io.Reader
	readerStream  uint32
	readerChannel protocol.Channel
	frames        []protocol.StreamFrame
	sendErr       error
	failAfter     int
	sendCalls     int
}

func (s *fakeImageStream) Reader(stream uint32, channel protocol.Channel) io.Reader {
	s.readerStream, s.readerChannel = stream, channel
	return s.input
}

func (s *fakeImageStream) SendStream(_ context.Context, frame protocol.StreamFrame) error {
	s.sendCalls++
	if s.sendErr != nil && (s.failAfter == 0 || s.sendCalls > s.failAfter) {
		return s.sendErr
	}
	s.frames = append(s.frames, frame)
	return nil
}

type fakeImageBackend struct {
	materializeParams  helper.ImageMaterializeParams
	materializeArchive []byte
	materializeTemp    string
	materializeResult  jail.Image
	materializeErr     error

	removeParams helper.ImageRemoveParams
	removeErr    error

	commitParams helper.ImageCommitParams
	commitResult helper.ImageLayerResult
	commitErr    error

	diffParams helper.ImageDiffParams
	diffResult []jailimage.DiffEntry
	diffErr    error

	exportParams helper.ImageExportParams
	exportData   []byte
	exportErr    error

	importParams  helper.ImageImportParams
	importArchive []byte
	importTemp    string
	importResult  helper.ImageLayerResult
	importErr     error
}

func (b *fakeImageBackend) Materialize(
	_ context.Context, params helper.ImageMaterializeParams, archive io.Reader, tempDir string,
) (jail.Image, error) {
	b.materializeParams = params
	b.materializeTemp = tempDir
	if archive != nil {
		b.materializeArchive, _ = io.ReadAll(archive)
	}
	return b.materializeResult, b.materializeErr
}

func (b *fakeImageBackend) Remove(_ context.Context, params helper.ImageRemoveParams) error {
	b.removeParams = params
	return b.removeErr
}

func (b *fakeImageBackend) Commit(
	_ context.Context, params helper.ImageCommitParams,
) (helper.ImageLayerResult, error) {
	b.commitParams = params
	return b.commitResult, b.commitErr
}

func (b *fakeImageBackend) Diff(
	_ context.Context, params helper.ImageDiffParams,
) ([]jailimage.DiffEntry, error) {
	b.diffParams = params
	return b.diffResult, b.diffErr
}

func (b *fakeImageBackend) Export(
	_ context.Context, params helper.ImageExportParams, w io.Writer,
) error {
	b.exportParams = params
	if b.exportErr != nil {
		return b.exportErr
	}
	if len(b.exportData) > 0 {
		_, err := w.Write(b.exportData)
		return err
	}
	return nil
}

func (b *fakeImageBackend) Import(
	_ context.Context, params helper.ImageImportParams, archive io.Reader, tempDir string,
) (helper.ImageLayerResult, error) {
	b.importParams = params
	b.importTemp = tempDir
	if archive != nil {
		b.importArchive, _ = io.ReadAll(archive)
	}
	return b.importResult, b.importErr
}

func imageTestRegistry(
	t *testing.T, policy *helper.Policy, backend *fakeImageBackend,
) *Registry {
	t.Helper()
	framework, _, _ := testFramework(t)
	if policy != nil {
		framework.policy = policy
	} else {
		framework.policy.Managed.Datasets = []string{"tank/harry"}
		framework.policy.State.Dir = t.TempDir()
		framework.policy.Limits.MaxStreamBytes = 4
	}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &ImageHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry
}

func imageDispatch(
	t *testing.T, registry *Registry, ctx context.Context, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000}, registryRequest(operation, string(raw)))
}

func imageStreamContext(stream *fakeImageStream) context.Context {
	if stream == nil {
		return context.Background()
	}
	return helper.WithRequestStream(context.Background(), stream)
}

func TestImageHandlerRegistrationAndConstruction(t *testing.T) {
	if _, err := NewImageHandler(nil); err == nil {
		t.Fatal("nil runner accepted")
	}
	handler, err := NewImageHandler(runner.NewFake())
	if err != nil || handler == nil {
		t.Fatalf("NewImageHandler = %v, %v", handler, err)
	}
	operations, ok := handler.backend.(*imageOperations)
	if !ok || operations.datasets == nil || operations.jails == nil || operations.extractor == nil ||
		operations.importLimit != jailimage.MaxImportArchiveBytes {
		t.Fatalf("backend = %#v", handler.backend)
	}
	var nilHandler *ImageHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&ImageHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := handler.Register(nil); err == nil {
		t.Fatal("handler registered on nil registry")
	}
	registry := imageTestRegistry(t, nil, &fakeImageBackend{})
	if err := handler.Register(registry); err == nil {
		t.Fatal("duplicate image registration accepted")
	}
}

func TestImageHandlerMaterializeRemoveAndCommit(t *testing.T) {
	backend := &fakeImageBackend{
		materializeResult: jail.Image{Identity: "image"}, materializeErr: nil,
		commitResult: helper.ImageLayerResult{
			Image: jail.Image{Identity: "demo:latest"}, Layer: jail.Layer{Identity: "layer"},
		},
	}
	registry := imageTestRegistry(t, nil, backend)
	stream := &fakeImageStream{input: bytes.NewBufferString("archive")}
	params := helper.ImageMaterializeParams{
		DatasetRoot: "tank/harry", Identity: "freebsd:14.5-RELEASE@sha256:" + strings64('a'),
	}
	result, err := imageDispatch(t, registry, imageStreamContext(stream), "image.materialize", params)
	if err != nil || result.(helper.ImageRecordResult).Image.Identity != "image" ||
		string(backend.materializeArchive) != "archive" || backend.materializeTemp == "" ||
		backend.materializeParams.DatasetRoot != "tank/harry" ||
		stream.readerStream != 1 || stream.readerChannel != protocol.ChannelData {
		t.Fatalf("materialize = %+v, %v backend=%+v", result, err, backend)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(nil), "image.materialize",
		params); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("missing stream materialize = %v", err)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.materialize",
		helper.ImageMaterializeParams{DatasetRoot: "other"}); errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("unmanaged materialize = %v", err)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.materialize",
		map[string]any{"extra": true}); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("materialize unknown field = %v", err)
	}
	backend.materializeErr = jailimage.ErrInvalidOptions
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.materialize",
		params); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("materialize backend error = %v", err)
	}

	removeParams := helper.ImageRemoveParams{
		Identity: "demo:latest@sha256:" + strings64('b'), Datasets: []string{"tank/harry/images/x"},
	}
	backend.removeErr = nil
	if _, err := imageDispatch(t, registry, context.Background(), "image.remove",
		removeParams); err != nil || backend.removeParams.Identity != removeParams.Identity {
		t.Fatalf("remove = %v backend=%+v", err, backend)
	}
	invalidRemove := []struct {
		params helper.ImageRemoveParams
		code   protocol.ErrorCode
	}{
		{helper.ImageRemoveParams{}, protocol.CodeInvalidArgument},
		{helper.ImageRemoveParams{Identity: "bad identity", Datasets: []string{"tank/harry/x"}},
			protocol.CodeInvalidArgument},
		{helper.ImageRemoveParams{Identity: removeParams.Identity}, protocol.CodeInvalidArgument},
		{helper.ImageRemoveParams{Identity: removeParams.Identity, Datasets: []string{"other/x"}},
			protocol.CodeUnauthorized},
	}
	for _, tc := range invalidRemove {
		_, err := imageDispatch(t, registry, context.Background(), "image.remove", tc.params)
		if errorCodeOf(err) != tc.code {
			t.Fatalf("remove invalid %+v = %v, want %s", tc.params, err, tc.code)
		}
	}
	backend.removeErr = errors.New("remove failed")
	if _, err := imageDispatch(t, registry, context.Background(), "image.remove",
		removeParams); err == nil {
		t.Fatal("remove ignored backend error")
	}
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest("image.remove", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("remove decode error = %v", err)
	}

	commitParams := helper.ImageCommitParams{
		Jail: jail.Jail{ID: "jail-1", Dataset: "tank/harry/jails/demo"},
		Base: jail.Image{Identity: "base", Dataset: "tank/harry/images/base"},
		Tag:  "demo:latest", DatasetRoot: "tank/harry",
	}
	result, err = imageDispatch(t, registry, context.Background(), "image.commit", commitParams)
	if err != nil || result.(helper.ImageLayerResult).Image.Identity != "demo:latest" ||
		backend.commitParams.Tag != "demo:latest" {
		t.Fatalf("commit = %+v, %v backend=%+v", result, err, backend)
	}
	for _, dataset := range []string{"other", ""} {
		invalid := commitParams
		invalid.DatasetRoot = dataset
		_, err := imageDispatch(t, registry, context.Background(), "image.commit", invalid)
		code := errorCodeOf(err)
		if code != protocol.CodeInvalidArgument && code != protocol.CodeUnauthorized {
			t.Fatalf("commit invalid root %q = %v", dataset, err)
		}
	}
	invalidJail := commitParams
	invalidJail.Jail.Dataset = "other/jail"
	_, callErr1 := imageDispatch(t, registry, context.Background(), "image.commit", invalidJail)
	if errorCodeOf(callErr1) != protocol.CodeUnauthorized {
		t.Fatalf("commit invalid jail = %v", err)
	}
	invalidBase := commitParams
	invalidBase.Base.Dataset = "other/base"
	_, callErr2 := imageDispatch(t, registry, context.Background(), "image.commit", invalidBase)
	if errorCodeOf(callErr2) != protocol.CodeUnauthorized {
		t.Fatalf("commit invalid base = %v", err)
	}
	backend.commitErr = jailimage.ErrLayerConflict
	_, callErr3 := imageDispatch(t, registry, context.Background(), "image.commit", commitParams)
	if errorCodeOf(callErr3) != protocol.CodeConflict {
		t.Fatalf("commit backend error = %v", err)
	}
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest("image.commit", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("commit decode error = %v", err)
	}
}

func strings64(char byte) string {
	return string(bytes.Repeat([]byte{char}, 64))
}

func errorCodeOf(err error) protocol.ErrorCode {
	detail, _ := protocol.AsErrorDetail(err)
	return detail.Code
}

func TestImageHandlerDiffExportAndImport(t *testing.T) {
	backend := &fakeImageBackend{
		diffResult: []jailimage.DiffEntry{{Path: "/a", Kind: jailimage.DiffAdded}},
		exportData: []byte("abcdefgh"),
		importResult: helper.ImageLayerResult{Image: jail.Image{Identity: "imported:latest"},
			Layer: jail.Layer{Identity: "layer"}},
	}
	registry := imageTestRegistry(t, nil, backend)
	diffParams := helper.ImageDiffParams{
		Jail: jail.Jail{ID: "jail-1", Dataset: "tank/harry/jails/demo"},
		Base: jail.Image{Identity: "base", Dataset: "tank/harry/images/base"},
	}
	result, err := imageDispatch(t, registry, context.Background(), "image.diff", diffParams)
	if err != nil || len(result.(helper.ImageDiffResult).Entries) != 1 ||
		backend.diffParams.Jail.ID != "jail-1" {
		t.Fatalf("diff = %+v, %v backend=%+v", result, err, backend)
	}
	invalidDiff := diffParams
	invalidDiff.Base.Dataset = "outside/base"
	_, callErr4 := imageDispatch(t, registry, context.Background(), "image.diff", invalidDiff)
	if errorCodeOf(callErr4) != protocol.CodeUnauthorized {
		t.Fatalf("diff invalid base = %v", err)
	}
	invalidDiff = diffParams
	invalidDiff.Jail.Dataset = "outside/jail"
	_, callErr5 := imageDispatch(t, registry, context.Background(), "image.diff", invalidDiff)
	if errorCodeOf(callErr5) != protocol.CodeUnauthorized {
		t.Fatalf("diff invalid jail = %v", err)
	}
	backend.diffErr = jailimage.ErrJailNotFound
	_, callErr6 := imageDispatch(t, registry, context.Background(), "image.diff", diffParams)
	if errorCodeOf(callErr6) != protocol.CodeNotFound {
		t.Fatalf("diff backend error = %v", err)
	}
	if _, err := registry.Dispatch(context.Background(), helper.PeerIdentity{UID: 1000},
		registryRequest("image.diff", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("diff decode error = %v", err)
	}

	exportParams := helper.ImageExportParams{Jail: jail.Jail{ID: "jail-1",
		Dataset: "tank/harry/jails/demo"}}
	stream := &fakeImageStream{}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.export",
		exportParams); err != nil {
		t.Fatalf("export error = %v", err)
	}
	var output bytes.Buffer
	for _, frame := range stream.frames {
		if frame.Stream != 1 || frame.Channel != protocol.ChannelData {
			t.Fatalf("export frame = %+v", frame)
		}
		output.Write(frame.Data)
	}
	if output.String() != "abcdefgh" || !stream.frames[len(stream.frames)-1].EOF {
		t.Fatalf("export frames = %+v", stream.frames)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(nil), "image.export",
		exportParams); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("export missing stream = %v", err)
	}
	invalidExport := exportParams
	invalidExport.Jail.Dataset = "outside/jail"
	if _, err := imageDispatch(t, registry, imageStreamContext(&fakeImageStream{}), "image.export",
		invalidExport); errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("export invalid jail = %v", err)
	}
	if _, err := registry.Dispatch(imageStreamContext(&fakeImageStream{}), helper.PeerIdentity{UID: 1000},
		registryRequest("image.export", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("export decode error = %v", err)
	}
	backend.exportErr = jailimage.ErrSourceUnavailable
	if _, err := imageDispatch(t, registry, imageStreamContext(&fakeImageStream{}), "image.export",
		exportParams); errorCodeOf(err) != protocol.CodeUnavailable {
		t.Fatalf("export backend error = %v", err)
	}
	backend.exportErr = nil
	stream = &fakeImageStream{sendErr: errors.New("send failed"), failAfter: 1}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.export",
		exportParams); err == nil {
		t.Fatal("export ignored stream send failure")
	}
	stream = &fakeImageStream{sendErr: protocol.ErrorDetail{Code: protocol.CodeCancelled,
		Message: "cancelled"}, failAfter: 1}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.export",
		exportParams); errorCodeOf(err) != protocol.CodeCancelled {
		t.Fatalf("export stream detail = %v", err)
	}
	stream = &fakeImageStream{sendErr: errors.New("close failed"), failAfter: 2}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.export",
		exportParams); err == nil {
		t.Fatal("export ignored close failure")
	}
	policy := &helper.Policy{
		Version: helper.PolicyVersion,
		State:   helper.StatePolicy{Dir: t.TempDir()},
		Managed: helper.ManagedRoots{Datasets: []string{"tank/harry"}},
		Limits:  helper.Limits{MaxStreamBytes: 0},
	}
	zeroRegistry := imageTestRegistry(t, policy, backend)
	if _, err := imageDispatch(t, zeroRegistry, imageStreamContext(&fakeImageStream{}),
		"image.export", exportParams); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("export invalid streamer = %v", err)
	}

	importParams := helper.ImageImportParams{DatasetRoot: "tank/harry", Tag: "imported:latest"}
	stream = &fakeImageStream{input: bytes.NewBufferString("import-archive")}
	result, err = imageDispatch(t, registry, imageStreamContext(stream), "image.import", importParams)
	if err != nil || result.(helper.ImageLayerResult).Layer.Identity != "layer" ||
		string(backend.importArchive) != "import-archive" || backend.importTemp == "" {
		t.Fatalf("import = %+v, %v backend=%+v", result, err, backend)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(nil), "image.import",
		importParams); errorCodeOf(err) != protocol.CodeInternal {
		t.Fatalf("import missing stream = %v", err)
	}
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.import",
		helper.ImageImportParams{DatasetRoot: "outside"}); errorCodeOf(err) != protocol.CodeUnauthorized {
		t.Fatalf("import invalid root = %v", err)
	}
	backend.importErr = imagepkg.ErrChecksumMismatch
	if _, err := imageDispatch(t, registry, imageStreamContext(stream), "image.import",
		importParams); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("import backend error = %v", err)
	}
	if _, err := registry.Dispatch(imageStreamContext(stream), helper.PeerIdentity{UID: 1000},
		registryRequest("image.import", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("import decode error = %v", err)
	}
}

func TestImageOperationErrorMapping(t *testing.T) {
	if imageOperationError(nil) != nil {
		t.Fatal("nil error mapped")
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "existing"}
	if got := imageOperationError(detail); got != detail {
		t.Fatalf("detail error = %v", got)
	}
	conflictErrors := []error{
		imagepkg.ErrImageDatasetExists, imagepkg.ErrImageDigestConflict, imagepkg.ErrImageInUse,
		jailimage.ErrLayerConflict,
	}
	for _, err := range conflictErrors {
		if got := imageOperationError(err); errorCodeOf(got) != protocol.CodeConflict {
			t.Fatalf("conflict mapping for %v = %v", err, got)
		}
	}
	for _, err := range []error{jailimage.ErrJailNotFound, zfs.ErrNotFound} {
		if got := imageOperationError(err); errorCodeOf(got) != protocol.CodeNotFound {
			t.Fatalf("not found mapping for %v = %v", err, got)
		}
	}
	for _, err := range []error{jailimage.ErrSourceUnavailable, imagepkg.ErrChecksumUnavailable} {
		if got := imageOperationError(err); errorCodeOf(got) != protocol.CodeUnavailable {
			t.Fatalf("unavailable mapping for %v = %v", err, got)
		}
	}
	invalidErrors := []error{
		imagepkg.ErrInvalidMaterialize, imagepkg.ErrInvalidIdentity, imagepkg.ErrUnsupportedRepository,
		imagepkg.ErrUnsupportedRelease, imagepkg.ErrInvalidMirror, imagepkg.ErrUnsupportedArchitecture,
		imagepkg.ErrDatasetNotMounted, imagepkg.ErrChecksumMismatch, jailimage.ErrInvalidOptions,
	}
	for _, err := range invalidErrors {
		if got := imageOperationError(err); errorCodeOf(got) != protocol.CodeInvalidArgument {
			t.Fatalf("invalid mapping for %v = %v", err, got)
		}
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{zfs.ErrExists, protocol.CodeConflict},
		{zfs.ErrBusy, protocol.CodeBusy},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
	} {
		if got := imageOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("zfs mapping for %v = %v", tc.err, got)
		}
	}
	generic := errors.New("generic")
	if got := imageOperationError(generic); !errors.Is(got, generic) {
		t.Fatalf("generic mapping = %v", got)
	}
}
