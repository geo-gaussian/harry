package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestResolveStartRuntimeBranches(t *testing.T) {
	record := jail.Jail{Name: "demo", RuntimeMode: jail.RuntimeEntryPoint}
	runtime, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile)
	if err != nil || strings.Join(runtime.command, " ") != "/bin/sh" ||
		!strings.Contains(string(runtime.startScript), "/bin/sh") {
		t.Fatalf("default start runtime = %+v, %v", runtime, err)
	}
	record.Command = []string{"/bin/sh", "bad\narg"}
	if _, err := resolveStartRuntime(record, t.TempDir(), true, os.ReadFile); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("attach invalid command error = %v, want ErrInvalidOptions", err)
	}
	if _, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("detached invalid command error = %v, want ErrInvalidOptions", err)
	}
	record.Command = nil
	record.RuntimeMode = jail.RuntimeRunControl
	if runtime, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile); err != nil ||
		len(runtime.command) != 0 {
		t.Fatalf("run-control runtime = %+v, %v", runtime, err)
	}
	record.Command = []string{"/bin/sh"}
	if _, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("run-control command error = %v, want ErrInvalidOptions", err)
	}
	record.RuntimeMode = "other"
	if _, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("unknown runtime error = %v, want ErrInvalidOptions", err)
	}
}

func TestResolveRecordLaunchBranches(t *testing.T) {
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc")
	if err := os.MkdirAll(etc, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "passwd"),
		[]byte("alice:x:1000:1000::/home/alice:/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	record := jail.Jail{Name: "demo", User: "alice", Env: map[string]string{"A": "1"}}
	if _, err := resolveRecordLaunch(record, dir, os.ReadFile); err == nil || !strings.Contains(err.Error(), "group") {
		t.Fatalf("missing group error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(etc, "group"), []byte("staff:x:1001:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	record.User = "missing"
	if _, err := resolveRecordLaunch(record, dir, os.ReadFile); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("unknown user error = %v, want ErrInvalidOptions", err)
	}
	record.User = "alice"
	launch, err := resolveRecordLaunch(record, dir, os.ReadFile)
	if err != nil || launch.UserID == nil || launch.GroupID == nil ||
		*launch.UserID != 1000 || *launch.GroupID != 1000 || launch.Env["A"] != "1" {
		t.Fatalf("launch = %+v, %v", launch, err)
	}
	readErr := errors.New("read")
	if _, err := resolveRecordLaunch(record, dir, func(string) ([]byte, error) { return nil, readErr }); !errors.Is(
		err,
		readErr,
	) {
		t.Fatalf("read error = %v, want read", err)
	}
}

func TestCloneEnvBranches(t *testing.T) {
	if cloneEnv(nil) != nil || cloneEnv(map[string]string{}) != nil {
		t.Error("cloneEnv empty returned non-nil")
	}
	input := map[string]string{"A": "1"}
	out := cloneEnv(input)
	out["A"] = "2"
	if input["A"] != "1" {
		t.Error("cloneEnv shared input map")
	}
}

func TestResolveStartRuntimeAttachAndLaunchError(t *testing.T) {
	record := jail.Jail{Name: "demo", RuntimeMode: jail.RuntimeEntryPoint, Command: []string{"/bin/sh"}}
	runtime, err := resolveStartRuntime(record, t.TempDir(), true, os.ReadFile)
	if err != nil || !strings.Contains(string(runtime.startScript), "sleep 3600") {
		t.Fatalf("valid attach runtime = %+v, %v", runtime, err)
	}
	record.User = "alice"
	if _, err := resolveStartRuntime(record, t.TempDir(), false, os.ReadFile); err == nil {
		t.Fatal("missing passwd did not fail launch resolution")
	}
}
