// Package protocol defines the framed, strictly decoded JSON protocol used
// between the unprivileged harry CLI and the root-owned potter helper service.
package protocol

import (
	"errors"
	"fmt"
	"strings"
)

const (
	Version              = 1
	FrameHeaderSize      = 4
	MaxFrameBytes        = 64 * 1024
	MaxStreamBytes       = 32 * 1024
	MaxIDBytes           = 128
	MaxErrorMessageBytes = 1024
)

type FrameKind string

const (
	KindRequest  FrameKind = "request"
	KindResponse FrameKind = "response"
	KindStream   FrameKind = "stream"
	KindCancel   FrameKind = "cancel"
)

type Channel string

const (
	ChannelStdin  Channel = "stdin"
	ChannelStdout Channel = "stdout"
	ChannelStderr Channel = "stderr"
	ChannelData   Channel = "data"
)

func (c Channel) valid() bool {
	switch c {
	case ChannelStdin, ChannelStdout, ChannelStderr, ChannelData:
		return true
	default:
		return false
	}
}

type ErrorCode string

const (
	CodeBadVersion       ErrorCode = "bad_version"
	CodeBadFrame         ErrorCode = "bad_frame"
	CodeBadJSON          ErrorCode = "bad_json"
	CodeUnknownField     ErrorCode = "unknown_field"
	CodeUnknownOperation ErrorCode = "unknown_operation"
	CodeInvalidArgument  ErrorCode = "invalid_argument"
	CodeUnauthorized     ErrorCode = "unauthorized"
	CodeNotOwner         ErrorCode = "not_owner"
	CodeNotFound         ErrorCode = "not_found"
	CodeConflict         ErrorCode = "conflict"
	CodeBusy             ErrorCode = "busy"
	CodeInvalidPath      ErrorCode = "invalid_path"
	CodePathEscape       ErrorCode = "path_escape"
	CodeTooLarge         ErrorCode = "too_large"
	CodeTimeout          ErrorCode = "timeout"
	CodeCancelled        ErrorCode = "cancelled"
	CodeUnavailable      ErrorCode = "unavailable"
	CodeInternal         ErrorCode = "internal"
)

var stableErrorCodes = map[ErrorCode]struct{}{
	CodeBadVersion: {}, CodeBadFrame: {}, CodeBadJSON: {}, CodeUnknownField: {},
	CodeUnknownOperation: {}, CodeInvalidArgument: {}, CodeUnauthorized: {},
	CodeNotOwner: {}, CodeNotFound: {}, CodeConflict: {}, CodeBusy: {},
	CodeInvalidPath: {}, CodePathEscape: {}, CodeTooLarge: {}, CodeTimeout: {},
	CodeCancelled: {}, CodeUnavailable: {}, CodeInternal: {},
}

func (c ErrorCode) Valid() bool {
	_, ok := stableErrorCodes[c]
	return ok
}

type ErrorDetail struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	Retryable bool      `json:"retryable"`
}

func (e ErrorDetail) Error() string {
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func validateErrorDetail(e ErrorDetail) error {
	if !e.Code.Valid() {
		return newError(CodeInvalidArgument, "unknown error code %q", e.Code)
	}
	if strings.TrimSpace(e.Message) == "" {
		return newError(CodeInvalidArgument, "error message must not be empty")
	}
	if len(e.Message) > MaxErrorMessageBytes {
		return newError(CodeInvalidArgument, "error message exceeds %d bytes", MaxErrorMessageBytes)
	}
	return nil
}

func AsErrorDetail(err error) (ErrorDetail, bool) {
	var detail ErrorDetail
	if errors.As(err, &detail) {
		return detail, true
	}
	return ErrorDetail{}, false
}

func newError(code ErrorCode, format string, args ...any) ErrorDetail {
	return ErrorDetail{Code: code, Message: fmt.Sprintf(format, args...)}
}
