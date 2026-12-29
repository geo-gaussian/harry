package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	imagepkg "github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
)

func imageTestStream(conn net.Conn, request protocol.Request) ([]byte, bool) {
	data := bytes.Buffer{}
	var seq uint64
	for {
		message, err := readProto(conn)
		if err != nil {
			return nil, false
		}
		frame, ok := message.(protocol.StreamFrame)
		if !ok || frame.ID != request.ID || frame.Stream != 1 ||
			frame.Channel != protocol.ChannelData || frame.Seq != seq {
			return nil, false
		}
		seq++
		data.Write(frame.Data)
		if frame.EOF {
			return data.Bytes(), true
		}
	}
}

func imageTestResponse(conn net.Conn, id string, result any) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	writeProto(conn, response(id, string(encoded)))
}

func imageTestRequestServer(t *testing.T, seen *[]protocol.Request, inputs map[string][]byte) *Client {
	t.Helper()
	return pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		*seen = append(*seen, request)
		switch request.Operation {
		case "image.materialize":
			data, ok := imageTestStream(conn, request)
			if !ok {
				return
			}
			inputs[request.Operation] = data
			imageTestResponse(conn, request.ID, ImageRecordResult{Image: jail.Image{
				Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
				Dataset:  "zroot/harry/images/base",
			}})
		case "image.import":
			data, ok := imageTestStream(conn, request)
			if !ok {
				return
			}
			inputs[request.Operation] = data
			imageTestResponse(conn, request.ID, ImageLayerResult{
				Image: jail.Image{Identity: "imported:latest@sha256:" + strings.Repeat("b", 64),
					Repository: "imported", Tag: "latest"},
				Layer: jail.Layer{Identity: "sha256:" + strings.Repeat("b", 64),
					Dataset: "zroot/harry/layers/" + strings.Repeat("b", 64)},
				LayerExists: true,
			})
		case "image.commit":
			imageTestResponse(conn, request.ID, ImageLayerResult{
				Image: jail.Image{Identity: "demo:latest@sha256:" + strings.Repeat("c", 64)},
				Layer: jail.Layer{Identity: "sha256:" + strings.Repeat("c", 64),
					Dataset: "zroot/harry/layers/" + strings.Repeat("c", 64)},
			})
		case "image.diff":
			imageTestResponse(conn, request.ID, ImageDiffResult{
				Entries: []jailimage.DiffEntry{{Path: "/a", Kind: jailimage.DiffAdded}},
			})
		case "image.export":
			writeProto(conn, protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
				Stream: 1, Channel: protocol.ChannelData, Seq: 0, Data: []byte("archive"),
			})
			writeProto(conn, protocol.StreamFrame{
				Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
				Stream: 1, Channel: protocol.ChannelData, Seq: 1, EOF: true,
			})
			imageTestResponse(conn, request.ID, map[string]bool{})
		case "image.remove":
			imageTestResponse(conn, request.ID, map[string]bool{})
		}
	})
}

func TestImageClientInterfaceOperations(t *testing.T) {
	if _, err := NewImageClient(nil); err == nil {
		t.Fatal("nil helper client accepted")
	}
	var seen []protocol.Request
	inputs := make(map[string][]byte)
	client := imageTestRequestServer(t, &seen, inputs)
	imageClient, err := NewImageClient(client)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	archivePath := filepath.Join(t.TempDir(), "base.txz")
	if err := os.WriteFile(archivePath, []byte("base-archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	record, err := imageClient.Materialize(ctx, imagepkg.MaterializeRequest{
		DatasetRoot: "zroot/harry", Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64),
		Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("a", 64),
		SourceURL: "https://example.test/base.txz", Architecture: "amd64", Release: "14.5-RELEASE",
	}, archivePath)
	if err != nil || record.Dataset != "zroot/harry/images/base" ||
		string(inputs["image.materialize"]) != "base-archive" {
		t.Fatalf("Materialize = %+v, %v input=%q", record, err, inputs["image.materialize"])
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := imageClient.Materialize(ctx, imagepkg.MaterializeRequest{}, missing); err == nil ||
		!strings.Contains(err.Error(), "opening archive") {
		t.Fatalf("missing archive error = %v", err)
	}
	if _, err := imageClient.ImageImport(ctx, jailimage.HelperImportRequest{
		DatasetRoot: "zroot/harry", Tag: "imported:latest", Message: "message",
		Changes: []string{"ENV APP=1"},
	}, strings.NewReader("import-archive")); err != nil {
		t.Fatalf("ImageImport error: %v", err)
	}
	if string(inputs["image.import"]) != "import-archive" {
		t.Fatalf("import input = %q", inputs["image.import"])
	}
	if _, err := imageClient.ImageImport(ctx, jailimage.HelperImportRequest{}, nil); err == nil {
		t.Fatal("nil import reader accepted")
	}
	commitResult, err := imageClient.ImageCommit(ctx, jailimage.HelperCommitRequest{
		Jail: jail.Jail{ID: "jail-1", Name: "demo"},
		Base: jail.Image{Identity: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("a", 64)},
		Tag:  "demo:latest", Author: "Jane", Message: "message", Changes: []string{"ENV A=1"},
		Pause: true, DatasetRoot: "zroot/harry",
	})
	if err != nil || commitResult.Layer.Identity != "sha256:"+strings.Repeat("c", 64) ||
		commitResult.LayerExists {
		t.Fatalf("ImageCommit = %+v, %v", commitResult, err)
	}
	entries, err := imageClient.ImageDiff(ctx, jailimage.HelperDiffRequest{
		Jail: jail.Jail{ID: "jail-1"}, Base: jail.Image{Identity: "base"},
	})
	if err != nil || len(entries) != 1 || entries[0].Path != "/a" {
		t.Fatalf("ImageDiff = %+v, %v", entries, err)
	}
	var output bytes.Buffer
	if err := imageClient.ImageExport(ctx, jailimage.HelperExportRequest{
		Jail: jail.Jail{ID: "jail-1"},
	}, &output); err != nil || output.String() != "archive" {
		t.Fatalf("ImageExport = %q, %v", output.String(), err)
	}
	if err := imageClient.ImageExport(ctx, jailimage.HelperExportRequest{}, nil); err == nil {
		t.Fatal("nil export writer accepted")
	}
	if err := imageClient.Remove(ctx, "identity", []string{"zroot/harry/images/x"}); err != nil {
		t.Fatalf("Remove error: %v", err)
	}
	if err := imageClient.ImageRemove(ctx, "identity", []string{"zroot/harry/images/x"}); err != nil {
		t.Fatalf("ImageRemove error: %v", err)
	}
	if len(seen) != 7 {
		t.Fatalf("operations = %d %+v", len(seen), seen)
	}
}

func TestImageClientStreamFailuresAndMapping(t *testing.T) {
	boom := errors.New("boom")
	if err := mapImageMaterializeError(nil); err != nil {
		t.Fatalf("nil materialize map = %v", err)
	}
	if err := mapImageMaterializeError(boom); !errors.Is(err, boom) {
		t.Fatalf("plain materialize map = %v", err)
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad"}
	if err := mapImageMaterializeError(detail); !errors.Is(err, imagepkg.ErrInvalidMaterialize) {
		t.Fatalf("invalid materialize map = %v", err)
	}
	otherDetail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "conflict"}
	if err := mapImageMaterializeError(otherDetail); !errors.Is(err, otherDetail) {
		t.Fatalf("other materialize map = %v", err)
	}
	if err := mapJailImageError(nil); err != nil {
		t.Fatalf("nil jail image map = %v", err)
	}
	if err := mapJailImageError(boom); !errors.Is(err, boom) {
		t.Fatalf("plain jail image map = %v", err)
	}
	for _, tc := range []struct {
		code protocol.ErrorCode
		want error
	}{
		{protocol.CodeInvalidArgument, jailimage.ErrInvalidOptions},
		{protocol.CodeNotFound, jailimage.ErrJailNotFound},
		{protocol.CodeUnavailable, jailimage.ErrSourceUnavailable},
		{protocol.CodeConflict, jailimage.ErrLayerConflict},
	} {
		if err := mapJailImageError(protocol.ErrorDetail{Code: tc.code, Message: "x"}); !errors.Is(err, tc.want) {
			t.Fatalf("mapped %s error = %v", tc.code, err)
		}
	}
	unmapped := protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "internal"}
	if err := mapJailImageError(unmapped); !errors.Is(err, unmapped) {
		t.Fatalf("unmapped error = %v", err)
	}

	client := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: "unavailable"},
		})
	})
	imageClient, _ := NewImageClient(client)
	if _, err := imageClient.ImageCommit(context.Background(), jailimage.HelperCommitRequest{}); !errors.Is(
		err, jailimage.ErrSourceUnavailable,
	) {
		t.Fatalf("commit mapped error = %v", err)
	}
	if _, err := imageClient.ImageDiff(context.Background(), jailimage.HelperDiffRequest{}); !errors.Is(
		err, jailimage.ErrSourceUnavailable,
	) {
		t.Fatalf("diff mapped error = %v", err)
	}
	if err := imageClient.ImageExport(context.Background(), jailimage.HelperExportRequest{},
		io.Discard); !errors.Is(err, jailimage.ErrSourceUnavailable) {
		t.Fatalf("export mapped error = %v", err)
	}
	if err := imageClient.ImageRemove(context.Background(), "id", []string{"ds"}); err == nil {
		t.Fatal("remove ignored error")
	}

	exportClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.StreamFrame{
			Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
			Stream: 2, Channel: protocol.ChannelData, Seq: 0, Data: []byte("x"),
		})
	})
	exportImage, _ := NewImageClient(exportClient)
	if err := exportImage.ImageExport(context.Background(), jailimage.HelperExportRequest{},
		io.Discard); !imageErrorCode(err, protocol.CodeBadFrame) {
		t.Fatalf("unexpected export stream error = %v", err)
	}
	writerClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		writeProto(conn, protocol.StreamFrame{
			Kind: protocol.KindStream, Protocol: protocol.Version, ID: request.ID,
			Stream: 1, Channel: protocol.ChannelData, Seq: 0, Data: []byte("x"),
		})
	})
	writerImage, _ := NewImageClient(writerClient)
	if err := writerImage.ImageExport(context.Background(), jailimage.HelperExportRequest{},
		failingImageWriter{err: boom}); !errors.Is(err, boom) {
		t.Fatalf("writer error = %v", err)
	}

	readClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		_, _ = readClientRequest(conn)
		_, _ = io.Copy(io.Discard, conn)
	})
	readImage, _ := NewImageClient(readClient)
	if _, err := readImage.ImageImport(context.Background(), jailimage.HelperImportRequest{},
		failingImageReader{err: boom}); !errors.Is(err, boom) ||
		!strings.Contains(err.Error(), "reading image stream") {
		t.Fatalf("import read error = %v", err)
	}
	responseClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		if _, ok := imageTestStream(conn, request); !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad import"},
		})
	})
	responseImage, _ := NewImageClient(responseClient)
	if _, err := responseImage.ImageImport(context.Background(), jailimage.HelperImportRequest{},
		strings.NewReader("x")); !errors.Is(err, jailimage.ErrInvalidOptions) {
		t.Fatalf("import response error = %v", err)
	}
	materializeErrorClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		if _, ok := imageTestStream(conn, request); !ok {
			return
		}
		writeProto(conn, protocol.Response{
			Kind: protocol.KindResponse, Protocol: protocol.Version, ID: request.ID,
			Error: &protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: "bad image"},
		})
	})
	archivePath := filepath.Join(t.TempDir(), "base.txz")
	if err := os.WriteFile(archivePath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	materializeErrorImage, _ := NewImageClient(materializeErrorClient)
	if _, err := materializeErrorImage.Materialize(context.Background(), imagepkg.MaterializeRequest{},
		archivePath); !errors.Is(err, imagepkg.ErrInvalidMaterialize) {
		t.Fatalf("materialize mapped error = %v", err)
	}
	earlyClient := pipeClient(t, ClientOptions{}, func(conn net.Conn) {
		request, ok := readClientRequest(conn)
		if !ok {
			return
		}
		imageTestResponse(conn, request.ID, ImageLayerResult{})
	})
	earlyImage, _ := NewImageClient(earlyClient)
	if _, err := earlyImage.ImageImport(context.Background(), jailimage.HelperImportRequest{},
		strings.NewReader("data")); err == nil {
		t.Fatal("early response did not fail the blocked send")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := earlyImage.ImageImport(cancelled, jailimage.HelperImportRequest{},
		strings.NewReader("data")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled import = %v", err)
	}
}

func imageErrorCode(err error, code protocol.ErrorCode) bool {
	detail, ok := protocol.AsErrorDetail(err)
	return ok && detail.Code == code
}

type failingImageWriter struct{ err error }

func (w failingImageWriter) Write([]byte) (int, error) { return 0, w.err }

type failingImageReader struct{ err error }

func (r failingImageReader) Read([]byte) (int, error) { return 0, r.err }
