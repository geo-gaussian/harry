package protocol

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func validRequest() Request {
	return Request{
		Kind:      KindRequest,
		Protocol:  Version,
		ID:        "req-1",
		Operation: "helper.info",
		Params:    json.RawMessage(`{}`),
	}
}
func validResponse() Response {
	return Response{
		Kind:     KindResponse,
		Protocol: Version,
		ID:       "req-1",
		OK:       true,
		Result:   json.RawMessage(`{"ready":true}`),
	}
}
func validStreamFrame() StreamFrame {
	return StreamFrame{
		Kind:     KindStream,
		Protocol: Version,
		ID:       "req-1",
		Stream:   2,
		Channel:  ChannelStdout,
		Seq:      3,
		Data:     []byte("hello"),
	}
}

func validCancelFrame() CancelFrame {
	return CancelFrame{Kind: KindCancel, Protocol: Version, ID: "req-1", Stream: 2}
}

func TestEncodeDecodeRoundTripAndNilData(t *testing.T) {
	valid := []any{
		validRequest(),
		validResponse(),
		Response{
			Kind: KindResponse, Protocol: Version, ID: "req-2", OK: false,
			Error: &ErrorDetail{Code: CodeUnavailable, Message: "helper is stopped", Retryable: true},
		},
		validStreamFrame(),
		validCancelFrame(),
	}
	for _, message := range valid {
		body, err := EncodeMessage(message)
		if err != nil {
			t.Fatalf("EncodeMessage(%T) = %v", message, err)
		}
		decoded, err := DecodeMessage(body)
		if err != nil {
			t.Fatalf("DecodeMessage(%T) = %v", message, err)
		}
		if !reflect.DeepEqual(decoded, message) {
			t.Fatalf("DecodeMessage() = %#v, want %#v", decoded, message)
		}
	}

	nilData := validStreamFrame()
	nilData.Data = nil
	body, err := EncodeMessage(nilData)
	if err != nil {
		t.Fatalf("EncodeMessage(nil data) = %v", err)
	}
	if !bytes.Contains(body, []byte(`"data":""`)) {
		t.Fatalf("encoded nil data = %s, want empty base64 string", body)
	}
	decoded, err := DecodeMessage(body)
	if err != nil {
		t.Fatalf("DecodeMessage(nil data) = %v", err)
	}
	if frame := decoded.(StreamFrame); len(frame.Data) != 0 {
		t.Fatalf("Decoded data = %v", frame.Data)
	}
	_, err = EncodeMessage("unsupported")
	assertCode(t, err, CodeInvalidArgument)
}

func TestEncodeMessageValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func() any
		code   ErrorCode
	}{
		{"request wrong kind", func() any { r := validRequest(); r.Kind = KindResponse; return r }, CodeBadFrame},
		{"request wrong protocol", func() any { r := validRequest(); r.Protocol = 2; return r }, CodeBadVersion},
		{"request empty id", func() any { r := validRequest(); r.ID = ""; return r }, CodeInvalidArgument},
		{
			"request long id",
			func() any { r := validRequest(); r.ID = strings.Repeat("a", MaxIDBytes+1); return r },
			CodeInvalidArgument,
		},
		{
			"request invalid utf8 id",
			func() any { r := validRequest(); r.ID = string([]byte{0xff}); return r },
			CodeInvalidArgument,
		},
		{"request control id", func() any { r := validRequest(); r.ID = "bad\x00id"; return r }, CodeInvalidArgument},
		{
			"request unknown operation",
			func() any { r := validRequest(); r.Operation = "helper.shell"; return r },
			CodeUnknownOperation,
		},
		{"request missing params", func() any { r := validRequest(); r.Params = nil; return r }, CodeInvalidArgument},
		{
			"request whitespace params",
			func() any { r := validRequest(); r.Params = json.RawMessage("  "); return r },
			CodeInvalidArgument,
		},
		{
			"request array params",
			func() any { r := validRequest(); r.Params = json.RawMessage(`[]`); return r },
			CodeInvalidArgument,
		},
		{
			"request invalid params",
			func() any { r := validRequest(); r.Params = json.RawMessage(`{"x":}`); return r },
			CodeInvalidArgument,
		},
		{"response wrong kind", func() any { r := validResponse(); r.Kind = KindRequest; return r }, CodeBadFrame},
		{"response wrong protocol", func() any { r := validResponse(); r.Protocol = 9; return r }, CodeBadVersion},
		{"response empty id", func() any { r := validResponse(); r.ID = ""; return r }, CodeInvalidArgument},
		{"response ok with error", func() any {
			r := validResponse()
			r.Error = &ErrorDetail{Code: CodeBusy, Message: "busy"}
			return r
		}, CodeInvalidArgument},
		{"response ok without result", func() any { r := validResponse(); r.Result = nil; return r }, CodeInvalidArgument},
		{
			"response ok with invalid result",
			func() any { r := validResponse(); r.Result = json.RawMessage(`{`); return r },
			CodeInvalidArgument,
		},
		{"response failed with result", func() any {
			r := validResponse()
			r.OK = false
			r.Error = &ErrorDetail{Code: CodeBusy, Message: "busy"}
			return r
		}, CodeInvalidArgument},
		{"response failed without error", func() any {
			r := validResponse()
			r.OK, r.Result, r.Error = false, nil, nil
			return r
		}, CodeInvalidArgument},
		{"response failed unknown error code", func() any {
			r := validResponse()
			r.OK, r.Result = false, nil
			r.Error = &ErrorDetail{Code: "unknown", Message: "bad"}
			return r
		}, CodeInvalidArgument},
		{"response failed empty error message", func() any {
			r := validResponse()
			r.OK, r.Result = false, nil
			r.Error = &ErrorDetail{Code: CodeBusy, Message: "  "}
			return r
		}, CodeInvalidArgument},
		{"response failed long error message", func() any {
			r := validResponse()
			r.OK, r.Result = false, nil
			r.Error = &ErrorDetail{Code: CodeBusy, Message: strings.Repeat("a", MaxErrorMessageBytes+1)}
			return r
		}, CodeInvalidArgument},
		{"stream wrong kind", func() any { f := validStreamFrame(); f.Kind = KindCancel; return f }, CodeBadFrame},
		{"stream wrong protocol", func() any { f := validStreamFrame(); f.Protocol = 2; return f }, CodeBadVersion},
		{"stream empty id", func() any { f := validStreamFrame(); f.ID = ""; return f }, CodeInvalidArgument},
		{
			"stream invalid channel",
			func() any { f := validStreamFrame(); f.Channel = "other"; return f },
			CodeInvalidArgument,
		},
		{
			"stream too large",
			func() any { f := validStreamFrame(); f.Data = make([]byte, MaxStreamBytes+1); return f },
			CodeTooLarge,
		},
		{"cancel wrong kind", func() any { f := validCancelFrame(); f.Kind = KindRequest; return f }, CodeBadFrame},
		{"cancel wrong protocol", func() any { f := validCancelFrame(); f.Protocol = 0; return f }, CodeBadVersion},
		{"cancel empty id", func() any { f := validCancelFrame(); f.ID = ""; return f }, CodeInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := EncodeMessage(tc.mutate())
			assertCode(t, err, tc.code)
		})
	}

	huge := validRequest()
	huge.Params = json.RawMessage(`{"blob":"` + strings.Repeat("a", MaxFrameBytes) + `"}`)
	_, err := EncodeMessage(huge)
	assertCode(t, err, CodeTooLarge)
}

func TestDecodeMessageErrors(t *testing.T) {
	large := validStreamFrame()
	large.Data = make([]byte, MaxStreamBytes+1)
	largeBody, err := json.Marshal(large)
	if err != nil {
		t.Fatal(err)
	}
	validBody, err := EncodeMessage(validRequest())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		body []byte
		code ErrorCode
	}{
		{"empty", nil, CodeBadJSON},
		{"invalid utf8", []byte{0xff}, CodeBadJSON},
		{"malformed", []byte(`{"kind":`), CodeBadJSON},
		{"missing kind", []byte(`{}`), CodeBadFrame},
		{"unknown kind", []byte(`{"kind":"bogus"}`), CodeBadFrame},
		{
			"request invalid validation",
			[]byte(`{"kind":"request","protocol":2,"id":"r","operation":"helper.info","params":{}}`),
			CodeBadVersion,
		},
		{
			"request unknown field",
			[]byte(`{"kind":"request","protocol":1,"id":"r","operation":"helper.info","params":{},"extra":1}`),
			CodeUnknownField,
		},
		{"response validation", []byte(`{"kind":"response","protocol":1,"id":"r","ok":true}`), CodeInvalidArgument},
		{
			"response unknown field",
			[]byte(`{"kind":"response","protocol":1,"id":"r","ok":true,"result":{},"extra":1}`),
			CodeUnknownField,
		},
		{
			"stream validation",
			[]byte(`{"kind":"stream","protocol":1,"id":"r","stream":1,"channel":"bogus","seq":1,"data":"","eof":false}`),
			CodeInvalidArgument,
		},
		{
			"stream invalid base64",
			[]byte(`{"kind":"stream","protocol":1,"id":"r","stream":1,"channel":"stdout","seq":1,"data":"%%%","eof":false}`),
			CodeBadJSON,
		},
		{
			"stream unknown field",
			[]byte(
				`{"kind":"stream","protocol":1,"id":"r","stream":1,"channel":"stdout","seq":1,"data":"","eof":false,"extra":1}`,
			),
			CodeUnknownField,
		},
		{"stream too large", largeBody, CodeTooLarge},
		{"cancel validation", []byte(`{"kind":"cancel","protocol":2,"id":"r","stream":1}`), CodeBadVersion},
		{"cancel unknown field", []byte(`{"kind":"cancel","protocol":1,"id":"r","stream":1,"extra":1}`), CodeUnknownField},
		{"multiple values", append(append([]byte{}, validBody...), []byte("{}")...), CodeBadJSON},
		{"trailing garbage", append(append([]byte{}, validBody...), []byte("garbage")...), CodeBadJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeMessage(tc.body)
			assertCode(t, err, tc.code)
		})
	}
}
