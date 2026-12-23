// Package format renders Phase 3 structured records as stable tables, JSON or
// Go templates. It is read-only, performs no host I/O and never handles
// redaction; callers pass records whose secrets are already masked.
package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"text/tabwriter"
	"text/template"
)

// Mode selects one of the shared structured-output renderings.
type Mode string

const (
	// ModeTable renders human-readable columns with a header row.
	ModeTable Mode = "table"
	// ModeJSON renders one JSON document.
	ModeJSON Mode = "json"
	// ModeTemplate renders the Go-template source configured on Formatter.
	ModeTemplate Mode = "template"
)

// Error classes reported by the structured-output formatter.
var (
	// ErrInvalidFormat reports an unknown mode or format selector.
	ErrInvalidFormat = errors.New("invalid output format")
	// ErrInvalidTemplate reports malformed template syntax or execution.
	ErrInvalidTemplate = errors.New("invalid output template")
	// ErrUnsupportedValue reports a record that cannot be encoded as JSON.
	ErrUnsupportedValue = errors.New("unsupported output value")
	// ErrMissingColumns reports a table render without column definitions.
	ErrMissingColumns = errors.New("table output requires columns")
	// ErrInvalidWriter reports a nil output writer.
	ErrInvalidWriter = errors.New("invalid output writer")
)

// Renderer renders structured records in the selected mode.
type Renderer interface {
	Render(w io.Writer, mode Mode, records any) error
}

var _ Renderer = Formatter{}

// Column describes one table column. Field is a dot-separated JSON field path;
// Format may override the default cell rendering and receives nil when the
// field is missing.
type Column struct {
	Header string
	Field  string
	Format func(any) string
}

// Formatter renders typed records without mutating them. Columns controls
// table output and Template supplies the source used by ModeTemplate.
type Formatter struct {
	Columns  []Column
	Template string
}

// New returns a formatter with a copy of columns.
func New(columns []Column) *Formatter {
	return &Formatter{Columns: append([]Column(nil), columns...)}
}

// ParseFormat parses a --format selector. Empty/table/json select those modes;
// any other non-blank text is validated as a Go template.
func ParseFormat(value string) (Mode, string, error) {
	switch value {
	case "", "table":
		return ModeTable, "", nil
	case "json":
		return ModeJSON, "", nil
	}
	if strings.TrimSpace(value) == "" {
		return "", "", fmt.Errorf("%w: blank template", ErrInvalidTemplate)
	}
	if _, err := parseTemplate(value); err != nil {
		return "", "", err
	}
	return ModeTemplate, value, nil
}

// Render writes records in the selected mode. Output is buffered and only
// written after rendering succeeds, so malformed templates or encoding errors
// do not emit partial output.
func (f Formatter) Render(w io.Writer, mode Mode, records any) error {
	var data []byte
	var err error
	switch mode {
	case "", ModeTable:
		data, err = f.renderTable(records)
	case ModeJSON:
		data, err = renderJSON(records)
	case ModeTemplate:
		data, err = f.renderTemplate(records)
	default:
		return fmt.Errorf("%w: %q", ErrInvalidFormat, mode)
	}
	if err != nil {
		return err
	}
	return writeOutput(w, data)
}

// RenderSpec parses a --format selector and renders in that mode.
func (f Formatter) RenderSpec(w io.Writer, spec string, records any) error {
	mode, source, err := ParseFormat(spec)
	if err != nil {
		return err
	}
	f.Template = source
	return f.Render(w, mode, records)
}

func (f Formatter) renderTable(records any) ([]byte, error) {
	if len(f.Columns) == 0 {
		return nil, ErrMissingColumns
	}
	canonical, _, err := canonicalize(records)
	if err != nil {
		return nil, err
	}
	rows := []any{canonical}
	if list, ok := canonical.([]any); ok {
		rows = list
	}
	var out bytes.Buffer
	err = writeTable(&out, f.Columns, rows)
	return out.Bytes(), err
}

func writeTable(w io.Writer, columns []Column, rows []any) error {
	table := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	headers := make([]string, len(columns))
	for index, column := range columns {
		headers[index] = singleLine(column.Header)
	}
	_, _ = fmt.Fprintln(table, strings.Join(headers, "\t"))
	for _, row := range rows {
		cells := make([]string, len(columns))
		for index, column := range columns {
			value := lookupField(row, column.Field)
			if column.Format != nil {
				cells[index] = singleLine(column.Format(value))
			} else {
				cells[index] = defaultTableValue(value)
			}
		}
		_, _ = fmt.Fprintln(table, strings.Join(cells, "\t"))
	}
	return table.Flush()
}

func lookupField(record any, field string) any {
	if field == "" {
		return record
	}
	current := record
	for _, part := range strings.Split(field, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = object[part]
		if !ok {
			return nil
		}
	}
	return current
}

func defaultTableValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return singleLine(typed)
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	case []any, map[string]any:
		// Canonical records have already survived JSON encoding, so nested
		// values always marshal without error.
		data, _ := json.Marshal(typed)
		return singleLine(string(data))
	default:
		return singleLine(fmt.Sprint(typed))
	}
}

func singleLine(value string) string {
	cleaned := strings.Map(func(char rune) rune {
		if char < 0x20 || char == 0x7f {
			return ' '
		}
		return char
	}, value)
	return strings.TrimSpace(cleaned)
}

func renderJSON(records any) ([]byte, error) {
	data, err := encodeRecords(records)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func encodeRecords(records any) ([]byte, error) {
	if records == nil || isNilSlice(records) {
		return []byte("[]"), nil
	}
	data, err := json.Marshal(records)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedValue, err)
	}
	return data, nil
}

func isNilSlice(records any) bool {
	value := reflect.ValueOf(records)
	return value.Kind() == reflect.Slice && value.IsNil()
}

func (f Formatter) renderTemplate(records any) ([]byte, error) {
	if f.Template == "" {
		return nil, fmt.Errorf("%w: template is empty", ErrInvalidTemplate)
	}
	parsed, err := parseTemplate(f.Template)
	if err != nil {
		return nil, err
	}
	canonical, _, err := canonicalize(records)
	if err != nil {
		return nil, err
	}
	items := []any{canonical}
	if list, ok := canonical.([]any); ok {
		items = list
	}
	var out bytes.Buffer
	for _, item := range items {
		var itemOut bytes.Buffer
		if err := parsed.Execute(&itemOut, item); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTemplate, err)
		}
		rendered := itemOut.Bytes()
		out.Write(rendered)
		if len(rendered) > 0 && rendered[len(rendered)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
	return out.Bytes(), nil
}

func parseTemplate(source string) (*template.Template, error) {
	parsed, err := template.New("format").Option("missingkey=error").Parse(source)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTemplate, err)
	}
	return parsed, nil
}

func canonicalize(records any) (any, []byte, error) {
	data, err := encodeRecords(records)
	if err != nil {
		return nil, nil, err
	}
	value, err := decodeCanonical(data)
	return value, data, err
}

func decodeCanonical(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("%w: decoding records: %w", ErrUnsupportedValue, err)
	}
	return value, nil
}

func writeOutput(w io.Writer, data []byte) error {
	if w == nil {
		return ErrInvalidWriter
	}
	if len(data) == 0 {
		return nil
	}
	written, err := w.Write(data)
	if err != nil {
		return fmt.Errorf("writing formatted output: %w", err)
	}
	if written != len(data) {
		return fmt.Errorf("writing formatted output: %w", io.ErrShortWrite)
	}
	return nil
}
