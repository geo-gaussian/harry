package jail

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderStartScript(t *testing.T) {
	script, err := RenderStartScript([]string{"/bin/sh", "-c", "exit 3"})
	if err != nil {
		t.Fatalf("RenderStartScript error: %v", err)
	}
	if !strings.HasPrefix(string(script), "#!") {
		t.Errorf("script does not start with a shebang:\n%s", script)
	}
	for _, want := range []string{
		"exec </dev/null >/dev/null 2>&1\n",
		`rm -f /.harry-potter-exit`,
		"/usr/sbin/daemon -f /bin/sh -c ",
		"'/bin/sh'",
		"'-c'",
		"'exit 3'",
		"status=$?",
		`echo "$status" > /.harry-potter-exit`,
		`exit "$status"`,
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("script does not contain %q:\n%s", want, script)
		}
	}
	if strings.Index(string(script), `rm -f /.harry-potter-exit`) > strings.Index(string(script), "daemon -f") {
		t.Errorf("script clears the exit file after starting the workload:\n%s", script)
	}
}

func TestRenderAttachedScript(t *testing.T) {
	script := string(RenderAttachedScript())
	if !strings.HasPrefix(script, "#!") {
		t.Errorf("script does not start with a shebang:\n%s", script)
	}
	for _, want := range []string{
		`rm -f /.harry-potter-exit`,
		"/usr/sbin/daemon -f /bin/sh -c ",
		"sleep 3600",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script does not contain %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, `> /.harry-potter-exit`) {
		t.Errorf("attached script writes the workload exit file:\n%s", script)
	}
	if strings.Index(script, `rm -f /.harry-potter-exit`) > strings.Index(script, "daemon -f") {
		t.Errorf("attached script clears the exit file after starting the workload:\n%s", script)
	}
}

func TestRenderStartScriptDefaultsToShell(t *testing.T) {
	script, err := RenderStartScript(nil)
	if err != nil {
		t.Fatalf("RenderStartScript error: %v", err)
	}
	if !strings.Contains(string(script), "/bin/sh") || !strings.Contains(string(script), "daemon -f") {
		t.Errorf("script = %q, want /bin/sh through daemon", script)
	}
}

func TestRenderStartScriptRejectsControlCharacters(t *testing.T) {
	_, err := RenderStartScript([]string{"/bin/sh", "-c", "exit\n3"})
	if !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("RenderStartScript error = %v, want ErrInvalidParams", err)
	}
}
