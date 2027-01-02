package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/jail"
)

func TestFormatCellHelpers(t *testing.T) {
	if cellValue("not-a-map", "id") != nil || cellValue(map[string]any{"id": "x"}, "id") != "x" {
		t.Error("cellValue mismatch")
	}
	if cellString(nil) != "" || cellString("x") != "x" || cellString(json.Number("12")) != "12" ||
		cellString(true) != "true" || cellString(42) != "42" {
		t.Error("cellString mismatch")
	}
	if dashCell("") != "-" || dashCell("value") != "value" {
		t.Error("dashCell mismatch")
	}
	if portsCell(nil) != "-" || portsCell([]any{}) != "-" || portsCell("bad") != "-" {
		t.Error("empty portsCell mismatch")
	}
	ports := portsCell([]any{
		map[string]any{"host_port": "8080", "jail_port": "80"},
		map[string]any{"host_ip": "127.0.0.1", "host_port": "8443", "jail_port": "443", "protocol": "udp"},
	})
	if ports != "8080->80/tcp,127.0.0.1:8443->443/udp" {
		t.Errorf("portsCell = %q", ports)
	}
	row := map[string]any{"state": "exited", "exit_code": json.Number("7")}
	if got := jailStatusCell(row); got != "exited (7)" {
		t.Errorf("exited status = %q", got)
	}
	if got := jailStatusCell(map[string]any{"state": "exited"}); got != "exited" {
		t.Errorf("exited without code = %q", got)
	}
	if got := jailStatusCell(map[string]any{"state": "running"}); got != "running" {
		t.Errorf("running status = %q", got)
	}
	if got := jailStatusCell(map[string]any{}); got != "" {
		t.Errorf("empty status = %q", got)
	}
}

func TestFormatIntegerAndIdentityHelpers(t *testing.T) {
	cases := []struct {
		value any
		want  int64
		ok    bool
	}{
		{value: json.Number("12"), want: 12, ok: true},
		{value: json.Number("bad"), ok: false},
		{value: float64(7), want: 7, ok: true},
		{value: int64(8), want: 8, ok: true},
		{value: 9, want: 9, ok: true},
		{value: "x", ok: false},
		{value: nil, ok: false},
	}
	for _, testCase := range cases {
		got, ok := cellInteger(testCase.value)
		if got != testCase.want || ok != testCase.ok {
			t.Errorf("cellInteger(%v) = %d, %v", testCase.value, got, ok)
		}
	}
}
func TestOutputRecordHelpers(t *testing.T) {
	imageRefs := []struct {
		ref  jail.ImageRef
		want string
	}{
		{jail.ImageRef{Repository: "demo", Tag: "latest"}, "demo:latest"},
		{jail.ImageRef{Repository: "demo"}, "demo"},
		{jail.ImageRef{Tag: "latest"}, "latest"},
		{jail.ImageRef{Identity: "demo:latest@sha256:x"}, "demo:latest@sha256:x"},
		{jail.ImageRef{}, ""},
	}
	for _, testCase := range imageRefs {
		if got := jailImageName(testCase.ref); got != testCase.want {
			t.Errorf("jailImageName(%+v) = %q", testCase.ref, got)
		}
	}
	if got := jailVolumeNames(nil); len(got) != 0 {
		t.Errorf("nil volumes = %v", got)
	}
	env := redactedEnv(map[string]string{"A": "secret"})
	if len(env) != 1 || env["A"] != "***" {
		t.Errorf("redactedEnv = %v", env)
	}
	if len(redactedEnv(nil)) != 0 {
		t.Error("redactedEnv(nil) returned values")
	}
	if nonNilStrings(nil) == nil || nonNilMap(nil) == nil || nonNilMounts(nil) == nil || nonNilPorts(nil) == nil {
		t.Error("nonNil helpers returned nil")
	}
	original := map[string]string{"A": "1"}
	copied := nonNilMap(original)
	copied["A"] = "2"
	if original["A"] != "1" {
		t.Error("nonNilMap aliased input")
	}
}
func TestJailOutputHelpers(t *testing.T) {
	imageRefs := []struct {
		ref  jail.ImageRef
		want string
	}{
		{jail.ImageRef{Repository: "demo", Tag: "latest"}, "demo:latest"},
		{jail.ImageRef{Repository: "demo"}, "demo"},
		{jail.ImageRef{Tag: "latest"}, "latest"},
		{jail.ImageRef{Identity: "demo:latest@sha256:x"}, "demo:latest@sha256:x"},
		{jail.ImageRef{}, ""},
	}
	for _, testCase := range imageRefs {
		if got := jailImageName(testCase.ref); got != testCase.want {
			t.Errorf("jailImageName(%+v) = %q", testCase.ref, got)
		}
	}
	if got := jailVolumeNames(nil); len(got) != 0 {
		t.Errorf("nil volumes = %v", got)
	}
	env := redactedEnv(map[string]string{"A": "secret"})
	if len(env) != 1 || env["A"] != "***" {
		t.Errorf("redactedEnv = %v", env)
	}
	if len(redactedEnv(nil)) != 0 {
		t.Error("redactedEnv(nil) returned values")
	}
	if nonNilStrings(nil) == nil || nonNilMap(nil) == nil || nonNilMounts(nil) == nil || nonNilPorts(nil) == nil {
		t.Error("nonNil helpers returned nil")
	}
	original := map[string]string{"A": "1"}
	copied := nonNilMap(original)
	copied["A"] = "2"
	if original["A"] != "1" {
		t.Error("nonNilMap aliased input")
	}
	minimal := jailOutput(jail.Jail{ID: "a1b2c3d4e5"})
	if minimal.Command == nil || minimal.Entrypoint == nil || minimal.Env == nil || minimal.Labels == nil ||
		minimal.Mounts == nil || minimal.Volumes == nil || minimal.Ports == nil || minimal.Capabilities == nil {
		t.Errorf("minimal jail output has nil collections: %+v", minimal)
	}
	outputs := jailOutputs([]jail.Jail{{ID: "a1b2c3d4e5"}})
	if len(outputs) != 1 || outputs[0].ID != "a1b2c3d4e5" {
		t.Errorf("jailOutputs = %+v", outputs)
	}
}

func TestRenderQuietTableAndErrors(t *testing.T) {
	out := &bytes.Buffer{}
	records := []idOutput{{ID: "one"}}
	values := []string{"one"}
	if err := renderQuiet(out, "ps", "", values, idColumns(), records); err != nil || out.String() != "one\n" {
		t.Fatalf("renderQuiet err=%v out=%q", err, out.String())
	}
	out.Reset()
	if err := renderQuiet(out, "ps", "json", values, idColumns(), records); err != nil ||
		out.String() != "[{\"id\":\"one\"}]\n" {
		t.Fatalf("renderQuiet JSON err=%v out=%q", err, out.String())
	}
	if err := renderQuiet(failingWriter{}, "ps", "", values, idColumns(), records); err == nil {
		t.Fatal("renderQuiet write failure returned no error")
	}
	if err := renderQuiet(&bytes.Buffer{}, "ps", "{{", values, idColumns(), records); err == nil {
		t.Fatal("renderQuiet invalid format returned no error")
	}
	if err := renderStructured(&bytes.Buffer{}, "ps", "", nil, []idOutput{{ID: "one"}}); !errors.Is(
		err,
		format.ErrMissingColumns,
	) {
		t.Fatalf("renderStructured table error = %v", err)
	}
}
