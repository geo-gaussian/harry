package jailfile

import "testing"

func TestValidateFromReference(t *testing.T) {
	for _, ref := range []string{"freebsd:14.5-RELEASE", "demo/app:latest", "localhost.local/app:v1"} {
		if err := validateFromRef(ref); err != nil {
			t.Errorf("validateFromRef(%q) error: %v", ref, err)
		}
	}
	for _, ref := range []string{
		"",
		"freebsd",
		":tag",
		"repo:",
		"repo:tag extra",
		"repo:tag:more",
		"bad repo:tag",
		"foo/bar",
	} {
		if err := validateFromRef(ref); err == nil {
			t.Errorf("validateFromRef(%q) returned no error", ref)
		}
	}
}

func TestNormalizeSourcePath(t *testing.T) {
	dockerCases := map[string]string{
		"/absolute/file": "absolute/file",
		"../parent":      "parent",
		"../../two":      "two",
		"..":             ".",
		"/":              ".",
		"./dir/../file":  "file",
		"dir":            "dir",
	}
	for input, want := range dockerCases {
		got, err := normalizeSourcePath(input, ModeDocker)
		if err != nil || got != want {
			t.Errorf("normalizeSourcePath(docker, %q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", "a\x00b"} {
		if _, err := normalizeSourcePath(input, ModeDocker); err == nil {
			t.Errorf("normalizeSourcePath(%q) returned no error", input)
		}
	}
	if _, err := normalizeSourcePath("/absolute", ModeBSD); err == nil {
		t.Error("BSD accepted absolute source")
	}
	if _, err := normalizeSourcePath("a/../b", ModeBSD); err == nil {
		t.Error("BSD accepted parent traversal source")
	}
	if _, err := normalizeSourcePath("..", ModeBSD); err == nil {
		t.Error("BSD accepted parent source")
	}
	if got, err := normalizeSourcePath("dir/file", ModeBSD); err != nil || got != "dir/file" {
		t.Errorf("BSD relative source = %q, %v", got, err)
	}
}

func TestResolveImagePath(t *testing.T) {
	cases := []struct {
		workdir string
		value   string
		mode    Mode
		want    string
		wantErr bool
	}{
		{workdir: "/", value: "/app", mode: ModeDocker, want: "/app"},
		{workdir: "/", value: "app", mode: ModeDocker, want: "/app"},
		{workdir: "/app", value: "sub/../dir", mode: ModeDocker, want: "/app/dir"},
		{workdir: "/app", value: "../../x", mode: ModeDocker, want: "/x"},
		{workdir: "/", value: "/../x", mode: ModeDocker, want: "/x"},
		{workdir: "/", value: "/", mode: ModeDocker, want: "/"},
		{workdir: "/app", value: "../../x", mode: ModeBSD, wantErr: true},
		{workdir: "/", value: "/../x", mode: ModeBSD, wantErr: true},
		{workdir: "/app", value: "sub", mode: ModeBSD, want: "/app/sub"},
		{workdir: "/", value: "", mode: ModeDocker, wantErr: true},
		{workdir: "/", value: "a\x00b", mode: ModeDocker, wantErr: true},
	}
	for _, testCase := range cases {
		got, err := resolveImagePath(testCase.workdir, testCase.value, testCase.mode)
		if testCase.wantErr {
			if err == nil {
				t.Errorf("resolveImagePath(%q, %q, %s) returned no error", testCase.workdir, testCase.value, testCase.mode)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("resolveImagePath(%q, %q, %s) = %q, %v; want %q",
				testCase.workdir, testCase.value, testCase.mode, got, err, testCase.want)
		}
	}
}

func TestValidateUsersKeysAndExpose(t *testing.T) {
	for _, user := range []string{"root", "1000", "root:wheel", "1000:1000", "app_user:app-group"} {
		if err := validateUserSpec(user); err != nil {
			t.Errorf("validateUserSpec(%q) error: %v", user, err)
		}
	}
	for _, user := range []string{
		"",
		":1000",
		"1000:",
		"root:1:2",
		"bad/name",
		"bad name",
		"1abc",
		"99999999999999999999",
		"root:bad/group",
	} {
		if err := validateUserSpec(user); err == nil {
			t.Errorf("validateUserSpec(%q) returned no error", user)
		}
	}
	if err := validateIDOrName("user\x00"); err == nil {
		t.Error("validateIDOrName accepted NUL")
	}
	if err := validateKey("ENV", "GOOD_KEY"); err != nil {
		t.Errorf("validateKey ENV error: %v", err)
	}
	if err := validateKey("ENV", "1BAD"); err == nil {
		t.Error("validateKey accepted invalid ENV key")
	}
	if err := validateKey("LABEL", "org.example/title"); err != nil {
		t.Errorf("validateKey LABEL error: %v", err)
	}
	if err := validateKey("LABEL", "-bad"); err == nil {
		t.Error("validateKey accepted invalid LABEL key")
	}

	exposeCases := map[string]string{
		"80":      "80/tcp",
		"53/udp":  "53/udp",
		"080/TCP": "80/tcp",
	}
	for input, want := range exposeCases {
		got, err := parseExposeEntry(input)
		if err != nil || got != want {
			t.Errorf("parseExposeEntry(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", "0", "65536", "abc", "80/icmp", "80/", "80/tcp/extra"} {
		if _, err := parseExposeEntry(input); err == nil {
			t.Errorf("parseExposeEntry(%q) returned no error", input)
		}
	}
}

func TestContainsBuilderSubstitution(t *testing.T) {
	positive := []string{
		"$VAR",
		"${VAR}",
		"prefix/$VAR/suffix",
		`\\$VAR`,
	}
	for _, input := range positive {
		if !containsBuilderSubstitution(input) {
			t.Errorf("containsBuilderSubstitution(%q) = false", input)
		}
	}
	negative := []string{
		"plain",
		"$",
		"${}",
		"${1BAD}",
		"${UNTERMINATED",
		"$1",
		`\$VAR`,
		"$$",
	}
	for _, input := range negative {
		if containsBuilderSubstitution(input) {
			t.Errorf("containsBuilderSubstitution(%q) = true", input)
		}
	}
}

func TestParseJSONStringArray(t *testing.T) {
	values, err := parseJSONStringArray(`["echo", "hello world"]`)
	if err != nil || len(values) != 2 || values[1] != "hello world" {
		t.Fatalf("parseJSONStringArray = %q, %v", values, err)
	}
	if values, err := parseJSONStringArray("[]"); err != nil || len(values) != 0 {
		t.Errorf("parseJSONStringArray empty = %q, %v", values, err)
	}
	for _, input := range []string{
		"echo hi",
		`["unterminated]`,
		`[null]`,
		`[1]`,
		`["a"] trailing`,
	} {
		if _, err := parseJSONStringArray(input); err == nil {
			t.Errorf("parseJSONStringArray(%q) returned no error", input)
		}
	}
}
