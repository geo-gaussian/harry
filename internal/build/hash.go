package build

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

// ContentDigest returns the deterministic canonical digest of selected context
// entries, including path, type, mode, size, content digest and symlink target.
func ContentDigest(entries []ContextEntry) string {
	ordered := append([]ContextEntry(nil), entries...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Path < ordered[j].Path })
	digest := sha256.New()
	writeField(digest, []byte("harry-potter-context-v1"))
	writeCount(digest, len(ordered))
	for _, entry := range ordered {
		writeField(digest, []byte(entry.Path))
		writeField(digest, []byte(entry.Type))
		writeUint64(digest, uint64(entry.Mode))
		writeUint64(digest, uint64(entry.Size))
		writeField(digest, []byte(entry.Digest))
		writeField(digest, []byte(entry.LinkTarget))
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil))
}

// RawDigest returns the SHA256 digest of raw bytes, such as a local archive.
func RawDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type digestWriter interface {
	Write([]byte) (int, error)
}

func writeField(writer digestWriter, value []byte) {
	writeUint64(writer, uint64(len(value)))
	_, _ = writer.Write(value)
}

func writeCount(writer digestWriter, count int) {
	writeUint64(writer, uint64(count))
}

func writeUint64(writer digestWriter, value uint64) {
	var buffer [8]byte
	binary.BigEndian.PutUint64(buffer[:], value)
	_, _ = writer.Write(buffer[:])
}

// LayerInput is the canonical input for one build layer identity.
type LayerInput struct {
	Parent        string
	Mode          jailfile.Mode
	Instruction   jailfile.Instruction
	ContentDigest string
}

// LayerIdentity returns the deterministic harry-potter-layer-v1 identity.
func LayerIdentity(input LayerInput) (string, error) {
	kind := strings.ToUpper(input.Instruction.Kind)
	if input.Parent == "" {
		return "", fmt.Errorf("layer parent identity is empty")
	}
	if input.Mode != jailfile.ModeDocker && input.Mode != jailfile.ModeBSD {
		return "", fmt.Errorf("unknown layer mode %q", input.Mode)
	}
	if kind == "" {
		return "", fmt.Errorf("layer instruction kind is empty")
	}
	content := ""
	if kind == "COPY" || kind == "ADD" {
		if input.ContentDigest == "" {
			return "", fmt.Errorf("%s layer requires a canonical content digest", kind)
		}
		content = input.ContentDigest
	}
	if input.Instruction.Skipped && input.Instruction.SkipPhase <= 0 {
		return "", fmt.Errorf("skipped layer must name its phase")
	}
	if kind == "HEALTHCHECK" && !input.Instruction.Skipped {
		switch {
		case input.Instruction.HealthcheckCleared && input.Instruction.Healthcheck != nil:
			return "", fmt.Errorf("HEALTHCHECK layer cannot be active and explicitly cleared")
		case input.Instruction.Healthcheck == nil && !input.Instruction.HealthcheckCleared:
			return "", fmt.Errorf("HEALTHCHECK layer requires normalized metadata")
		case input.Instruction.Healthcheck != nil:
			if err := jail.ValidateHealthcheck(input.Instruction.Healthcheck); err != nil {
				return "", fmt.Errorf("HEALTHCHECK layer: %w", err)
			}
		}
	}
	digest := sha256.New()
	writeField(digest, []byte("harry-potter-layer-v1"))
	writeField(digest, []byte(input.Parent))
	writeField(digest, []byte(input.Mode))
	writeField(digest, []byte(kind))
	writeField(digest, []byte(input.Instruction.Form))
	if kind == "ENV" || kind == "LABEL" {
		entries, err := canonicalAssignments(input.Instruction.Args)
		if err != nil {
			return "", fmt.Errorf("%s layer: %w", kind, err)
		}
		writeCount(digest, len(entries))
		for _, entry := range entries {
			writeField(digest, []byte(entry.key))
			writeField(digest, []byte(entry.value))
		}
	} else {
		writeCount(digest, len(input.Instruction.Args))
		for _, argument := range input.Instruction.Args {
			writeField(digest, []byte(argument))
		}
	}
	writeField(digest, []byte(input.Instruction.Command))
	writeField(digest, []byte(input.Instruction.Modifiers.Chown))
	writeField(digest, []byte(input.Instruction.Modifiers.Chmod))
	excludes := append([]string(nil), input.Instruction.Modifiers.Exclude...)
	sort.Strings(excludes)
	writeCount(digest, len(excludes))
	for _, pattern := range excludes {
		writeField(digest, []byte(pattern))
	}
	skipped := "false"
	if input.Instruction.Skipped {
		skipped = "skipped:" + fmt.Sprintf("%d", input.Instruction.SkipPhase)
	}
	writeField(digest, []byte(skipped))
	writeField(digest, []byte(content))
	if kind == "HEALTHCHECK" && !input.Instruction.Skipped {
		cleared := "false"
		if input.Instruction.HealthcheckCleared {
			cleared = "true"
		}
		writeField(digest, []byte(cleared))
		if health := input.Instruction.Healthcheck; health != nil {
			writeField(digest, []byte(string(health.Form)))
			writeCount(digest, len(health.Args))
			for _, argument := range health.Args {
				writeField(digest, []byte(argument))
			}
			writeField(digest, []byte(health.Command))
			writeField(digest, []byte(health.Interval))
			writeField(digest, []byte(health.Timeout))
			writeField(digest, []byte(health.StartPeriod))
			writeUint64(digest, uint64(health.Retries))
		}
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), nil
}

type canonicalAssignment struct {
	key   string
	value string
}

func canonicalAssignments(args []string) ([]canonicalAssignment, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("requires at least one key/value assignment")
	}
	latest := make(map[string]string, len(args))
	for _, arg := range args {
		key, value, found := strings.Cut(arg, "=")
		if !found || key == "" {
			return nil, fmt.Errorf("requires KEY=value assignments")
		}
		latest[key] = value
	}
	keys := make([]string, 0, len(latest))
	for key := range latest {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]canonicalAssignment, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, canonicalAssignment{key: key, value: latest[key]})
	}
	return entries, nil
}
