package jail

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateCommandSpec(t *testing.T) {
	cases := []struct {
		name string
		spec *CommandSpec
		ok   bool
	}{
		{name: "nil", spec: nil, ok: true},
		{name: "exec", spec: &CommandSpec{Form: CommandExec, Args: []string{"/bin/echo", "hi"}}, ok: true},
		{name: "shell", spec: &CommandSpec{Form: CommandShell, Command: "echo hi"}, ok: true},
		{name: "exec empty args", spec: &CommandSpec{Form: CommandExec}},
		{name: "exec blank first", spec: &CommandSpec{Form: CommandExec, Args: []string{" "}}},
		{name: "exec control", spec: &CommandSpec{Form: CommandExec, Args: []string{"/bin/sh", "a\nb"}}},
		{name: "exec with command", spec: &CommandSpec{Form: CommandExec, Args: []string{"echo"}, Command: "echo"}},
		{name: "shell empty", spec: &CommandSpec{Form: CommandShell}},
		{name: "shell blank", spec: &CommandSpec{Form: CommandShell, Command: "  "}},
		{name: "shell control", spec: &CommandSpec{Form: CommandShell, Command: "echo\nhi"}},
		{name: "shell with args", spec: &CommandSpec{Form: CommandShell, Command: "echo", Args: []string{"echo"}}},
		{name: "unknown form", spec: &CommandSpec{Form: "other"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateCommandSpec("cmd", testCase.spec)
			if testCase.ok && err != nil {
				t.Fatalf("ValidateCommandSpec error: %v", err)
			}
			if !testCase.ok && err == nil {
				t.Fatal("ValidateCommandSpec returned no error")
			}
		})
	}
}

func TestImageConfigValidate(t *testing.T) {
	uid, gid := 1000, 1001
	valid := ImageConfig{
		Env:        map[string]string{"HOME": "/root"},
		Expose:     []string{"80/tcp", "53/udp"},
		WorkDir:    "/app",
		User:       "app:app",
		UserID:     &uid,
		GroupID:    &gid,
		Shell:      []string{"/bin/sh", "-c"},
		Entrypoint: &CommandSpec{Form: CommandExec, Args: []string{"/app/server"}},
		Cmd:        &CommandSpec{Form: CommandShell, Command: "serve"},
		Labels:     map[string]string{"org.example.role": "web"},
		Maintainer: "Jane Doe <jane@example.com>",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid ImageConfig error: %v", err)
	}
	if err := (ImageConfig{}).Validate(); err != nil {
		t.Fatalf("empty ImageConfig error: %v", err)
	}
	negative, tooLarge := -1, int(uint64(1)<<32)
	badUID, badGID := 1, 1
	cases := []struct {
		name   string
		mutate func(*ImageConfig)
	}{
		{name: "invalid env key", mutate: func(c *ImageConfig) { c.Env = map[string]string{"1BAD": "x"} }},
		{name: "env control", mutate: func(c *ImageConfig) { c.Env = map[string]string{"A": "bad\nvalue"} }},
		{name: "expose missing protocol", mutate: func(c *ImageConfig) { c.Expose = []string{"80"} }},
		{name: "expose bad protocol", mutate: func(c *ImageConfig) { c.Expose = []string{"80/icmp"} }},
		{name: "expose bad port", mutate: func(c *ImageConfig) { c.Expose = []string{"abc/tcp"} }},
		{name: "expose port out of range", mutate: func(c *ImageConfig) { c.Expose = []string{"0/tcp"} }},
		{name: "expose non-canonical port", mutate: func(c *ImageConfig) { c.Expose = []string{"080/tcp"} }},
		{name: "workdir relative", mutate: func(c *ImageConfig) { c.WorkDir = "app" }},
		{name: "workdir unclean", mutate: func(c *ImageConfig) { c.WorkDir = "/app/../x" }},
		{name: "workdir control", mutate: func(c *ImageConfig) { c.WorkDir = "/app\nx" }},
		{name: "invalid user", mutate: func(c *ImageConfig) { c.User = "bad/name" }},
		{name: "user id without group", mutate: func(c *ImageConfig) { c.GroupID = nil }},
		{name: "negative user id", mutate: func(c *ImageConfig) { c.UserID = &negative }},
		{name: "large user id", mutate: func(c *ImageConfig) { c.UserID = &tooLarge }},
		{name: "negative group id", mutate: func(c *ImageConfig) { c.GroupID = &negative }},
		{name: "shell empty", mutate: func(c *ImageConfig) { c.Shell = []string{""} }},
		{name: "shell control", mutate: func(c *ImageConfig) { c.Shell = []string{"/bin/sh", "-c\n"} }},
		{name: "bad entrypoint", mutate: func(c *ImageConfig) { c.Entrypoint = &CommandSpec{Form: CommandShell} }},
		{name: "bad cmd", mutate: func(c *ImageConfig) { c.Cmd = &CommandSpec{Form: CommandExec} }},
		{name: "bad label key", mutate: func(c *ImageConfig) { c.Labels = map[string]string{"-bad": "x"} }},
		{name: "label control", mutate: func(c *ImageConfig) { c.Labels = map[string]string{"ok": "bad\tvalue"} }},
		{name: "maintainer control", mutate: func(c *ImageConfig) { c.Maintainer = "Jane\nDoe" }},
	}
	_ = badUID
	_ = badGID
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			config := valid.Clone()
			testCase.mutate(&config)
			if err := config.Validate(); !errors.Is(err, ErrInvalidImageConfig) {
				t.Fatalf("Validate error = %v, want ErrInvalidImageConfig", err)
			}
		})
	}
}

func TestImageConfigCloneAndDefaults(t *testing.T) {
	uid, gid := 1000, 1001
	original := ImageConfig{
		Env:        map[string]string{"A": "1"},
		Labels:     map[string]string{"role": "web"},
		Expose:     []string{"80/tcp"},
		Shell:      []string{"/bin/sh", "-c"},
		Entrypoint: &CommandSpec{Form: CommandExec, Args: []string{"/init"}},
		Cmd:        &CommandSpec{Form: CommandShell, Command: "run"},
		WorkDir:    "/app",
		User:       "app",
		UserID:     &uid,
		GroupID:    &gid,
		Healthcheck: &Healthcheck{
			Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s",
		},
		Volumes: []string{"/data", "/var/lib/app"},
	}
	cloned := original.Clone()
	cloned.Env["A"] = "changed"
	cloned.Labels["role"] = "other"
	cloned.Expose[0] = "81/tcp"
	cloned.Shell[0] = "/bin/bash"
	cloned.Entrypoint.Args[0] = "/other"
	cloned.Cmd.Command = "other"
	*cloned.UserID = 2000
	*cloned.GroupID = 2001
	cloned.Healthcheck.Command = "other-check"
	cloned.Healthcheck.Args = []string{"extra"}
	cloned.Volumes[0] = "/other"
	if original.Env["A"] != "1" || original.Labels["role"] != "web" ||
		original.Expose[0] != "80/tcp" || original.Shell[0] != "/bin/sh" ||
		original.Entrypoint.Args[0] != "/init" || original.Cmd.Command != "run" ||
		*original.UserID != 1000 || *original.GroupID != 1001 ||
		original.Healthcheck.Command != "check" || len(original.Healthcheck.Args) != 0 ||
		original.Volumes[0] != "/data" {
		t.Errorf("Clone shared mutable metadata: %+v", original)
	}
	empty := ImageConfig{}
	if clonedEmpty := empty.Clone(); clonedEmpty.Env != nil || clonedEmpty.Labels != nil ||
		clonedEmpty.Entrypoint != nil || clonedEmpty.Cmd != nil ||
		clonedEmpty.UserID != nil || clonedEmpty.GroupID != nil ||
		clonedEmpty.Healthcheck != nil || clonedEmpty.Volumes != nil {
		t.Errorf("empty Clone = %+v", clonedEmpty)
	}

	legacy := Image{Labels: map[string]string{"legacy": "yes"}}
	legacy.ApplyDefaults()
	if legacy.Kind != ImagePulled || legacy.Config.Labels["legacy"] != "yes" {
		t.Errorf("legacy defaults = %+v", legacy)
	}
	legacy.Labels["legacy"] = "changed"
	if legacy.Config.Labels["legacy"] != "yes" {
		t.Error("legacy label defaults shared the map")
	}
	built := Image{Kind: ImageBuilt, Labels: map[string]string{"legacy": "x"},
		Config: ImageConfig{Labels: map[string]string{"canonical": "y"}}}
	built.ApplyDefaults()
	if built.Kind != ImageBuilt || built.Config.Labels["canonical"] != "y" ||
		built.Config.Labels["legacy"] != "" {
		t.Errorf("built defaults = %+v", built)
	}
}

func TestImageExtensionJSONRoundtrip(t *testing.T) {
	uid, gid := 1000, 1001
	image := Image{
		Identity:  "demo:latest@sha256:" + strings.Repeat("a", 64),
		Kind:      ImageBuilt,
		BaseImage: "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Layers:    []string{"sha256:" + strings.Repeat("c", 64)},
		Config: ImageConfig{
			Env:        map[string]string{"APP": "demo"},
			Expose:     []string{"8080/tcp"},
			WorkDir:    "/app",
			User:       "app:app",
			UserID:     &uid,
			GroupID:    &gid,
			Shell:      []string{"/bin/sh", "-c"},
			Entrypoint: &CommandSpec{Form: CommandExec, Args: []string{"/app/server"}},
			Cmd:        &CommandSpec{Form: CommandExec, Args: []string{"--serve"}},
			Labels:     map[string]string{"org.example.role": "web"},
			Maintainer: "Jane Doe",
		},
	}
	data, err := json.Marshal(image)
	if err != nil {
		t.Fatalf("Marshal error: %v", err)
	}
	var decoded Image
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}
	if decoded.Kind != ImageBuilt || decoded.BaseImage != image.BaseImage ||
		len(decoded.Layers) != 1 || decoded.Config.UserID == nil || *decoded.Config.UserID != uid ||
		decoded.Config.Entrypoint == nil || decoded.Config.Entrypoint.Args[0] != "/app/server" ||
		decoded.Config.Labels["org.example.role"] != "web" {
		t.Errorf("decoded image = %+v", decoded)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("raw Unmarshal error: %v", err)
	}
	for _, field := range []string{"kind", "base_image", "layers", "config"} {
		if _, ok := raw[field]; !ok {
			t.Errorf("JSON missing top-level %q field: %s", field, data)
		}
	}
	legacyData := []byte(`{"identity":"freebsd:14.5-RELEASE@sha256:0000","labels":{"old":"yes"}}`)
	var legacy Image
	if err := json.Unmarshal(legacyData, &legacy); err != nil {
		t.Fatalf("legacy Unmarshal error: %v", err)
	}
	legacy.ApplyDefaults()
	if legacy.Kind != ImagePulled || legacy.Config.Labels["old"] != "yes" {
		t.Errorf("legacy decoded image = %+v", legacy)
	}
}

func TestNormalizeSignal(t *testing.T) {
	valid := map[string]string{
		"TERM": "SIGTERM", "sigterm": "SIGTERM", "SIGINT": "SIGINT",
		"KILL": "SIGKILL", "info": "SIGINFO", "15": "15", "32": "32",
	}
	for input, want := range valid {
		got, err := NormalizeSignal(input)
		if err != nil || got != want {
			t.Errorf("NormalizeSignal(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", " TERM", "SIG", "SIGBOGUS", "0", "33", "015", "1a", "-9", "TERM\n"} {
		if _, err := NormalizeSignal(input); !errors.Is(err, ErrInvalidSignal) {
			t.Errorf("NormalizeSignal(%q) error = %v, want ErrInvalidSignal", input, err)
		}
	}
}

func TestValidateHealthcheck(t *testing.T) {
	if err := ValidateHealthcheck(nil); err != nil {
		t.Fatalf("nil healthcheck error: %v", err)
	}
	valid := map[string]*Healthcheck{
		"shell": {Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s", StartPeriod: "0s"},
		"exec":  {Form: CommandExec, Args: []string{"/check", "--quiet"}, Interval: "1m", Timeout: "1s"},
	}
	for name, healthcheck := range valid {
		if err := ValidateHealthcheck(healthcheck); err != nil {
			t.Errorf("%s healthcheck error: %v", name, err)
		}
	}
	cases := []struct {
		name string
		hc   Healthcheck
	}{
		{name: "invalid command", hc: Healthcheck{Form: "other"}},
		{name: "empty interval", hc: Healthcheck{Form: CommandShell, Command: "check", Timeout: "5s"}},
		{name: "bad interval", hc: Healthcheck{Form: CommandShell, Command: "check", Interval: "soon", Timeout: "5s"}},
		{name: "zero interval", hc: Healthcheck{Form: CommandShell, Command: "check", Interval: "0s", Timeout: "5s"}},
		{name: "negative interval", hc: Healthcheck{Form: CommandShell, Command: "check", Interval: "-1s", Timeout: "5s"}},
		{name: "zero timeout", hc: Healthcheck{Form: CommandShell, Command: "check", Interval: "30s", Timeout: "0s"}},
		{name: "bad timeout", hc: Healthcheck{Form: CommandShell, Command: "check", Interval: "30s", Timeout: "bad"}},
		{
			name: "bad start period",
			hc:   Healthcheck{Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s", StartPeriod: "bad"},
		},
		{
			name: "negative start period",
			hc:   Healthcheck{Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s", StartPeriod: "-1s"},
		},
		{
			name: "negative retries",
			hc:   Healthcheck{Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s", Retries: -1},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := ValidateHealthcheck(&testCase.hc); !errors.Is(err, ErrInvalidHealthcheck) {
				t.Fatalf("ValidateHealthcheck error = %v, want ErrInvalidHealthcheck", err)
			}
		})
	}
}

func TestImageConfigClearedHealthcheckRoundtrip(t *testing.T) {
	config := ImageConfig{
		StopSignal:         "SIGQUIT",
		HealthcheckCleared: true,
		Volumes:            []string{"/data", "/var/lib/app"},
	}
	cloned := config.Clone()
	if !cloned.HealthcheckCleared || cloned.Healthcheck != nil ||
		len(cloned.Volumes) != 2 || cloned.StopSignal != "SIGQUIT" {
		t.Fatalf("cleared Clone = %+v", cloned)
	}
	if err := cloned.Validate(); err != nil {
		t.Fatalf("cleared Validate error: %v", err)
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("cleared Marshal error: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("cleared raw Unmarshal error: %v", err)
	}
	if _, present := raw["healthcheck"]; present {
		t.Errorf("cleared config serialized healthcheck: %s", data)
	}
	if string(raw["healthcheck_cleared"]) != "true" || string(raw["stop_signal"]) != `"SIGQUIT"` {
		t.Errorf("cleared config metadata = %s", data)
	}
	var decoded ImageConfig
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("cleared Unmarshal error: %v", err)
	}
	if !decoded.HealthcheckCleared || decoded.Healthcheck != nil ||
		strings.Join(decoded.Volumes, ",") != "/data,/var/lib/app" || decoded.StopSignal != "SIGQUIT" {
		t.Errorf("decoded cleared config = %+v", decoded)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("decoded cleared Validate error: %v", err)
	}
}

func TestImageConfigPhase3Validation(t *testing.T) {
	valid := ImageConfig{
		StopSignal: "SIGTERM",
		Healthcheck: &Healthcheck{
			Form: CommandShell, Command: "check", Interval: "30s", Timeout: "5s",
		},
		Volumes: []string{"/data", "/var/lib/app"},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid Phase 3 config error: %v", err)
	}
	if err := (ImageConfig{HealthcheckCleared: true}).Validate(); err != nil {
		t.Fatalf("cleared healthcheck config error: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*ImageConfig)
	}{
		{name: "noncanonical signal", mutate: func(c *ImageConfig) { c.StopSignal = "TERM" }},
		{name: "unknown signal", mutate: func(c *ImageConfig) { c.StopSignal = "SIGBOGUS" }},
		{name: "active and cleared", mutate: func(c *ImageConfig) { c.HealthcheckCleared = true }},
		{name: "invalid healthcheck", mutate: func(c *ImageConfig) { c.Healthcheck.Interval = "0s" }},
		{name: "empty volume", mutate: func(c *ImageConfig) { c.Volumes = []string{""} }},
		{name: "relative volume", mutate: func(c *ImageConfig) { c.Volumes = []string{"data"} }},
		{name: "root volume", mutate: func(c *ImageConfig) { c.Volumes = []string{"/"} }},
		{name: "unclean volume", mutate: func(c *ImageConfig) { c.Volumes = []string{"/data/../x"} }},
		{name: "control volume", mutate: func(c *ImageConfig) { c.Volumes = []string{"/data\nx"} }},
		{name: "duplicate volume", mutate: func(c *ImageConfig) { c.Volumes = []string{"/data", "/data"} }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			config := valid.Clone()
			testCase.mutate(&config)
			err := config.Validate()
			if !errors.Is(err, ErrInvalidImageConfig) {
				t.Fatalf("Validate error = %v, want ErrInvalidImageConfig", err)
			}
			if testCase.name == "invalid healthcheck" && !errors.Is(err, ErrInvalidHealthcheck) {
				t.Fatalf("Validate error = %v, want ErrInvalidHealthcheck", err)
			}
		})
	}
}
