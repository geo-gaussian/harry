package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

type buildFakeStream struct {
	data  map[uint32][]byte
	extra map[uint32]io.Reader
}

func (s *buildFakeStream) Reader(stream uint32, _ protocol.Channel) io.Reader {
	if reader := s.extra[stream]; reader != nil {
		return reader
	}
	if data, ok := s.data[stream]; ok {
		return bytes.NewReader(data)
	}
	return bytes.NewReader(nil)
}

func (*buildFakeStream) SendStream(context.Context, protocol.StreamFrame) error { return nil }
func buildDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("sha256:%x", sum[:])
}

func mustBuildJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
