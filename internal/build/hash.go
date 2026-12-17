package build

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"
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
