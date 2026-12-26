package jailfile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func parseRuntimeDirective(t *testing.T, line string, mode Mode) Instruction {
	t.Helper()
	instructions := mustParse(t, "FROM freebsd:14.5-RELEASE\n"+line+"\n", mode)
	if len(instructions) != 2 {
		t.Fatalf("instructions = %+v", instructions)
	}
	return instructions[1]
}

func TestParseVolumeDirectives(t *testing.T) {
	for _, mode := range []Mode{ModeDocker, ModeBSD} {
		for _, testCase := range []struct {
			line string
			want []string
		}{
			{"VOLUME /data", []string{"/data"}},
			{"VOLUME /data /var/lib/app /data", []string{"/data", "/var/lib/app"}},
			{`VOLUME ["/data", "/var/lib/app"]`, []string{"/data", "/var/lib/app"}},
			{"VOLUME /data/./logs/", []string{"/data/logs"}},
			{`VOLUME ["/quoted path"]`, []string{"/quoted path"}},
		} {
			instruction := parseRuntimeDirective(t, testCase.line, mode)
			if !reflect.DeepEqual(instruction.Args, testCase.want) || instruction.Skipped ||
				instruction.SkipPhase != 0 || !strings.Contains(instruction.String(), "VOLUME") {
				t.Errorf("%s %q = %+v", mode, testCase.line, instruction)
			}
		}
	}
}

func TestParseStopSignalDirectives(t *testing.T) {
	for _, mode := range []Mode{ModeDocker, ModeBSD} {
		for input, want := range map[string]string{
			"STOPSIGNAL SIGTERM": "SIGTERM",
			"STOPSIGNAL term":    "SIGTERM",
			"STOPSIGNAL sigquit": "SIGQUIT",
			"STOPSIGNAL 15":      "15",
		} {
			instruction := parseRuntimeDirective(t, input, mode)
			if !reflect.DeepEqual(instruction.Args, []string{want}) || instruction.Skipped ||
				instruction.String() != "STOPSIGNAL "+want {
				t.Errorf("%s %q = %+v", mode, input, instruction)
			}
		}
	}
}

func TestParseHealthcheckDirectives(t *testing.T) {
	for _, mode := range []Mode{ModeDocker, ModeBSD} {
		shell := parseRuntimeDirective(t, "HEALTHCHECK CMD /usr/local/bin/check --quiet", mode)
		if shell.Healthcheck == nil || shell.HealthcheckCleared || shell.Healthcheck.Form != jail.CommandShell ||
			shell.Healthcheck.Command != "/usr/local/bin/check --quiet" ||
			shell.Healthcheck.Interval != "30s" || shell.Healthcheck.Timeout != "30s" ||
			shell.Healthcheck.StartPeriod != "0s" || shell.Healthcheck.Retries != 3 ||
			shell.Form != CommandShell || shell.Command != "/usr/local/bin/check --quiet" ||
			!strings.Contains(shell.String(), "--retries=3 CMD /usr/local/bin/check --quiet") {
			t.Errorf("%s shell healthcheck = %+v", mode, shell)
		}
		exec := parseRuntimeDirective(t,
			"HEALTHCHECK --interval=1m --timeout 5s --start-period 2s --retries 0 CMD [\"/bin/check\", \"--quiet\"]", mode)
		if exec.Healthcheck == nil || exec.Healthcheck.Form != jail.CommandExec ||
			!reflect.DeepEqual(exec.Healthcheck.Args, []string{"/bin/check", "--quiet"}) ||
			exec.Healthcheck.Interval != "1m0s" || exec.Healthcheck.Timeout != "5s" ||
			exec.Healthcheck.StartPeriod != "2s" || exec.Healthcheck.Retries != 0 ||
			exec.Form != CommandExec || !strings.Contains(exec.String(), "CMD /bin/check --quiet") {
			t.Errorf("%s exec healthcheck = %+v", mode, exec)
		}
		start := parseRuntimeDirective(t, "HEALTHCHECK --start-period=0 --retries=03 CMD check", mode)
		if start.Healthcheck == nil || start.Healthcheck.StartPeriod != "0s" || start.Healthcheck.Retries != 3 {
			t.Errorf("%s start-period healthcheck = %+v", mode, start)
		}
		none := parseRuntimeDirective(t, "HEALTHCHECK NONE", mode)
		if !none.HealthcheckCleared || none.Healthcheck != nil || none.Skipped || none.String() != "HEALTHCHECK NONE" {
			t.Errorf("%s NONE healthcheck = %+v", mode, none)
		}
	}
}

func TestParseRuntimeDirectiveErrors(t *testing.T) {
	cases := []struct {
		line  string
		parts []string
	}{
		{"VOLUME /data $HOME", []string{"VOLUME", "substitution"}},
		{"VOLUME [", []string{"VOLUME", "malformed JSON"}},
		{"VOLUME \"unterminated", []string{"VOLUME", "unterminated quote"}},
		{"VOLUME []", []string{"VOLUME", "at least one"}},
		{`VOLUME [""]`, []string{"VOLUME", "empty"}},
		{`VOLUME ["/data\u0001"]`, []string{"VOLUME", "control characters"}},
		{"VOLUME relative/path", []string{"VOLUME", "absolute"}},
		{"VOLUME /data/../secret", []string{"VOLUME", "traversal"}},
		{"VOLUME /", []string{"VOLUME", "image root"}},
		{"STOPSIGNAL SIGTERM TERM", []string{"STOPSIGNAL", "exactly one signal"}},
		{"STOPSIGNAL $SIG", []string{"STOPSIGNAL", "substitution"}},
		{"STOPSIGNAL \"unterminated", []string{"STOPSIGNAL", "unterminated quote"}},
		{"STOPSIGNAL SIGBOGUS", []string{"STOPSIGNAL", "unknown signal"}},
		{"STOPSIGNAL 015", []string{"STOPSIGNAL", "not canonical"}},
		{"STOPSIGNAL -1", []string{"STOPSIGNAL", "unknown signal"}},
		{"HEALTHCHECK --unknown=1 CMD check", []string{"HEALTHCHECK", "unknown option"}},
		{"HEALTHCHECK --interval=30s --interval=30s CMD check", []string{"HEALTHCHECK", "duplicate option"}},
		{"HEALTHCHECK --interval=\"30s CMD check", []string{"HEALTHCHECK", "unterminated quote"}},
		{"HEALTHCHECK --interval \"30s CMD check", []string{"HEALTHCHECK", "unterminated quote"}},
		{"HEALTHCHECK --interval", []string{"HEALTHCHECK", "--interval requires a value"}},
		{"HEALTHCHECK --interval CMD check", []string{"HEALTHCHECK", "--interval requires a value"}},
		{"HEALTHCHECK --interval --timeout=5s CMD check", []string{"HEALTHCHECK", "--interval requires a value"}},
		{"HEALTHCHECK --interval 30s", []string{"HEALTHCHECK", "requires CMD or NONE"}},
		{"HEALTHCHECK \"unterminated", []string{"HEALTHCHECK", "unterminated quote"}},
		{"HEALTHCHECK FOO bar", []string{"HEALTHCHECK", "requires CMD or NONE"}},
		{"HEALTHCHECK CMD", []string{"HEALTHCHECK", "CMD requires a command"}},
		{"HEALTHCHECK CMD [", []string{"HEALTHCHECK", "malformed JSON"}},
		{"HEALTHCHECK CMD []", []string{"HEALTHCHECK", "command is empty"}},
		{"HEALTHCHECK CMD [\"\"]", []string{"HEALTHCHECK", "command is empty"}},
		{"HEALTHCHECK CMD [\"check\\u0001\"]", []string{"HEALTHCHECK", "healthcheck"}},
		{"HEALTHCHECK --retries=-1 CMD check", []string{"HEALTHCHECK", "non-negative integer"}},
		{"HEALTHCHECK --retries=999999999999999999999999 CMD check", []string{"HEALTHCHECK", "out of range"}},
		{"HEALTHCHECK --interval=bad CMD check", []string{"HEALTHCHECK", "not a duration"}},
		{"HEALTHCHECK --interval=0s CMD check", []string{"HEALTHCHECK", "must be positive"}},
		{"HEALTHCHECK --timeout=-1s CMD check", []string{"HEALTHCHECK", "must be positive"}},
		{"HEALTHCHECK --start-period=-1s CMD check", []string{"HEALTHCHECK", "cannot be negative"}},
		{"HEALTHCHECK --retries=1 NONE", []string{"HEALTHCHECK", "NONE does not accept options"}},
		{"HEALTHCHECK NONE extra", []string{"HEALTHCHECK", "NONE does not accept arguments"}},
	}
	for _, mode := range []Mode{ModeDocker, ModeBSD} {
		for _, testCase := range cases {
			requireParseError(t, "FROM freebsd:14.5-RELEASE\n"+testCase.line+"\n", mode, 2, testCase.parts...)
		}
	}
}

func TestComposeRuntimeDirectiveInheritance(t *testing.T) {
	base := jail.ImageConfig{
		Volumes:    []string{"/base", "/shared"},
		StopSignal: "SIGTERM",
		Healthcheck: &jail.Healthcheck{Form: jail.CommandShell, Command: "old", Interval: "30s",
			Timeout: "30s", StartPeriod: "0s", Retries: 3},
	}
	instructions := mustParse(t, "FROM freebsd:14.5-RELEASE\n"+
		"HEALTHCHECK --interval=1m --timeout=5s --retries=0 CMD [\"/bin/check\", \"--quiet\"]\n", ModeDocker)
	instructions = append(instructions,
		Instruction{Kind: "VOLUME", Line: 10, Args: []string{"/legacy"}, Skipped: true, SkipPhase: 3},
	)
	instructions = append(instructions, mustParse(t, "FROM freebsd:14.5-RELEASE\n"+
		"VOLUME /data /shared\nVOLUME [\"/var/lib/app\", \"/data\"]\nSTOPSIGNAL term\n", ModeDocker)[1:]...)
	config, err := Compose(base, instructions)
	if err != nil {
		t.Fatalf("Compose error: %v", err)
	}
	if strings.Join(config.Volumes, "|") != "/base|/shared|/data|/var/lib/app" ||
		config.StopSignal != "SIGTERM" || config.Healthcheck == nil ||
		config.Healthcheck.Form != jail.CommandExec || config.Healthcheck.Interval != "1m0s" ||
		config.Healthcheck.Timeout != "5s" || config.Healthcheck.Retries != 0 ||
		config.HealthcheckCleared || len(config.Healthcheck.Args) != 2 {
		t.Errorf("composed runtime metadata = %+v", config)
	}
	if len(base.Volumes) != 2 || base.StopSignal != "SIGTERM" || base.Healthcheck.Command != "old" ||
		base.Healthcheck.Interval != "30s" {
		t.Errorf("Compose mutated base: %+v", base)
	}
	clear, err := Compose(config, mustParse(t, "FROM x:1\nSTOPSIGNAL 15\nHEALTHCHECK NONE\n", ModeDocker))
	if err != nil {
		t.Fatalf("clear Compose error: %v", err)
	}
	if clear.StopSignal != "15" || clear.Healthcheck != nil || !clear.HealthcheckCleared ||
		strings.Join(clear.Volumes, "|") != "/base|/shared|/data|/var/lib/app" {
		t.Errorf("cleared runtime metadata = %+v", clear)
	}
	active, err := Compose(clear, mustParse(t, "FROM x:1\nHEALTHCHECK CMD /bin/true\n", ModeDocker))
	if err != nil || active.Healthcheck == nil || active.HealthcheckCleared ||
		active.Healthcheck.Command != "/bin/true" {
		t.Errorf("reactivated runtime metadata = %+v, %v", active, err)
	}
	inheritedClear, err := Compose(clear, mustParse(t, "FROM x:1\nVOLUME /extra\n", ModeDocker))
	if err != nil || inheritedClear.Healthcheck != nil || !inheritedClear.HealthcheckCleared ||
		strings.Join(inheritedClear.Volumes, "|") != "/base|/shared|/data|/var/lib/app|/extra" ||
		inheritedClear.StopSignal != "15" {
		t.Errorf("inherited cleared runtime metadata = %+v, %v", inheritedClear, err)
	}
}
