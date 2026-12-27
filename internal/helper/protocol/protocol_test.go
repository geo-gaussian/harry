package protocol

import (
	"errors"
	"strings"
	"testing"
)

func assertCode(t *testing.T, err error, want ErrorCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want %s", want)
	}
	detail, ok := AsErrorDetail(err)
	if !ok {
		t.Fatalf("error %v has no ErrorDetail, want %s", err, want)
	}
	if detail.Code != want {
		t.Fatalf("error code = %s, want %s (%v)", detail.Code, want, err)
	}
}
func TestErrorCodesDetailsAndChannels(t *testing.T) {
	for code := range stableErrorCodes {
		if !code.Valid() {
			t.Fatalf("ErrorCode(%q).Valid() = false", code)
		}
	}
	if ErrorCode("bogus").Valid() {
		t.Fatal("unknown error code reported valid")
	}
	withMessage := ErrorDetail{Code: CodeNotFound, Message: "missing"}
	if got := withMessage.Error(); got != "not_found: missing" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (ErrorDetail{Code: CodeBusy}).Error(); got != "busy" {
		t.Fatalf("Error() = %q", got)
	}
	if _, ok := AsErrorDetail(errors.New("plain")); ok {
		t.Fatal("AsErrorDetail() accepted a plain error")
	}
	if detail, ok := AsErrorDetail(withMessage); !ok || detail != withMessage {
		t.Fatalf("AsErrorDetail() = %+v, %v", detail, ok)
	}

	for _, channel := range []Channel{ChannelStdin, ChannelStdout, ChannelStderr, ChannelData} {
		if !channel.valid() {
			t.Fatalf("Channel(%q).valid() = false", channel)
		}
	}
	if Channel("other").valid() {
		t.Fatal("unknown channel reported valid")
	}
}
func TestOperationCatalogueAndEncodeBodyErrors(t *testing.T) {
	for name := range allowedOperations {
		if !IsOperationAllowed(name) {
			t.Fatalf("IsOperationAllowed(%q) = false", name)
		}
	}
	for _, name := range []string{"", "helper.exec", "HELPER.INFO"} {
		if IsOperationAllowed(name) {
			t.Fatalf("IsOperationAllowed(%q) = true", name)
		}
	}
	if _, err := encodeBody(make(chan int)); ErrorCodeOfInternal(err) != CodeInternal {
		t.Fatalf("encodeBody(chan) error = %v, want internal", err)
	}
	if _, err := encodeBody(strings.Repeat("a", MaxFrameBytes)); ErrorCodeOfInternal(err) != CodeTooLarge {
		t.Fatalf("encodeBody(large) error = %v, want too_large", err)
	}
}

func ErrorCodeOfInternal(err error) ErrorCode {
	if detail, ok := AsErrorDetail(err); ok {
		return detail.Code
	}
	return CodeInternal
}
