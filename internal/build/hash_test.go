package build

import (
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

func TestLayerIdentityFixedVectors(t *testing.T) {
	parent := "sha256:" + strings.Repeat("a", 64)
	content := "sha256:" + strings.Repeat("b", 64)
	cases := []struct {
		name   string
		input  LayerInput
		wanted string
	}{
		{
			name: "copy modifiers",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{
					Kind: "COPY", Args: []string{"src", "/app"},
					Modifiers: jailfile.Modifiers{Chown: "1000:1000", Chmod: "755", Exclude: []string{"*.tmp", "build/"}},
				},
				ContentDigest: content,
			},
			wanted: "sha256:a8cea90c17016aa130032272971d47d0159dc2018a5cd17e283618a68f90db2c",
		},
		{
			name: "env sorted last wins",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeBSD,
				Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"B=two words", "A=1", "A=3"}},
			},
			wanted: "sha256:8359ee180520528499e5f04debca3b93686915a29a528328cc51593c6485e03c",
		},
		{
			name: "run shell",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{Kind: "RUN", Form: jailfile.CommandShell, Command: "echo hi"},
			},
			wanted: "sha256:5d977abb4f5d39b74f22487a0bd03941bc5313a7481d95c8cad803fae446349a",
		},
		{
			name: "skipped volume",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeBSD,
				Instruction: jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data"}, Skipped: true, SkipPhase: 3},
			},
			wanted: "sha256:424710b5e918d1a86cbff8ae0cbf7bad6d70c47667a948e5109e5a10b5e9c94a",
		},
		{
			name: "cmd exec",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{Kind: "CMD", Form: jailfile.CommandExec, Args: []string{"echo", "hi"}},
			},
			wanted: "sha256:7b20f57105e539ee1454fb1c5141484bb59386a3fed784a0cc6e8e780ce5d8ee",
		},
		{
			name: "runtime volume",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}},
			},
			wanted: "sha256:d070038d6f51cfcb9827589797ff8e6f74d5cd37a00d88dae729f11a3028d674",
		},
		{
			name: "runtime stopsignal",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{Kind: "STOPSIGNAL", Args: []string{"SIGTERM"}},
			},
			wanted: "sha256:4e1fc63f95ddfdef6130598e41f727453f0bff3d36db26cb88e4cb3790618d6e",
		},
		{
			name: "runtime healthcheck",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{
					Kind: "HEALTHCHECK", Form: jailfile.CommandExec, Args: []string{"check"},
					Healthcheck: &jail.Healthcheck{Form: jail.CommandExec, Args: []string{"check"},
						Interval: "30s", Timeout: "5s", StartPeriod: "0s", Retries: 3},
				},
			},
			wanted: "sha256:3c52048850bf3f12f3c500c93d47662a6f7421e5191487fc9ca800a2bf17e4ec",
		},
		{
			name: "runtime healthcheck clear",
			input: LayerInput{
				Parent: parent, Mode: jailfile.ModeDocker,
				Instruction: jailfile.Instruction{Kind: "HEALTHCHECK", HealthcheckCleared: true},
			},
			wanted: "sha256:6c700fe6ccb8fde1a9fe0c1c8e20834dce211ffac01b793a7e0945bc9f1d506f",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := LayerIdentity(testCase.input)
			if err != nil {
				t.Fatalf("LayerIdentity error: %v", err)
			}
			if got != testCase.wanted {
				t.Errorf("LayerIdentity = %q, want %q", got, testCase.wanted)
			}
		})
	}
}

func TestLayerIdentitySensitivity(t *testing.T) {
	parent := "sha256:" + strings.Repeat("a", 64)
	base := LayerInput{
		Parent: parent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{
			Kind: "COPY", Args: []string{"src", "/app"},
			Modifiers: jailfile.Modifiers{Chown: "0:0", Chmod: "644", Exclude: []string{"b", "a"}},
		},
		ContentDigest: "sha256:" + strings.Repeat("c", 64),
	}
	original, err := LayerIdentity(base)
	if err != nil {
		t.Fatal(err)
	}
	same := base
	same.Instruction.Modifiers.Exclude = []string{"a", "b"}
	if got, err := LayerIdentity(same); err != nil || got != original {
		t.Errorf("excluded-order identity = %q, %v; want %q", got, err, original)
	}
	// Canonical ENV/LABEL order and duplicate keys produce the same identity.
	envA := LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"A=1", "B=2"}}}
	envB := LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"B=2", "A=1"}}}
	first, _ := LayerIdentity(envA)
	second, _ := LayerIdentity(envB)
	if first != second {
		t.Errorf("ENV order changed identity: %q vs %q", first, second)
	}
	// Non-COPY/ADD content digests are ignored.
	run := LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "RUN", Form: jailfile.CommandShell, Command: "echo"}}
	runBase, _ := LayerIdentity(run)
	run.ContentDigest = "sha256:" + strings.Repeat("d", 64)
	if got, _ := LayerIdentity(run); got != runBase {
		t.Errorf("non-COPY content digest changed identity")
	}
	// Empty and length-prefix boundary inputs differ.
	prefixA := LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
		Instruction: jailfile.Instruction{Kind: "RUN", Args: []string{"a"}, Form: jailfile.CommandExec}}
	prefixB := prefixA
	prefixB.Instruction.Args = []string{"a", ""}
	first, _ = LayerIdentity(prefixA)
	second, _ = LayerIdentity(prefixB)
	if first == second {
		t.Error("argument list boundary did not change identity")
	}

	mutations := []struct {
		name   string
		mutate func(*LayerInput)
	}{
		{name: "parent", mutate: func(input *LayerInput) { input.Parent = "sha256:" + strings.Repeat("f", 64) }},
		{name: "mode", mutate: func(input *LayerInput) { input.Mode = jailfile.ModeBSD }},
		{name: "kind", mutate: func(input *LayerInput) { input.Instruction.Kind = "ADD" }},
		{name: "form", mutate: func(input *LayerInput) { input.Instruction.Form = jailfile.CommandShell }},
		{name: "args", mutate: func(input *LayerInput) { input.Instruction.Args = []string{"src", "/other"} }},
		{name: "command", mutate: func(input *LayerInput) { input.Instruction.Command = "echo" }},
		{name: "chown", mutate: func(input *LayerInput) { input.Instruction.Modifiers.Chown = "1:1" }},
		{name: "chmod", mutate: func(input *LayerInput) { input.Instruction.Modifiers.Chmod = "600" }},
		{name: "exclude", mutate: func(input *LayerInput) { input.Instruction.Modifiers.Exclude = []string{"a"} }},
		{
			name:   "skip",
			mutate: func(input *LayerInput) { input.Instruction.Skipped = true; input.Instruction.SkipPhase = 3 },
		},
		{name: "content", mutate: func(input *LayerInput) { input.ContentDigest = "sha256:" + strings.Repeat("e", 64) }},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			changed := base
			changed.Instruction.Args = append([]string(nil), base.Instruction.Args...)
			changed.Instruction.Modifiers.Exclude = append([]string(nil), base.Instruction.Modifiers.Exclude...)
			mutation.mutate(&changed)
			got, err := LayerIdentity(changed)
			if err != nil {
				t.Fatalf("LayerIdentity error: %v", err)
			}
			if got == original {
				t.Errorf("%s change did not change identity", mutation.name)
			}
		})
	}
}

func TestLayerIdentityRuntimeDirectives(t *testing.T) {
	parent := "sha256:" + strings.Repeat("a", 64)
	identity := func(instruction jailfile.Instruction) string {
		t.Helper()
		got, err := LayerIdentity(LayerInput{Parent: parent, Mode: jailfile.ModeDocker, Instruction: instruction})
		if err != nil {
			t.Fatalf("LayerIdentity error: %v", err)
		}
		return got
	}
	volume := identity(jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}})
	if volume != identity(jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}}) ||
		volume == identity(jailfile.Instruction{Kind: "VOLUME", Args: []string{"/other"}}) ||
		volume == identity(jailfile.Instruction{Kind: "VOLUME", Args: []string{"/var", "/data"}}) {
		t.Error("VOLUME identity is not deterministic or order-sensitive")
	}
	signal := identity(jailfile.Instruction{Kind: "STOPSIGNAL", Args: []string{"SIGTERM"}})
	if signal == identity(jailfile.Instruction{Kind: "STOPSIGNAL", Args: []string{"SIGQUIT"}}) {
		t.Error("STOPSIGNAL change did not change identity")
	}
	healthcheck := func(health *jail.Healthcheck) string {
		return identity(jailfile.Instruction{
			Kind: "HEALTHCHECK", Form: jailfile.CommandForm(health.Form),
			Args: append([]string(nil), health.Args...), Command: health.Command, Healthcheck: health,
		})
	}
	active := &jail.Healthcheck{Form: jail.CommandExec, Args: []string{"check"}, Interval: "30s",
		Timeout: "5s", StartPeriod: "0s", Retries: 3}
	activeID := healthcheck(active)
	mutations := map[string]*jail.Healthcheck{
		"interval": {
			Form:        jail.CommandExec,
			Args:        []string{"check"},
			Interval:    "31s",
			Timeout:     "5s",
			StartPeriod: "0s",
			Retries:     3,
		},
		"timeout": {
			Form:        jail.CommandExec,
			Args:        []string{"check"},
			Interval:    "30s",
			Timeout:     "6s",
			StartPeriod: "0s",
			Retries:     3,
		},
		"start-period": {
			Form:        jail.CommandExec,
			Args:        []string{"check"},
			Interval:    "30s",
			Timeout:     "5s",
			StartPeriod: "1s",
			Retries:     3,
		},
		"retries": {
			Form:        jail.CommandExec,
			Args:        []string{"check"},
			Interval:    "30s",
			Timeout:     "5s",
			StartPeriod: "0s",
			Retries:     4,
		},
		"command": {
			Form:        jail.CommandShell,
			Command:     "check",
			Interval:    "30s",
			Timeout:     "5s",
			StartPeriod: "0s",
			Retries:     3,
		},
	}
	for name, mutated := range mutations {
		if activeID == healthcheck(mutated) {
			t.Errorf("%s change did not change HEALTHCHECK identity", name)
		}
	}
	cleared := identity(jailfile.Instruction{Kind: "HEALTHCHECK", HealthcheckCleared: true})
	if cleared == activeID || cleared != identity(jailfile.Instruction{Kind: "HEALTHCHECK", HealthcheckCleared: true}) {
		t.Error("HEALTHCHECK NONE identity is not distinct and deterministic")
	}
	if volume == identity(
		jailfile.Instruction{Kind: "VOLUME", Args: []string{"/data", "/var"}, Skipped: true, SkipPhase: 3},
	) ||
		activeID == identity(jailfile.Instruction{Kind: "HEALTHCHECK", Healthcheck: active, Skipped: true, SkipPhase: 3}) {
		t.Error("historical skipped directive reused supported identity")
	}
}

func TestLayerIdentityErrors(t *testing.T) {
	parent := "sha256:" + strings.Repeat("a", 64)
	cases := []struct {
		name  string
		input LayerInput
		want  string
	}{
		{
			name:  "empty parent",
			input: LayerInput{Mode: jailfile.ModeDocker, Instruction: jailfile.Instruction{Kind: "RUN"}},
			want:  "parent",
		},
		{
			name:  "bad mode",
			input: LayerInput{Parent: parent, Mode: "bad", Instruction: jailfile.Instruction{Kind: "RUN"}},
			want:  "mode",
		},
		{name: "empty kind", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker}, want: "kind"},
		{
			name:  "copy content",
			input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker, Instruction: jailfile.Instruction{Kind: "COPY"}},
			want:  "content digest",
		},
		{
			name:  "add content",
			input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker, Instruction: jailfile.Instruction{Kind: "ADD"}},
			want:  "content digest",
		},
		{name: "skipped phase", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "VOLUME", Skipped: true}}, want: "phase"},
		{name: "healthcheck active and cleared", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "HEALTHCHECK", HealthcheckCleared: true,
				Healthcheck: &jail.Healthcheck{Form: jail.CommandShell, Command: "check", Interval: "30s", Timeout: "5s"}}},
			want: "active and explicitly cleared"},
		{name: "healthcheck missing", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "HEALTHCHECK"}}, want: "normalized metadata"},
		{name: "healthcheck invalid", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "HEALTHCHECK", Healthcheck: &jail.Healthcheck{
				Form: jail.CommandShell, Command: "check", Interval: "0s", Timeout: "5s"}}}, want: "HEALTHCHECK layer"},
		{name: "empty env", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "ENV"}}, want: "assignment"},
		{name: "bad env", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"missing"}}}, want: "KEY=value"},
		{name: "empty env key", input: LayerInput{Parent: parent, Mode: jailfile.ModeDocker,
			Instruction: jailfile.Instruction{Kind: "ENV", Args: []string{"=x"}}}, want: "KEY=value"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := LayerIdentity(testCase.input); err == nil ||
				!strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("LayerIdentity error = %v, want %q", err, testCase.want)
			}
		})
	}
}
