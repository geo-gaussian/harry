package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
)

func requireFormatFields(t *testing.T, record map[string]any, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if _, ok := record[field]; !ok {
			t.Errorf("record missing field %q: %v", field, record)
		}
	}
}

func TestStructuredOutputRecordModelsCoverContract(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	history := lifecycle.HistoryEntry{
		Layer: "sha256:layer", Parent: "sha256:base", CreatedAt: &now,
		Instruction: "COPY payload.conf /opt/app", Skipped: false,
	}
	cases := []struct {
		name       string
		columns    []format.Column
		records    any
		fields     []string
		extraCheck func(*testing.T, []map[string]any, string)
		template   string
		want       string
		rowWants   []string
	}{
		{
			name: "jail", columns: jailListColumns(),
			records: jailOutputs([]jail.Jail{observeJailFixture()}),
			fields: []string{"id", "name", "image", "state", "runtime_mode", "hostname", "address",
				"command", "entrypoint", "user", "workdir", "env", "labels", "mounts", "volumes", "ports",
				"resources", "applied_resources", "restart_policy", "capabilities", "exit_code", "created_at",
				"started_at", "finished_at"},
			extraCheck: func(t *testing.T, decoded []map[string]any, output string) {
				if strings.Contains(output, "do-not-print") ||
					decoded[0]["env"].(map[string]any)["SECRET"] != "***" {
					t.Errorf("jail env was not redacted: %s", output)
				}
			},
			template: "{{.name}} {{.state}} {{.resources.memory}}", want: "web running 256m\n",
			rowWants: []string{"a1b2c3d4e5", "web", "demo:latest", "127.0.0.1:8443->443/tcp", "running",
				"RESOURCES", "APPLIED", "cpus=1,memory=256m"},
		},
		{
			name: "image", columns: imageListColumns(now),
			records: imageOutputs([]jail.Image{observeImageFixture()}),
			fields: []string{"id", "identity", "repository", "tag", "digest", "kind", "base_image", "layers",
				"size_bytes", "architecture", "release", "source_url", "checksum", "created_at", "config", "labels"},
			extraCheck: func(t *testing.T, decoded []map[string]any, output string) {
				config := decoded[0]["config"].(map[string]any)
				requireFormatFields(t, config, "env", "expose", "workdir", "user", "shell", "entrypoint",
					"cmd", "labels", "maintainer", "stop_signal", "healthcheck", "healthcheck_cleared", "volumes")
				if strings.Contains(output, "do-not-print") ||
					config["env"].(map[string]any)["SECRET"] != "***" {
					t.Errorf("image env was not redacted: %s", output)
				}
			},
			template: "{{.identity}} {{.config.workdir}} {{.config.maintainer}}",
			want:     observeImageFixture().Identity + " /app Ops\n",
			rowWants: []string{observeImageFixture().Identity, "sha256:aaaaaaaaaaaa", "2.0KB"},
		},
		{
			name: "history", columns: historyColumns(), records: []lifecycle.HistoryEntry{history},
			fields: []string{"layer", "parent", "created_at", "instruction"},
			extraCheck: func(t *testing.T, _ []map[string]any, output string) {
				if !strings.Contains(output, `"parent":"sha256:base"`) {
					t.Errorf("history parent missing: %s", output)
				}
			},
			template: "{{.layer}} {{.instruction}}", want: "sha256:layer COPY payload.conf /opt/app\n",
			rowWants: []string{"sha256:layer", "COPY payload.conf /opt/app"},
		},
		{
			name: "volume", columns: volumeListColumns(),
			records: []volumeOutputRecord{observeVolumeOutputFixture()},
			fields: []string{"name", "id", "driver", "dataset", "mountpoint", "options", "size_bytes",
				"anonymous", "labels", "scope", "created_at", "in_use", "references"},
			template: "{{.name}} {{.in_use}}", want: "data true\n",
			rowWants: []string{"data", "zfs", "1.0KB", "yes"},
		},
		{
			name: "port", columns: portListColumns(),
			records:  []portOutputRecord{{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"}},
			fields:   []string{"host_ip", "host_port", "jail_port", "protocol"},
			template: "{{.host_port}} {{.jail_port}} {{.protocol}}", want: "8080 80 tcp\n",
			rowWants: []string{"HOST_IP", "HOST_PORT", "JAIL_PORT", "PROTOCOL", "0.0.0.0", "8080", "80", "tcp"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			formatter := format.New(testCase.columns)
			table := &bytes.Buffer{}
			if err := formatter.RenderSpec(table, "", testCase.records); err != nil {
				t.Fatalf("table render error: %v", err)
			}
			for _, want := range testCase.rowWants {
				if !strings.Contains(table.String(), want) {
					t.Errorf("table output missing %q:\n%s", want, table.String())
				}
			}

			jsonOut := &bytes.Buffer{}
			if err := formatter.RenderSpec(jsonOut, "json", testCase.records); err != nil {
				t.Fatalf("JSON render error: %v", err)
			}
			var decoded []map[string]any
			if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil || len(decoded) != 1 {
				t.Fatalf("JSON decode len=%d err=%v output=%s", len(decoded), err, jsonOut.String())
			}
			requireFormatFields(t, decoded[0], testCase.fields...)
			if testCase.extraCheck != nil {
				testCase.extraCheck(t, decoded, jsonOut.String())
			}

			templateOut := &bytes.Buffer{}
			if err := formatter.RenderSpec(templateOut, testCase.template, testCase.records); err != nil {
				t.Fatalf("template error: %v", err)
			}
			if templateOut.String() != testCase.want {
				t.Errorf("template output = %q, want %q", templateOut.String(), testCase.want)
			}

			for _, invalid := range []string{"{{", "{{.missing}}"} {
				if err := formatter.RenderSpec(&bytes.Buffer{}, invalid, testCase.records); !errors.Is(
					err,
					format.ErrInvalidTemplate,
				) {
					t.Errorf("invalid format %q error = %v", invalid, err)
				}
			}
			if err := renderStructured(failingWriter{}, "test", "json", testCase.columns, testCase.records); err == nil {
				t.Error("write failure returned no error")
			}
		})
	}
}

func TestStructuredOutputEncodingAndTemplateErrors(t *testing.T) {
	if err := renderStructured(&bytes.Buffer{}, "test", "json", nil, make(chan int)); !errors.Is(
		err,
		format.ErrUnsupportedValue,
	) {
		t.Fatalf("encoding error = %v, want ErrUnsupportedValue", err)
	}
	if err := renderStructured(&bytes.Buffer{}, "test", "{{", nil, []idOutput{{ID: "one"}}); !errors.Is(
		err,
		format.ErrInvalidTemplate,
	) {
		t.Fatalf("malformed template error = %v", err)
	}
	if err := renderStructured(&bytes.Buffer{}, "test", "{{.missing}}", nil, []idOutput{{ID: "one"}}); !errors.Is(
		err,
		format.ErrInvalidTemplate,
	) {
		t.Fatalf("unknown field error = %v", err)
	}
}
