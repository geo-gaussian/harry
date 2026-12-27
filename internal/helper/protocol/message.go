package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

type Request struct {
	Kind      FrameKind       `json:"kind"`
	Protocol  int             `json:"protocol"`
	ID        string          `json:"id"`
	Operation string          `json:"operation"`
	Params    json.RawMessage `json:"params"`
}

func (r Request) Validate() error {
	if r.Kind != KindRequest {
		return newError(CodeBadFrame, "frame kind must be %q", KindRequest)
	}
	if r.Protocol != Version {
		return newError(CodeBadVersion, "protocol version %d is not supported", r.Protocol)
	}
	if err := validateID(r.ID); err != nil {
		return err
	}
	if !IsOperationAllowed(r.Operation) {
		return newError(CodeUnknownOperation, "unknown operation %q", r.Operation)
	}
	return validateParams(r.Params)
}

type Response struct {
	Kind     FrameKind       `json:"kind"`
	Protocol int             `json:"protocol"`
	ID       string          `json:"id"`
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    *ErrorDetail    `json:"error,omitempty"`
}

func (r Response) Validate() error {
	if r.Kind != KindResponse {
		return newError(CodeBadFrame, "frame kind must be %q", KindResponse)
	}
	if r.Protocol != Version {
		return newError(CodeBadVersion, "protocol version %d is not supported", r.Protocol)
	}
	if err := validateID(r.ID); err != nil {
		return err
	}
	if r.OK {
		if r.Error != nil {
			return newError(CodeInvalidArgument, "successful response must not carry an error")
		}
		trimmed := bytes.TrimSpace(r.Result)
		if len(trimmed) == 0 || !json.Valid(trimmed) {
			return newError(CodeInvalidArgument, "successful response result must be valid JSON")
		}
		return nil
	}
	if len(bytes.TrimSpace(r.Result)) != 0 {
		return newError(CodeInvalidArgument, "failed response must not carry a result")
	}
	if r.Error == nil {
		return newError(CodeInvalidArgument, "failed response must carry an error")
	}
	return validateErrorDetail(*r.Error)
}

type StreamFrame struct {
	Kind     FrameKind `json:"kind"`
	Protocol int       `json:"protocol"`
	ID       string    `json:"id"`
	Stream   uint32    `json:"stream"`
	Channel  Channel   `json:"channel"`
	Seq      uint64    `json:"seq"`
	Data     []byte    `json:"data"`
	EOF      bool      `json:"eof"`
}

func (f StreamFrame) Validate() error {
	if f.Kind != KindStream {
		return newError(CodeBadFrame, "frame kind must be %q", KindStream)
	}
	if f.Protocol != Version {
		return newError(CodeBadVersion, "protocol version %d is not supported", f.Protocol)
	}
	if err := validateID(f.ID); err != nil {
		return err
	}
	if !f.Channel.valid() {
		return newError(CodeInvalidArgument, "unknown stream channel %q", f.Channel)
	}
	if len(f.Data) > MaxStreamBytes {
		return newError(CodeTooLarge, "stream payload %d exceeds %d bytes", len(f.Data), MaxStreamBytes)
	}
	return nil
}

type CancelFrame struct {
	Kind     FrameKind `json:"kind"`
	Protocol int       `json:"protocol"`
	ID       string    `json:"id"`
	Stream   uint32    `json:"stream"`
}

func (f CancelFrame) Validate() error {
	if f.Kind != KindCancel {
		return newError(CodeBadFrame, "frame kind must be %q", KindCancel)
	}
	if f.Protocol != Version {
		return newError(CodeBadVersion, "protocol version %d is not supported", f.Protocol)
	}
	return validateID(f.ID)
}

func EncodeMessage(message any) ([]byte, error) {
	switch value := message.(type) {
	case Request:
		if err := value.Validate(); err != nil {
			return nil, err
		}
		return encodeBody(value)
	case Response:
		if err := value.Validate(); err != nil {
			return nil, err
		}
		return encodeBody(value)
	case StreamFrame:
		if value.Data == nil {
			value.Data = []byte{}
		}
		if err := value.Validate(); err != nil {
			return nil, err
		}
		return encodeBody(value)
	case CancelFrame:
		if err := value.Validate(); err != nil {
			return nil, err
		}
		return encodeBody(value)
	default:
		return nil, newError(CodeInvalidArgument, "unsupported message type %T", message)
	}
}

func DecodeMessage(body []byte) (any, error) {
	kind, err := decodeKind(body)
	if err != nil {
		return nil, err
	}
	switch kind {
	case KindRequest:
		return decodeTyped[Request](body)
	case KindResponse:
		return decodeTyped[Response](body)
	case KindStream:
		return decodeTyped[StreamFrame](body)
	case KindCancel:
		return decodeTyped[CancelFrame](body)
	default:
		return nil, newError(CodeBadFrame, "unknown frame kind %q", kind)
	}
}

func decodeTyped[T interface{ Validate() error }](body []byte) (T, error) {
	var value T
	if err := decodeStrict(body, &value); err != nil {
		var zero T
		return zero, err
	}
	if err := value.Validate(); err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}

func validateID(id string) error {
	if id == "" {
		return newError(CodeInvalidArgument, "request id must not be empty")
	}
	if len(id) > MaxIDBytes {
		return newError(CodeInvalidArgument, "request id exceeds %d bytes", MaxIDBytes)
	}
	if !utf8.ValidString(id) {
		return newError(CodeInvalidArgument, "request id must be valid UTF-8")
	}
	for _, char := range id {
		if char < 0x20 || char == 0x7f {
			return newError(CodeInvalidArgument, "request id contains control characters")
		}
	}
	return nil
}

func validateParams(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return newError(CodeInvalidArgument, "params must be a JSON object")
	}
	if !json.Valid(trimmed) {
		return newError(CodeInvalidArgument, "params must be valid JSON")
	}
	return nil
}

func decodeKind(body []byte) (FrameKind, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return "", newError(CodeBadJSON, "empty JSON frame")
	}
	if !utf8.Valid(body) {
		return "", newError(CodeBadJSON, "frame is not valid UTF-8")
	}
	var probe struct {
		Kind FrameKind `json:"kind"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return "", jsonError(err)
	}
	if probe.Kind == "" {
		return "", newError(CodeBadFrame, "frame kind is missing")
	}
	return probe.Kind, nil
}

func decodeStrict(body []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return jsonError(err)
	}
	return nil
}

func jsonError(err error) error {
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		return newError(CodeUnknownField, "%s", err.Error())
	}
	return newError(CodeBadJSON, "%s", err.Error())
}

func encodeBody(value any) ([]byte, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, newError(CodeInternal, "encoding frame: %v", err)
	}
	if len(body) > MaxFrameBytes {
		return nil, newError(CodeTooLarge, "encoded frame length %d exceeds %d bytes", len(body), MaxFrameBytes)
	}
	return body, nil
}
