package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

type stubReconciler struct {
	records []jail.Jail
	err     error
}

func (s *stubReconciler) Reconcile(context.Context) ([]jail.Jail, error) {
	return append([]jail.Jail(nil), s.records...), s.err
}

func TestPSListFiltersAndSorts(t *testing.T) {
	records := []jail.Jail{
		{ID: "bbbbbbbbbb", State: jail.StateStopped},
		{ID: "aaaaaaaaaa", State: jail.StateRunning},
		{ID: "cccccccccc", State: jail.StateExited},
		{ID: "dddddddddd", State: jail.StatePartial},
		{ID: "eeeeeeeeee", State: jail.StateError},
		{ID: "ffffffffff", State: jail.StateCreating},
	}
	service := NewPS(&stubReconciler{records: records})

	visible, err := service.List(context.Background(), false)
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(visible) != 2 || visible[0].ID != "aaaaaaaaaa" || visible[1].ID != "cccccccccc" {
		t.Fatalf("visible = %+v", visible)
	}

	all, err := service.List(context.Background(), true)
	if err != nil {
		t.Fatalf("List all error: %v", err)
	}
	if len(all) != len(records) {
		t.Fatalf("all = %+v", all)
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].ID > all[i].ID {
			t.Fatalf("all is not sorted: %+v", all)
		}
	}
}

func TestPSListReportsReconcileFailure(t *testing.T) {
	boom := errors.New("boom")
	service := NewPS(&stubReconciler{err: boom})

	if _, err := service.List(context.Background(), true); !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want boom", err)
	}
}

func TestRenderTable(t *testing.T) {
	exitCode := 7
	records := []jail.Jail{
		{
			ID:      "bbbbbbbbbb",
			Name:    "web",
			Image:   jail.ImageRef{Repository: "freebsd", Tag: "14.5-RELEASE"},
			Address: "10.0.0.3",
			State:   jail.StateRunning,
			Ports: []jail.PortBinding{
				{HostPort: "8080", JailPort: "80", Protocol: "tcp"},
				{HostIP: "127.0.0.1", HostPort: "8443", JailPort: "443", Protocol: "tcp"},
			},
		},
		{
			ID:    "aaaaaaaaaa",
			Name:  "db",
			Image: jail.ImageRef{Repository: "freebsd"},
			State: jail.StateStopped,
			Ports: []jail.PortBinding{{HostIP: "0.0.0.0", HostPort: "5432", JailPort: "5432"}},
		},
		{
			ID:       "cccccccccc",
			Name:     "cache",
			Image:    jail.ImageRef{Tag: "latest"},
			State:    jail.StateExited,
			ExitCode: &exitCode,
		},
	}

	var out bytes.Buffer
	if err := Render(&out, records); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	text := out.String()
	if !strings.HasPrefix(text, "ID") || !strings.Contains(text, "NAME") || !strings.Contains(text, "PORTS") {
		t.Fatalf("missing header:\n%s", text)
	}
	for _, want := range []string{
		"aaaaaaaaaa", "db", "freebsd", "-", "5432->5432/tcp", "stopped",
		"bbbbbbbbbb", "web", "freebsd:14.5-RELEASE", "10.0.0.3", "8080->80/tcp,127.0.0.1:8443->443/tcp", "running",
		"cccccccccc", "cache", "latest", "exited (7)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "aaaaaaaaaa") > strings.Index(text, "bbbbbbbbbb") {
		t.Errorf("records are not sorted:\n%s", text)
	}
}

func TestRenderEmptyTable(t *testing.T) {
	var out bytes.Buffer
	if err := Render(&out, nil); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	if out.String() != "ID  NAME  IMAGE  IP  PORTS  STATUS\n" {
		t.Errorf("output = %q", out.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestRenderReportsWriterFailure(t *testing.T) {
	if err := Render(failingWriter{}, []jail.Jail{{ID: "a1b2c3d4e5"}}); err == nil {
		t.Fatal("Render returned no error")
	}
}
