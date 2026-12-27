package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

type errorWriter struct{ err error }

func (w errorWriter) Write([]byte) (int, error) { return 0, w.err }

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

func TestFrameRoundTripAndReadErrors(t *testing.T) {
	var buffer bytes.Buffer
	body := []byte(`{"kind":"cancel","protocol":1,"id":"req-1","stream":2}`)
	if err := WriteFrame(&buffer, body); err != nil {
		t.Fatalf("WriteFrame() = %v", err)
	}
	got, err := ReadFrame(&buffer)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("ReadFrame() = %q, %v", got, err)
	}
	if _, err := ReadFrame(bytes.NewReader(nil)); err != io.EOF {
		t.Fatalf("ReadFrame(empty) = %v, want io.EOF", err)
	}

	cases := []struct {
		name string
		body []byte
		code ErrorCode
	}{
		{"truncated header", []byte{0, 0, 0}, CodeBadFrame},
		{"zero length", []byte{0, 0, 0, 0}, CodeBadFrame},
		{"oversized", lengthHeader(MaxFrameBytes + 1), CodeTooLarge},
		{"truncated body", append(lengthHeader(5), 'a', 'b'), CodeBadFrame},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadFrame(bytes.NewReader(tc.body))
			assertCode(t, err, tc.code)
		})
	}
	t.Run("header read error", func(t *testing.T) {
		_, err := ReadFrame(errorReader{errors.New("header failed")})
		assertCode(t, err, CodeBadFrame)
	})
	t.Run("body read error", func(t *testing.T) {
		reader := io.MultiReader(bytes.NewReader(lengthHeader(2)), errorReader{errors.New("body failed")})
		_, err := ReadFrame(reader)
		assertCode(t, err, CodeBadFrame)
	})
}

func TestWriteFrameErrors(t *testing.T) {
	assertCode(t, WriteFrame(&bytes.Buffer{}, nil), CodeBadFrame)
	assertCode(t, WriteFrame(&bytes.Buffer{}, make([]byte, MaxFrameBytes+1)), CodeTooLarge)
	want := errors.New("write failed")
	if err := WriteFrame(errorWriter{err: want}, []byte("x")); !errors.Is(err, want) {
		t.Fatalf("WriteFrame(error) = %v, want %v", err, want)
	}
	if err := WriteFrame(shortWriter{}, []byte("x")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("WriteFrame(short) = %v, want io.ErrShortWrite", err)
	}
}

func lengthHeader(length uint32) []byte {
	header := make([]byte, FrameHeaderSize)
	binary.BigEndian.PutUint32(header, length)
	return header
}
