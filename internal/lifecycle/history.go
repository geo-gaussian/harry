package lifecycle

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

// HistoryEntry is one row of the ordered image layer history table and
// structured history output.
type HistoryEntry struct {
	Layer       string     `json:"layer"`
	Parent      string     `json:"parent,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	Instruction string     `json:"instruction"`
	Skipped     bool       `json:"skipped,omitempty"`
	SkipPhase   string     `json:"skip_phase,omitempty"`
	Redacted    bool       `json:"redacted,omitempty"`
}

// History returns the ordered base-to-top layer chain for an image reference.
// It is read-only and never mutates state.
func (s *ImagesService) History(ctx context.Context, ref string) ([]HistoryEntry, error) {
	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading images: %w", err)
	}
	target, err := image.Lookup(images.Images, ref)
	if err != nil {
		return nil, err
	}
	if target.Kind != jail.ImageBuilt {
		layer := target.Digest
		if layer == "" {
			layer = target.Identity
		}
		entry := HistoryEntry{Layer: layer, Instruction: "FROM " + target.Identity}
		if !target.CreatedAt.IsZero() {
			created := target.CreatedAt
			entry.CreatedAt = &created
		}
		return []HistoryEntry{entry}, nil
	}

	baseLayer := target.BaseImage
	baseIdentity := target.BaseImage
	for _, record := range images.Images {
		if record.Digest == target.BaseImage {
			baseIdentity = record.Identity
			break
		}
	}
	entries := make([]HistoryEntry, 0, len(target.Layers)+1)
	entries = append(entries, HistoryEntry{
		Layer:       baseLayer,
		Instruction: "FROM " + baseIdentity,
	})
	layers := make(map[string]jail.Layer, len(images.Layers))
	for _, layer := range images.Layers {
		layers[layer.Identity] = layer
	}
	for _, identity := range target.Layers {
		layer, ok := layers[identity]
		if !ok {
			return nil, fmt.Errorf("%w: built image %s references missing layer %s",
				state.ErrStateCorrupt, target.Identity, identity)
		}
		entry := HistoryEntry{
			Layer:       identity,
			Parent:      layer.Parent,
			Instruction: historyInstruction(layer.Instruction),
			Skipped:     layer.Skipped,
			SkipPhase:   layer.SkipPhase,
			Redacted:    isRedactedInstruction(layer.Instruction),
		}
		if !layer.CreatedAt.IsZero() {
			created := layer.CreatedAt
			entry.CreatedAt = &created
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// RenderHistory writes the stable base-to-top history table.
func RenderHistory(w io.Writer, entries []HistoryEntry) error {
	table := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "LAYER\tINSTRUCTION")
	for _, entry := range entries {
		_, _ = fmt.Fprintf(table, "%s\t%s\n", entry.Layer, entry.Instruction)
	}
	return table.Flush()
}

func historyInstruction(summary string) string {
	if isRedactedInstruction(summary) {
		return "ENV <redacted>"
	}
	return summary
}

func isRedactedInstruction(summary string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(summary)), "ENV ")
}
