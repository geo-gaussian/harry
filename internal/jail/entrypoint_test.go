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
	want := "#!/bin/sh\n" +
		"exec </dev/null >/dev/null 2>&1\n" +
		"'/bin/sh' '-c' 'exit 3'\n" +
		"status=$?\n" +
		"echo \"$status\" > /.harry-potter-exit\n" +
		"exit \"$status\"\n"
	if string(script) != want {
		t.Errorf("script =\n%s\nwant:\n%s", script, want)
	}
}

func TestRenderStartScriptDefaultsToShell(t *testing.T) {
	script, err := RenderStartScript(nil)
	if err != nil {
		t.Fatalf("RenderStartScript error: %v", err)
	}
	if !strings.Contains(string(script), "'/bin/sh'\n") {
		t.Errorf("script = %q, want /bin/sh", script)
	}
}

func TestRenderStartScriptRejectsControlCharacters(t *testing.T) {
	_, err := RenderStartScript([]string{"/bin/sh", "-c", "exit\n3"})
	if !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("RenderStartScript error = %v, want ErrInvalidParams", err)
	}
}
