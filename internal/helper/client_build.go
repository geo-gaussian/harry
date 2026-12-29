package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/zfs"
)

const buildManifestStream uint32 = 1

// BuildPrepareParams is the closed helper build workspace preparation request.
type BuildPrepareParams struct {
	DatasetRoot    string `json:"dataset_root"`
	ParentSnapshot string `json:"parent_snapshot"`
	BuildID        string `json:"build_id"`
}

// BuildPrepareResult reports the prepared build workspace.
type BuildPrepareResult struct {
	Dataset    string `json:"dataset"`
	Mountpoint string `json:"mountpoint"`
}

// BuildApplyParams is the closed helper build instruction apply request.
type BuildApplyParams struct {
	Dataset string   `json:"dataset"`
	Kind    string   `json:"kind"`
	Mode    string   `json:"mode"`
	Line    int      `json:"line"`
	Args    []string `json:"args"`
	Chown   string   `json:"chown,omitempty"`
	Chmod   string   `json:"chmod,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// BuildApplyEntry describes one resolved context entry sent to the helper.
type BuildApplyEntry struct {
	Path       string `json:"path"`
	Type       string `json:"type"`
	Mode       uint32 `json:"mode"`
	Size       int64  `json:"size"`
	Digest     string `json:"digest,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	FileID     uint32 `json:"file_id,omitempty"`
}

// BuildApplySource lists resolved context entries for one instruction source.
type BuildApplySource struct {
	Source  string            `json:"source"`
	Entries []BuildApplyEntry `json:"entries"`
}

// BuildApplyManifest is the streamed build context metadata and file mapping.
type BuildApplyManifest struct {
	Sources []BuildApplySource `json:"sources"`
	Passwd  []byte             `json:"passwd,omitempty"`
	Group   []byte             `json:"group,omitempty"`
}

// BuildApplyResult reports the canonical content digest and warnings.
type BuildApplyResult struct {
	Digest   string   `json:"digest,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ClientBuild implements helper-backed build workspace and apply seams.
type ClientBuild struct {
	client *Client
}

var (
	_ build.WorkspaceService = (*ClientBuild)(nil)
	_ build.ApplyService     = (*ClientBuild)(nil)
)

// NewBuildClient validates the helper client and returns build operations.
func NewBuildClient(client *Client) (*ClientBuild, error) {
	if client == nil {
		return nil, errors.New("build client requires a helper client")
	}
	return &ClientBuild{client: client}, nil
}

// PrepareWorkspace prepares a confined build working tree in the helper.
func (c *ClientBuild) PrepareWorkspace(
	ctx context.Context, request build.WorkspaceRequest,
) (build.Workspace, error) {
	var result BuildPrepareResult
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.prepare", Params: BuildPrepareParams{
			DatasetRoot: request.DatasetRoot, ParentSnapshot: request.ParentSnapshot,
			BuildID: request.BuildID,
		},
	}, &result)
	if err != nil {
		return build.Workspace{}, mapBuildClientError(err)
	}
	return build.Workspace{Dataset: result.Dataset, Mountpoint: result.Mountpoint}, nil
}

// ApplyCopy applies a COPY instruction through the helper.
func (c *ClientBuild) ApplyCopy(
	ctx context.Context, reader build.ContextReader, instruction jailfile.Instruction,
	options build.ApplyOptions,
) (build.ApplyResult, error) {
	if instruction.Kind != "COPY" {
		return build.ApplyResult{}, fmt.Errorf(
			"ApplyCopy requires a COPY instruction, got %q", instruction.Kind,
		)
	}
	return c.applyInstruction(ctx, reader, instruction, options)
}

// ApplyAdd applies an ADD instruction through the helper.
func (c *ClientBuild) ApplyAdd(
	ctx context.Context, reader build.ContextReader, instruction jailfile.Instruction,
	options build.ApplyOptions,
) (build.ApplyResult, error) {
	if instruction.Kind != "ADD" {
		return build.ApplyResult{}, fmt.Errorf(
			"ApplyAdd requires an ADD instruction, got %q", instruction.Kind,
		)
	}
	return c.applyInstruction(ctx, reader, instruction, options)
}

type buildLocalFile struct {
	id    uint32
	entry build.ContextEntry
}

func (c *ClientBuild) applyInstruction(
	ctx context.Context, reader build.ContextReader, instruction jailfile.Instruction,
	options build.ApplyOptions,
) (build.ApplyResult, error) {
	if err := ctx.Err(); err != nil {
		return build.ApplyResult{}, err
	}
	if reader == nil {
		return build.ApplyResult{}, errors.New("build apply requires a context reader")
	}
	if options.WorkingDataset == "" {
		return build.ApplyResult{}, errors.New("build apply requires a working dataset")
	}
	manifest := BuildApplyManifest{Passwd: options.Passwd, Group: options.Group}
	fileIDs := make(map[string]uint32)
	files := make([]buildLocalFile, 0)
	if len(instruction.Args) > 1 {
		for _, source := range instruction.Args[:len(instruction.Args)-1] {
			entries, err := reader.Resolve([]string{source}, instruction.Modifiers.Exclude)
			if err != nil {
				return build.ApplyResult{}, err
			}
			out := BuildApplySource{Source: source, Entries: make([]BuildApplyEntry, 0, len(entries))}
			for _, entry := range entries {
				item := BuildApplyEntry{
					Path: entry.Path, Type: string(entry.Type), Mode: entry.Mode,
					Size: entry.Size, Digest: entry.Digest, LinkTarget: entry.LinkTarget,
				}
				if entry.Type == build.EntryFile {
					key := buildEntryKey(entry)
					id, exists := fileIDs[key]
					if !exists {
						id = uint32(len(files) + 1)
						fileIDs[key] = id
						files = append(files, buildLocalFile{id: id, entry: entry})
					}
					item.FileID = id
				}
				out.Entries = append(out.Entries, item)
			}
			manifest.Sources = append(manifest.Sources, out)
		}
	}
	raw, _ := json.Marshal(manifest)
	params := BuildApplyParams{
		Dataset: options.WorkingDataset, Kind: instruction.Kind, Mode: string(options.Mode),
		Line: instruction.Line, Args: instruction.Args, Chown: instruction.Modifiers.Chown,
		Chmod: instruction.Modifiers.Chmod, Exclude: instruction.Modifiers.Exclude,
	}
	var result BuildApplyResult
	if err := callWithBuildStreams(ctx, c.client, params, raw, files, reader, &result); err != nil {
		return build.ApplyResult{}, mapBuildClientError(err)
	}
	return build.ApplyResult{Digest: result.Digest, Warnings: result.Warnings}, nil
}

// EnsureDirectories creates destination directories through the helper.
func (c *ClientBuild) EnsureDirectories(
	ctx context.Context, options build.ApplyOptions, paths []string,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.WorkingDataset == "" {
		return errors.New("build apply requires a working dataset")
	}
	err := c.client.Call(ctx, CallOptions{
		Operation: "build.apply", Params: BuildApplyParams{
			Dataset: options.WorkingDataset, Kind: "VOLUME", Args: paths,
		},
	}, nil)
	return mapBuildClientError(err)
}

func buildEntryKey(entry build.ContextEntry) string {
	raw, _ := json.Marshal(entry)
	return string(raw)
}

func callWithBuildStreams(
	ctx context.Context, client *Client, params BuildApplyParams, manifest []byte,
	files []buildLocalFile, reader build.ContextReader, result any,
) error {
	session, err := client.Open(ctx, CallOptions{Operation: "build.apply", Params: params})
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	received := make(chan error, 1)
	go func() { received <- session.Receive(ctx, nil, result) }()
	sendErr, localErr := sendBuildInputStreams(ctx, session, manifest, files, reader)
	if localErr != nil {
		_ = session.Close()
		<-received
		return localErr
	}
	receiveErr := <-received
	if receiveErr != nil {
		return receiveErr
	}
	return sendErr
}

func sendBuildInputStreams(
	ctx context.Context, session *Session, manifest []byte,
	files []buildLocalFile, reader build.ContextReader,
) (sendErr, localErr error) {
	sendErr, _ = sendReaderStream(ctx, session, buildManifestStream, bytes.NewReader(manifest))
	if sendErr != nil {
		return sendErr, nil
	}
	for _, file := range files {
		source, err := reader.Open(file.entry)
		if err != nil {
			return nil, err
		}
		sendErr, readErr := sendReaderStream(ctx, session, file.id+1, source)
		closeErr := source.Close()
		if readErr != nil {
			return nil, readErr
		}
		if sendErr != nil {
			return sendErr, nil
		}
		if closeErr != nil {
			return nil, fmt.Errorf("closing build context file %q: %w", file.entry.Path, closeErr)
		}
	}
	return nil, nil
}

func sendReaderStream(
	ctx context.Context, session *Session, stream uint32, reader io.Reader,
) (sendErr, localErr error) {
	buffer := make([]byte, protocol.MaxStreamBytes)
	for {
		count, err := reader.Read(buffer)
		if count > 0 {
			if sendErr := session.Send(ctx, stream, protocol.ChannelData, buffer[:count], false); sendErr != nil {
				return sendErr, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return session.Send(ctx, stream, protocol.ChannelData, nil, true), nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading build context stream: %w", err)
		}
	}
}

func mapBuildClientError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeNotFound:
		return fmt.Errorf("%w: %w", zfs.ErrNotFound, detail)
	case protocol.CodeConflict:
		return fmt.Errorf("%w: %w", zfs.ErrExists, detail)
	case protocol.CodeBusy:
		return fmt.Errorf("%w: %w", zfs.ErrBusy, detail)
	case protocol.CodeUnauthorized:
		return fmt.Errorf("%w: %w", zfs.ErrPermission, detail)
	default:
		return err
	}
}
