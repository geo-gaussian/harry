package jailfile

import (
	"errors"
	"strings"
	"testing"
)

func mustParse(t *testing.T, source string, mode Mode) []Instruction {
	t.Helper()
	instructions, err := Parse([]byte(source), mode)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	return instructions
}

func requireParseError(t *testing.T, source string, mode Mode, line int, parts ...string) {
	t.Helper()
	_, err := Parse([]byte(source), mode)
	if err == nil {
		t.Fatalf("Parse(%q) returned no error", source)
	}
	var parseErr *Error
	if !errors.As(err, &parseErr) {
		t.Fatalf("Parse error = %T %v, want *jailfile.Error", err, err)
	}
	if line > 0 && parseErr.Line != line {
		t.Errorf("error line = %d, want %d: %v", parseErr.Line, line, err)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err.Error(), part)
		}
	}
}

func TestParseAllSupportedInstructions(t *testing.T) {
	source := "# comment\n" +
		"FROM freebsd:14.5-RELEASE\n" +
		"ENV A=1 B=\"two words\"\n" +
		"ENV LEGACY legacy value\n" +
		"RUN echo hi $HOME\n" +
		"RUN [\"echo\", \"hi\"]\n" +
		"COPY --chown=root:wheel --chmod=644 --exclude=*.tmp --exclude=build/ src/a \"dest dir\" /app/\n" +
		"ADD --chmod=u+x archive.tar.gz /data/\n" +
		"EXPOSE 80 53/UDP\n" +
		"WORKDIR /app\n" +
		"WORKDIR sub\n" +
		"USER 1000:1000\n" +
		"SHELL [\"/bin/sh\", \"-c\"]\n" +
		"LABEL \"com.example.name\"=\"demo\" org.opencontainers.image.title=Demo\n" +
		"MAINTAINER Jane Doe <jane@example.com>\n" +
		"ENTRYPOINT [\"/init\"]\n" +
		"CMD echo hi\n" +
		"VOLUME /data\n" +
		"STOPSIGNAL SIGTERM\n" +
		"HEALTHCHECK NONE\n"

	instructions := mustParse(t, source, ModeDocker)
	if len(instructions) != 19 {
		t.Fatalf("instructions = %d, want 19", len(instructions))
	}
	if instructions[0].Kind != "FROM" || instructions[0].Line != 2 ||
		instructions[0].Args[0] != "freebsd:14.5-RELEASE" {
		t.Errorf("FROM = %+v", instructions[0])
	}
	if strings.Join(instructions[1].Args, ",") != "A=1,B=two words" {
		t.Errorf("ENV args = %q", instructions[1].Args)
	}
	if instructions[2].Args[0] != "LEGACY=legacy value" {
		t.Errorf("legacy ENV = %q", instructions[2].Args)
	}
	if instructions[3].Form != CommandShell || instructions[3].Command != "echo hi $HOME" {
		t.Errorf("shell RUN = %+v", instructions[3])
	}
	if instructions[4].Form != CommandExec || strings.Join(instructions[4].Args, ",") != "echo,hi" {
		t.Errorf("exec RUN = %+v", instructions[4])
	}
	copyInstruction := instructions[5]
	if copyInstruction.Modifiers.Chown != "root:wheel" || copyInstruction.Modifiers.Chmod != "644" ||
		strings.Join(copyInstruction.Modifiers.Exclude, ",") != "*.tmp,build/" {
		t.Errorf("COPY modifiers = %+v", copyInstruction.Modifiers)
	}
	if strings.Join(copyInstruction.Args, "|") != "src/a|dest dir|/app" {
		t.Errorf("COPY args = %q", copyInstruction.Args)
	}
	if instructions[6].Modifiers.Chmod != "u+x" || instructions[6].Args[1] != "/data" {
		t.Errorf("ADD = %+v", instructions[6])
	}
	if strings.Join(instructions[7].Args, ",") != "80/tcp,53/udp" {
		t.Errorf("EXPOSE = %q", instructions[7].Args)
	}
	if instructions[8].Args[0] != "/app" || instructions[9].Args[0] != "/app/sub" {
		t.Errorf("WORKDIR = %+v %+v", instructions[8], instructions[9])
	}
	if instructions[10].Args[0] != "1000:1000" {
		t.Errorf("USER = %+v", instructions[10])
	}
	if strings.Join(instructions[11].Args, ",") != "/bin/sh,-c" {
		t.Errorf("SHELL = %+v", instructions[11])
	}
	if strings.Join(instructions[12].Args, "|") != "com.example.name=demo|org.opencontainers.image.title=Demo" {
		t.Errorf("LABEL = %q", instructions[12].Args)
	}
	if instructions[13].Args[0] != "Jane Doe <jane@example.com>" {
		t.Errorf("MAINTAINER = %+v", instructions[13])
	}
	if instructions[14].Form != CommandExec || instructions[14].Args[0] != "/init" {
		t.Errorf("ENTRYPOINT = %+v", instructions[14])
	}
	if instructions[15].Form != CommandShell || instructions[15].Command != "echo hi" {
		t.Errorf("CMD = %+v", instructions[15])
	}
	for _, index := range []int{16, 17, 18} {
		instruction := instructions[index]
		if !instruction.Skipped || instruction.SkipPhase != 3 || len(instruction.Args) != 1 {
			t.Errorf("deferred instruction %d = %+v", index, instruction)
		}
	}
	warnings := Warnings(instructions)
	if len(warnings) != 3 || warnings[0].Directive != "VOLUME" || warnings[2].Directive != "HEALTHCHECK" {
		t.Errorf("warnings = %+v", warnings)
	}
}

func TestParseFromErrors(t *testing.T) {
	if _, err := Parse([]byte("FROM freebsd:14.5-RELEASE\n"), "bad"); err == nil {
		t.Error("Parse accepted an unknown mode")
	}
	requireParseError(t, "", ModeDocker, 1, "missing FROM")
	requireParseError(t, "# only a comment\n", ModeDocker, 1, "missing FROM")
	requireParseError(t, "RUN echo hi\nFROM freebsd:14.5-RELEASE\n", ModeDocker, 1, "FROM must be the first")
	requireParseError(t, "FROM freebsd:14.5-RELEASE\nFROM freebsd:14.5-RELEASE\n", ModeDocker, 2,
		"multiple FROM", "Phase 6")
	requireParseError(t, "FROM freebsd:14.5-RELEASE AS build\n", ModeDocker, 1, "multi-stage", "Phase 6")
	requireParseError(t, "FROM\n", ModeDocker, 1, "requires an image reference")
	requireParseError(t, "FROM freebsd\n", ModeDocker, 1, "repository:tag")
	requireParseError(t, "FROM freebsd:14.5-RELEASE extra\n", ModeDocker, 1, "exactly one")
	requireParseError(t, "FROM $BASE\n", ModeDocker, 1, "substitution", "Phase 6")
	requireParseError(t, "FROM \"unterminated\n", ModeDocker, 1, "unterminated quote")
	requireParseError(t, "FROM freebsd:14.5-RELEASE\nBAD-INSTRUCTION arg\n", ModeDocker, 2,
		"invalid instruction")
	requireParseError(t, "FROM freebsd:14.5-RELEASE\nBOGUS arg\n", ModeDocker, 2,
		"unknown instruction")
	requireParseError(t, "FROM freebsd:14.5-RELEASE\nARG VERSION=1\n", ModeDocker, 2, "ARG", "Phase 6")
	requireParseError(t, "FROM freebsd:14.5-RELEASE\nONBUILD RUN echo\n", ModeDocker, 2, "ONBUILD", "Phase 6")
}

func TestParsePathsAndProfiles(t *testing.T) {
	docker := mustParse(t, "FROM freebsd:14.5-RELEASE\nWORKDIR /app\nCOPY ../up /abs\nCOPY /root a/../b .\nWORKDIR /app/../../../x\n", ModeDocker)
	if docker[1].Args[0] != "/app" {
		t.Errorf("Docker WORKDIR = %q", docker[1].Args[0])
	}
	if strings.Join(docker[2].Args, "|") != "up|/abs" {
		t.Errorf("Docker normalized COPY = %q", docker[2].Args)
	}
	if strings.Join(docker[3].Args, "|") != "root|b|/app" {
		t.Errorf("Docker normalized COPY 2 = %q", docker[3].Args)
	}
	if docker[4].Args[0] != "/x" {
		t.Errorf("Docker clamping WORKDIR = %q", docker[4].Args[0])
	}

	bsd := mustParse(t, "FROM freebsd:14.5-RELEASE\nWORKDIR /app\nCOPY dir/file .\nWORKDIR ../sub\n", ModeBSD)
	if bsd[3].Args[0] != "/sub" {
		t.Errorf("BSD relative WORKDIR = %q", bsd[3].Args[0])
	}
	requireParseError(t, "FROM x:1\nCOPY /abs /app\n", ModeBSD, 2, "relative", "BSD mode")
	requireParseError(t, "FROM x:1\nCOPY ../up /app\n", ModeBSD, 2, "..", "BSD mode")
	requireParseError(t, "FROM x:1\nCOPY a/../b /app\n", ModeBSD, 2, "..", "BSD mode")
	requireParseError(t, "FROM x:1\nWORKDIR /app\nWORKDIR ../../x\n", ModeBSD, 3, "escapes", "BSD mode")
	requireParseError(t, "FROM x:1\nCOPY a /../x\n", ModeBSD, 2, "escapes", "BSD mode")
	requireParseError(t, "FROM x:1\nWORKDIR\n", ModeDocker, 2, "exactly one path")
	requireParseError(t, "FROM x:1\nWORKDIR a b\n", ModeDocker, 2, "exactly one path")
	requireParseError(t, "FROM x:1\nWORKDIR \"\"\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nWORKDIR $HOME\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nWORKDIR \"unterminated\n", ModeDocker, 2, "unterminated quote")
}

func TestParseRunFormsAndErrors(t *testing.T) {
	instructions := mustParse(t, "FROM x:1\nRUN -- echo --flag\nRUN echo one \\\n  two\n", ModeDocker)
	if instructions[1].Command != "echo --flag" || instructions[2].Command != "echo one   two" {
		t.Errorf("RUN commands = %q / %q", instructions[1].Command, instructions[2].Command)
	}
	requireParseError(t, "FROM x:1\nRUN\n", ModeDocker, 2, "requires a command")
	requireParseError(t, "FROM x:1\nRUN --\n", ModeDocker, 2, "requires a command")
	requireParseError(t, "FROM x:1\nRUN --mount=type=cache echo\n", ModeDocker, 2, "Phase 6")
	requireParseError(t, "FROM x:1\nRUN --network=none echo\n", ModeDocker, 2, "Phase 6")
	requireParseError(t, "FROM x:1\nRUN --unknown echo\n", ModeDocker, 2, "unsupported", "Phase 6")
	requireParseError(t, "FROM x:1\nRUN --mount=\"unterminated\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nRUN [\"echo\" \"hi\"]\n", ModeDocker, 2, "malformed JSON")
	requireParseError(t, "FROM x:1\nRUN []\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nRUN [\"\"]\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nRUN cat <<EOF\nhello\nEOF\n", ModeDocker, 2, "heredoc", "Phase 6")
}

func TestParseCopyAddErrorsAndModifiers(t *testing.T) {
	instructions := mustParse(t, "FROM x:1\nCOPY a b\n", ModeDocker)
	if strings.Join(instructions[1].Args, "|") != "a|/b" {
		t.Errorf("COPY args = %q", instructions[1].Args)
	}
	requireParseError(t, "FROM x:1\nCOPY\n", ModeDocker, 2, "requires at least one source")
	requireParseError(t, "FROM x:1\nCOPY onlyone\n", ModeDocker, 2, "requires at least one source")
	requireParseError(t, "FROM x:1\nCOPY \"unterminated /dest\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nCOPY --chown=root /dest\n", ModeDocker, 2, "requires at least one source")
	requireParseError(t, "FROM x:1\nCOPY --from=build a /b\n", ModeDocker, 2, "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY --link a /b\n", ModeDocker, 2, "Phase 6")
	requireParseError(t, "FROM x:1\nADD --unpack archive /b\n", ModeDocker, 2, "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY --unknown=x a /b\n", ModeDocker, 2, "unsupported", "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY --chown a /b\n", ModeDocker, 2, "--chown")
	requireParseError(t, "FROM x:1\nCOPY --chown=bad/name a /b\n", ModeDocker, 2, "--chown")
	requireParseError(t, "FROM x:1\nCOPY --chmod a /b\n", ModeDocker, 2, "--chmod")
	requireParseError(t, "FROM x:1\nCOPY --chmod=bad a /b\n", ModeDocker, 2, "--chmod")
	requireParseError(t, "FROM x:1\nCOPY --exclude a /b\n", ModeDocker, 2, "--exclude")
	requireParseError(t, "FROM x:1\nCOPY --exclude=[ a /b\n", ModeDocker, 2, "invalid pattern")
	requireParseError(t, "FROM x:1\nCOPY [\"a\", \"b\"]\n", ModeDocker, 2, "JSON source", "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY [\"a\" \"b\"]\n", ModeDocker, 2, "malformed JSON")
	requireParseError(t, "FROM x:1\nCOPY *.txt /b\n", ModeDocker, 2, "wildcard", "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY <<EOF /b\n", ModeDocker, 2, "heredoc", "Phase 6")
	requireParseError(t, "FROM x:1\nADD http://example.invalid/file /b\n", ModeDocker, 2, "remote", "Phase 6")
	requireParseError(t, "FROM x:1\nADD git@example.invalid:repo /b\n", ModeDocker, 2, "remote", "Phase 6")
	requireParseError(t, "FROM x:1\nADD - /b\n", ModeDocker, 2, "stdin", "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY https://example.invalid/file /b\n", ModeDocker, 2, "not a local context")
	requireParseError(t, "FROM x:1\nCOPY \"\" /b\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nCOPY a \"\"\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nCOPY $SRC /b\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nCOPY --chown=root\n", ModeDocker, 2, "requires at least one source")
	requireParseError(t, "FROM x:1\nCOPY --chmod=\"unterminated\n", ModeDocker, 2, "unterminated quote")
}

func TestParseMetadataAndDeferredErrors(t *testing.T) {
	instructions := mustParse(t, "FROM x:1\nENV A=\\$B\nENV C=\\${D}\nLABEL legacy value here\n", ModeDocker)
	if instructions[1].Args[0] != "A=$B" || instructions[2].Args[0] != "C=${D}" {
		t.Errorf("escaped substitutions = %q / %q", instructions[1].Args, instructions[2].Args)
	}
	if instructions[3].Args[0] != "legacy=value here" {
		t.Errorf("legacy LABEL = %q", instructions[3].Args)
	}
	requireParseError(t, "FROM x:1\nENV\n", ModeDocker, 2, "key/value")
	requireParseError(t, "FROM x:1\nENV A\n", ModeDocker, 2, "requires a value")
	requireParseError(t, "FROM x:1\nENV 1BAD value\n", ModeDocker, 2, "invalid environment")
	requireParseError(t, "FROM x:1\nENV 1BAD=x\n", ModeDocker, 2, "invalid environment")
	requireParseError(t, "FROM x:1\nENV A=1 B\n", ModeDocker, 2, "KEY=value")
	requireParseError(t, "FROM x:1\nENV A=$B\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nENV A=${B}\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nLABEL =value\n", ModeDocker, 2, "invalid label key")
	requireParseError(t, "FROM x:1\nLABEL a\n", ModeDocker, 2, "requires a value")
	requireParseError(t, "FROM x:1\nLABEL \"unterminated\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nEXPOSE\n", ModeDocker, 2, "at least one port")
	requireParseError(t, "FROM x:1\nEXPOSE 0\n", ModeDocker, 2, "outside")
	requireParseError(t, "FROM x:1\nEXPOSE $PORT\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nEXPOSE \"unterminated\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nUSER\n", ModeDocker, 2, "exactly one user")
	requireParseError(t, "FROM x:1\nUSER a b\n", ModeDocker, 2, "exactly one user")
	requireParseError(t, "FROM x:1\nUSER bad/name\n", ModeDocker, 2, "invalid characters")
	requireParseError(t, "FROM x:1\nUSER $UID\n", ModeDocker, 2, "substitution", "Phase 6")
	requireParseError(t, "FROM x:1\nUSER \"unterminated\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nSHELL /bin/sh\n", ModeDocker, 2, "JSON array")
	requireParseError(t, "FROM x:1\nSHELL [\n", ModeDocker, 2, "malformed JSON")
	requireParseError(t, "FROM x:1\nSHELL []\n", ModeDocker, 2, "executable is empty")
	requireParseError(t, "FROM x:1\nSHELL [\"\"]\n", ModeDocker, 2, "executable is empty")
	requireParseError(t, "FROM x:1\nMAINTAINER\n", ModeDocker, 2, "author string")
	requireParseError(t, "FROM x:1\nMAINTAINER \"\"\n", ModeDocker, 2, "non-empty")
	requireParseError(t, "FROM x:1\nMAINTAINER \"unterminated\n", ModeDocker, 2, "unterminated quote")
	requireParseError(t, "FROM x:1\nENTRYPOINT\n", ModeDocker, 2, "requires a command")
	requireParseError(t, "FROM x:1\nCMD [\"a\" \"b\"]\n", ModeDocker, 2, "malformed JSON")
	requireParseError(t, "FROM x:1\nCMD []\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nENTRYPOINT [\"\"]\n", ModeDocker, 2, "empty")
	requireParseError(t, "FROM x:1\nVOLUME\n", ModeDocker, 2, "requires an argument")
	requireParseError(t, "FROM x:1\nSTOPSIGNAL\n", ModeDocker, 2, "requires an argument")
	requireParseError(t, "FROM x:1\nHEALTHCHECK\n", ModeDocker, 2, "requires an argument")
}

func FuzzParse(fuzz *testing.F) {
	seeds := []string{
		"FROM freebsd:14.5-RELEASE\n",
		"FROM freebsd:14.5-RELEASE\nRUN echo hi\n",
		"FROM freebsd:14.5-RELEASE\nCOPY --chmod=u+x a /b\n",
		"FROM freebsd:14.5-RELEASE\nVOLUME /data\n",
		"FROM x:1\nRUN [\"echo\", \"hi\"]\n",
		"FROM x:1\n# escape=`\n",
	}
	for _, seed := range seeds {
		fuzz.Add(seed)
	}
	fuzz.Fuzz(func(t *testing.T, source string) {
		for _, mode := range []Mode{ModeDocker, ModeBSD} {
			instructions, err := Parse([]byte(source), mode)
			if err != nil {
				var parseErr *Error
				if !errors.As(err, &parseErr) {
					t.Fatalf("Parse returned non-*Error: %T %v", err, err)
				}
				continue
			}
			if len(instructions) == 0 || instructions[0].Kind != "FROM" {
				t.Fatalf("successful parse did not start with FROM: %+v", instructions)
			}
		}
	})
}
