package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type sampleResources struct {
	Memory string `json:"memory"`
	CPUs   int    `json:"cpus,omitempty"`
}

type sampleRecord struct {
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name"`
	State     string            `json:"state,omitempty"`
	Active    bool              `json:"active"`
	ExitCode  *int              `json:"exit_code,omitempty"`
	Resources *sampleResources  `json:"resources,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	Values    []string          `json:"values,omitempty"`
}

func TestParseFormat(t *testing.T) {
	cases := []struct {
		value      string
		wantMode   Mode
		wantSource string
	}{
		{value: "", wantMode: ModeTable},
		{value: "table", wantMode: ModeTable},
		{value: "json", wantMode: ModeJSON},
		{value: "{{.name}}", wantMode: ModeTemplate, wantSource: "{{.name}}"},
		{value: "literal", wantMode: ModeTemplate, wantSource: "literal"},
	}
	for _, testCase := range cases {
		t.Run(testCase.value, func(t *testing.T) {
			mode, source, err := ParseFormat(testCase.value)
			if err != nil {
				t.Fatalf("ParseFormat error: %v", err)
			}
			if mode != testCase.wantMode || source != testCase.wantSource {
				t.Fatalf("ParseFormat = (%q, %q), want (%q, %q)",
					mode, source, testCase.wantMode, testCase.wantSource)
			}
		})
	}
	for _, value := range []string{"   ", "{{"} {
		t.Run("invalid "+value, func(t *testing.T) {
			if _, _, err := ParseFormat(value); !errors.Is(err, ErrInvalidTemplate) {
				t.Fatalf("ParseFormat(%q) error = %v, want ErrInvalidTemplate", value, err)
			}
		})
	}
}

func TestRenderTable(t *testing.T) {
	exitCode := 7
	records := []sampleRecord{
		{
			ID:        "a1",
			Name:      "web",
			State:     "running",
			Active:    true,
			Resources: &sampleResources{Memory: "256m", CPUs: 2},
			Labels:    map[string]string{"env": "dev"},
			Values:    []string{"one", "two"},
		},
		{
			Name:     "db",
			State:    "exited",
			ExitCode: &exitCode,
		},
	}
	columns := []Column{
		{Header: "NAME", Field: "name"},
		{Header: "STATE", Field: "state"},
		{Header: "MEMORY", Field: "resources.memory"},
		{Header: "ACTIVE", Field: "active"},
		{Header: "EXIT", Field: "exit_code"},
		{Header: "LABELS", Field: "labels"},
		{Header: "VALUES", Field: "values"},
		{Header: "MISSING", Field: "missing"},
		{Header: "CUSTOM", Field: "resources.memory", Format: func(value any) string {
			if value == nil {
				return "<none>"
			}
			return "mem=" + fmt.Sprint(value)
		}},
	}

	var out bytes.Buffer
	if err := New(columns).Render(&out, ModeTable, records); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	want := "NAME  STATE    MEMORY  ACTIVE  EXIT  LABELS         VALUES         MISSING  CUSTOM\n" +
		"web   running  256m    true          {\"env\":\"dev\"}  [\"one\",\"two\"]           mem=256m\n" +
		"db    exited           false   7                                            <none>\n"
	if out.String() != want {
		t.Fatalf("table output:\n%q\nwant:\n%q", out.String(), want)
	}
}

func TestRenderEmptyTable(t *testing.T) {
	formatter := New([]Column{{Header: "NAME", Field: "name"}})
	for name, testCase := range map[string]struct {
		records any
		want    string
	}{
		"nil records":      {records: nil, want: "NAME\n"},
		"nil slice":        {records: []sampleRecord(nil), want: "NAME\n"},
		"empty slice":      {records: []sampleRecord{}, want: "NAME\n"},
		"empty map object": {records: map[string]any{}, want: "NAME\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := formatter.Render(&out, "", testCase.records); err != nil {
				t.Fatalf("Render error: %v", err)
			}
			if out.String() != testCase.want {
				t.Fatalf("output = %q, want %q", out.String(), testCase.want)
			}
		})
	}
	var out bytes.Buffer
	if err := formatter.Render(&out, "", map[string]any{"name": "solo"}); err != nil {
		t.Fatalf("Render map error: %v", err)
	}
	if out.String() != "NAME\nsolo\n" {
		t.Fatalf("map output = %q", out.String())
	}
}

func TestRenderTableSanitisesText(t *testing.T) {
	formatter := New([]Column{{Header: "NA\nME", Field: "name"}})
	var out bytes.Buffer
	if err := formatter.Render(&out, ModeTable, map[string]any{"name": "we\nb\t"}); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	if out.String() != "NA ME\nwe b\n" {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRenderTableErrors(t *testing.T) {
	var out bytes.Buffer
	if err := New(nil).Render(&out, ModeTable, []sampleRecord{{Name: "web"}}); !errors.Is(err, ErrMissingColumns) {
		t.Fatalf("missing columns error = %v, want ErrMissingColumns", err)
	}
	if out.Len() != 0 {
		t.Fatalf("output written on missing columns: %q", out.String())
	}

	secret := "do-not-leak"
	record := struct {
		Token string `json:"token"`
		Bad   func()
	}{Token: secret, Bad: func() {}}
	err := New([]Column{{Header: "NAME", Field: "name"}}).Render(&out, ModeTable, record)
	if !errors.Is(err, ErrUnsupportedValue) {
		t.Fatalf("unsupported table error = %v, want ErrUnsupportedValue", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("unsupported value error leaked record secret")
	}
	if out.Len() != 0 {
		t.Fatalf("output written on unsupported table record: %q", out.String())
	}
}

func TestRenderJSON(t *testing.T) {
	exitCode := 7
	records := []sampleRecord{
		{
			ID:        "a1",
			Name:      "web",
			State:     "running",
			Active:    true,
			Resources: &sampleResources{Memory: "256m", CPUs: 2},
			Labels:    map[string]string{"env": "dev"},
			Values:    []string{"one", "two"},
		},
		{
			Name:     "db",
			State:    "exited",
			ExitCode: &exitCode,
		},
	}
	cases := []struct {
		name    string
		records any
		want    string
	}{
		{
			name:    "slice",
			records: records,
			want: `[{"id":"a1","name":"web","state":"running","active":true,` +
				`"resources":{"memory":"256m","cpus":2},"labels":{"env":"dev"},` +
				`"values":["one","two"]},{"name":"db","state":"exited",` +
				`"active":false,"exit_code":7}]` + "\n",
		},
		{
			name:    "object",
			records: records[0],
			want: `{"id":"a1","name":"web","state":"running","active":true,` +
				`"resources":{"memory":"256m","cpus":2},"labels":{"env":"dev"},` +
				`"values":["one","two"]}` + "\n",
		},
		{name: "nil records", records: nil, want: "[]\n"},
		{name: "nil slice", records: []sampleRecord(nil), want: "[]\n"},
		{name: "empty slice", records: []sampleRecord{}, want: "[]\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := New(nil).Render(&out, ModeJSON, testCase.records); err != nil {
				t.Fatalf("Render error: %v", err)
			}
			if out.String() != testCase.want {
				t.Fatalf("JSON output = %q, want %q", out.String(), testCase.want)
			}
		})
	}
}

func TestRenderJSONUnsupportedValue(t *testing.T) {
	secret := "do-not-leak"
	record := struct {
		Token string `json:"token"`
		Bad   func()
	}{Token: secret, Bad: func() {}}
	var out bytes.Buffer
	err := New(nil).Render(&out, ModeJSON, record)
	if !errors.Is(err, ErrUnsupportedValue) {
		t.Fatalf("error = %v, want ErrUnsupportedValue", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked secret: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("output written on unsupported record: %q", out.String())
	}
}

func TestRenderTemplate(t *testing.T) {
	records := []sampleRecord{
		{Name: "web", State: "running", Resources: &sampleResources{Memory: "256m"}},
		{Name: "db", State: "exited", Active: true, Resources: &sampleResources{Memory: "512m"}},
	}
	cases := []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "adds newline per record",
			template: "{{.name}} {{.state}} {{.resources.memory}}",
			want:     "web running 256m\ndb exited 512m\n",
		},
		{
			name:     "keeps explicit newline",
			template: "{{.name}}\n",
			want:     "web\ndb\n",
		},
		{
			name:     "skips empty rendering",
			template: "{{if .active}}{{.name}}{{end}}",
			want:     "db\n",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			formatter := Formatter{Template: testCase.template}
			var out bytes.Buffer
			if err := formatter.Render(&out, ModeTemplate, records); err != nil {
				t.Fatalf("Render error: %v", err)
			}
			if out.String() != testCase.want {
				t.Fatalf("template output = %q, want %q", out.String(), testCase.want)
			}
		})
	}

	var out bytes.Buffer
	formatter := Formatter{Template: "{{.name}}"}
	if err := formatter.Render(&out, ModeTemplate, map[string]any{"name": "solo"}); err != nil {
		t.Fatalf("object Render error: %v", err)
	}
	if out.String() != "solo\n" {
		t.Fatalf("object template output = %q", out.String())
	}
	if err := formatter.Render(failingWriter{err: errors.New("unexpected write")},
		ModeTemplate, []sampleRecord(nil)); err != nil {
		t.Fatalf("empty list Render error: %v", err)
	}
}

func TestRenderTemplateErrors(t *testing.T) {
	cases := []struct {
		name     string
		template string
		records  any
		want     error
	}{
		{name: "empty template", template: "", records: []sampleRecord{{Name: "web"}}},
		{name: "malformed template", template: "{{", records: []sampleRecord{{Name: "web"}}},
		{name: "unknown field", template: "{{.missing}}", records: []sampleRecord{{Name: "web"}}},
		{
			name:     "error after rendering first record",
			template: "{{.resources.memory}}",
			records:  []sampleRecord{{Name: "web", Resources: &sampleResources{Memory: "256m"}}, {Name: "db"}},
		},
		{name: "unsupported value", template: "{{.name}}", records: []any{func() {}}, want: ErrUnsupportedValue},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			want := testCase.want
			if want == nil {
				want = ErrInvalidTemplate
			}
			formatter := Formatter{Template: testCase.template}
			var out bytes.Buffer
			err := formatter.Render(&out, ModeTemplate, testCase.records)
			if !errors.Is(err, want) {
				t.Fatalf("error = %v, want %v", err, want)
			}
			if out.Len() != 0 {
				t.Fatalf("partial output written: %q", out.String())
			}
		})
	}
}

func TestRenderSpec(t *testing.T) {
	records := []sampleRecord{{Name: "web", State: "running"}}
	columns := []Column{
		{Header: "NAME", Field: "name"},
		{Header: "STATE", Field: "state"},
	}
	cases := []struct {
		name string
		spec string
		want string
	}{
		{name: "table default", spec: "", want: "NAME  STATE\nweb   running\n"},
		{name: "json", spec: "json", want: `[{"name":"web","state":"running","active":false}]` + "\n"},
		{name: "template", spec: "{{.name}}={{.state}}", want: "web=running\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			formatter := Formatter{Columns: columns}
			var out bytes.Buffer
			if err := formatter.RenderSpec(&out, testCase.spec, records); err != nil {
				t.Fatalf("RenderSpec error: %v", err)
			}
			if out.String() != testCase.want {
				t.Fatalf("output = %q, want %q", out.String(), testCase.want)
			}
			if formatter.Template != "" {
				t.Fatalf("RenderSpec mutated original formatter template to %q", formatter.Template)
			}
		})
	}
	var out bytes.Buffer
	if err := (Formatter{}).RenderSpec(&out, "{{", records); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("invalid template error = %v, want ErrInvalidTemplate", err)
	}
	if out.Len() != 0 {
		t.Fatalf("output written on invalid selector: %q", out.String())
	}
}

func TestRenderRejectsInvalidMode(t *testing.T) {
	var out bytes.Buffer
	if err := New(nil).Render(&out, Mode("xml"), []sampleRecord{{Name: "web"}}); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("error = %v, want ErrInvalidFormat", err)
	}
	if out.Len() != 0 {
		t.Fatalf("output written on invalid mode: %q", out.String())
	}
}

func TestRenderWriteFailures(t *testing.T) {
	records := []sampleRecord{{Name: "web"}}
	if err := New(nil).Render(nil, ModeJSON, records); !errors.Is(err, ErrInvalidWriter) {
		t.Fatalf("nil writer error = %v, want ErrInvalidWriter", err)
	}

	writeErr := errors.New("closed output")
	err := New(nil).Render(failingWriter{err: writeErr}, ModeJSON, records)
	if !errors.Is(err, writeErr) {
		t.Fatalf("writer error = %v, want wrapped %v", err, writeErr)
	}

	formatter := New([]Column{{Header: "NAME", Field: "name"}})
	err = formatter.Render(shortWriter{}, ModeTable, records)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write error = %v, want io.ErrShortWrite", err)
	}
}

func TestLookupField(t *testing.T) {
	record := map[string]any{
		"name": "web",
		"resources": map[string]any{
			"memory": "256m",
		},
	}
	root, ok := lookupField(record, "").(map[string]any)
	if !ok || root["name"] != "web" {
		t.Fatalf("root lookup = %#v", root)
	}
	for _, testCase := range []struct {
		field string
		want  any
	}{
		{field: "name", want: "web"},
		{field: "resources.memory", want: "256m"},
		{field: "missing", want: nil},
		{field: "name.inner", want: nil},
	} {
		if got := lookupField(record, testCase.field); got != testCase.want {
			t.Fatalf("lookupField(%q) = %#v, want %#v", testCase.field, got, testCase.want)
		}
	}
	if got := lookupField("text", "name"); got != nil {
		t.Fatalf("scalar record lookup = %#v", got)
	}
}

func TestDefaultTableValue(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{name: "nil", value: nil, want: ""},
		{name: "string", value: "a\nb", want: "a b"},
		{name: "number", value: json.Number("42"), want: "42"},
		{name: "bool", value: true, want: "true"},
		{name: "list", value: []any{json.Number("1"), "two"}, want: `[1,"two"]`},
		{name: "map", value: map[string]any{"a": json.Number("1")}, want: `{"a":1}`},
		{name: "other", value: 42, want: "42"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := defaultTableValue(testCase.value); got != testCase.want {
				t.Fatalf("defaultTableValue = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestSingleLine(t *testing.T) {
	if got := singleLine("a\nb\tc\x7fd"); got != "a b c d" {
		t.Fatalf("singleLine control characters = %q", got)
	}
	if got := singleLine("caf\u00e9"); got != "caf\u00e9" {
		t.Fatalf("singleLine non-ASCII = %q", got)
	}
}

func TestDecodeCanonicalError(t *testing.T) {
	if _, err := decodeCanonical([]byte("{")); !errors.Is(err, ErrUnsupportedValue) {
		t.Fatalf("decodeCanonical error = %v, want ErrUnsupportedValue", err)
	}
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) {
	return len(data) - 1, nil
}
