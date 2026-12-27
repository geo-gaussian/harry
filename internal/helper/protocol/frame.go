package protocol

import (
	"encoding/binary"
	"io"
)

// ReadFrame reads one length-prefixed JSON frame body. A clean end of stream
// before the header returns io.EOF so connection loops can shut down without
// error; every partial, empty, oversized or interrupted frame fails explicitly.
func ReadFrame(r io.Reader) ([]byte, error) {
	var header [FrameHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		return nil, newError(CodeBadFrame, "truncated or unreadable frame header")
	}

	length := binary.BigEndian.Uint32(header[:])
	if length == 0 {
		return nil, newError(CodeBadFrame, "empty frame")
	}
	if length > MaxFrameBytes {
		return nil, newError(CodeTooLarge, "frame length %d exceeds %d bytes", length, MaxFrameBytes)
	}

	body := make([]byte, int(length))
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, newError(CodeBadFrame, "truncated or unreadable frame body")
	}
	return body, nil
}

// WriteFrame writes one length-prefixed JSON frame body within MaxFrameBytes.
func WriteFrame(w io.Writer, body []byte) error {
	if len(body) == 0 {
		return newError(CodeBadFrame, "empty frame")
	}
	if len(body) > MaxFrameBytes {
		return newError(CodeTooLarge, "frame length %d exceeds %d bytes", len(body), MaxFrameBytes)
	}

	frame := make([]byte, FrameHeaderSize+len(body))
	binary.BigEndian.PutUint32(frame[:FrameHeaderSize], uint32(len(body)))
	copy(frame[FrameHeaderSize:], body)
	written, err := w.Write(frame)
	if err != nil {
		return err
	}
	if written != len(frame) {
		return io.ErrShortWrite
	}
	return nil
}
