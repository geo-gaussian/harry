package qualitychecks

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type syncRun struct {
	stdout string
	stderr string
	exit   int
	calls  []string
}

func testRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(testRoot(t), "internal", "qualitychecks", "testdata", name)
}

func copyFixture(t *testing.T, source, target string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, mode); err != nil {
		t.Fatal(err)
	}
}

func environment(base map[string]string) []string {
	values := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[key] = value
		}
	}
	for key, value := range base {
		if value == "" {
			delete(values, key)
			continue
		}
		values[key] = value
	}
	env := make([]string, 0, len(values))
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	return env
}

func baseSyncEnv() map[string]string {
	return map[string]string{
		"EVENT_NAME":         "pull_request",
		"PR_STATE_PROVIDER":  "github",
		"API_URL":            "https://api.github.test",
		"REPOSITORY":         "owner/repo",
		"PR_NUMBER":          "751",
		"PR_AUTHOR":          "someone",
		"PR_HEAD_REPO":       "owner/repo",
		"TARGET_BRANCH":      "main",
		"GITHUB_TOKEN":       "token",
		"RESULT_LINT":        "success",
		"RESULT_TEST":        "success",
		"RESULT_E2E":         "success",
		"RESULT_BUILD_AMD64": "success",
		"RESULT_BUILD_ARM64": "success",
	}
}

func runSyncScript(
	t *testing.T, args []string, mutate func(map[string]string),
	responses []string, statuses map[int]string, failures map[int]string,
) syncRun {
	t.Helper()
	work := t.TempDir()
	binDir := filepath.Join(work, "bin")
	dataDir := filepath.Join(work, "data")
	tmpDir := filepath.Join(work, "tmp")
	for _, dir := range []string{binDir, dataDir, tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	copyFixture(t, fixturePath(t, "fake-curl.sh"), filepath.Join(binDir, "curl"), 0o755)
	for index, name := range responses {
		target := filepath.Join(dataDir, "response."+string(rune('1'+index)))
		copyFixture(t, fixturePath(t, name), target, 0o600)
	}
	for call, status := range statuses {
		path := filepath.Join(dataDir, "status."+string(rune('0'+call)))
		if err := os.WriteFile(path, []byte(status), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for call, code := range failures {
		path := filepath.Join(dataDir, "fail."+string(rune('0'+call)))
		if err := os.WriteFile(path, []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := baseSyncEnv()
	env["PATH"] = binDir + ":" + os.Getenv("PATH")
	env["FAKE_CURL_DIR"] = dataDir
	env["TMPDIR"] = tmpDir
	if mutate != nil {
		mutate(env)
	}
	script := filepath.Join(testRoot(t), "scripts", "quality-checks", "sync-pull-request-state.sh")
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = environment(env)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := syncRun{stdout: stdout.String(), stderr: stderr.String()}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running sync script: %v", err)
		}
		result.exit = exitErr.ExitCode()
	}
	if data, err := os.ReadFile(filepath.Join(dataDir, "calls")); err == nil {
		result.calls = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	return result
}

func TestSyncPullRequestStateUsageValidationAndSkips(t *testing.T) {
	if result := runSyncScript(t, []string{"--help"}, nil, nil, nil, nil); result.exit != 0 ||
		!strings.Contains(result.stderr, "usage: scripts/quality-checks/sync-pull-request-state.sh") {
		t.Fatalf("help = %+v", result)
	}
	if result := runSyncScript(t, []string{"--bad"}, nil, nil, nil, nil); result.exit != 2 {
		t.Fatalf("unknown arg = %+v", result)
	}
	tests := []struct {
		name   string
		mutate func(map[string]string)
		exit   int
		output string
	}{
		{"missing event", func(env map[string]string) { env["EVENT_NAME"] = "" }, 2, "usage:"},
		{"non-pull request", func(env map[string]string) { env["EVENT_NAME"] = "push" }, 0, "not a pull request"},
		{"missing required", func(env map[string]string) { env["PR_NUMBER"] = "" }, 2, "PR_NUMBER is required"},
		{"non-numeric number", func(env map[string]string) { env["PR_NUMBER"] = "abc" }, 2, "must be numeric"},
		{"invalid provider", func(env map[string]string) { env["PR_STATE_PROVIDER"] = "other" }, 2, "unsupported"},
		{"non-main target", func(env map[string]string) { env["TARGET_BRANCH"] = "feature" }, 0, "not main"},
		{"fork", func(env map[string]string) { env["PR_HEAD_REPO"] = "fork/repo" }, 0, "fork pull request"},
		{"dependabot", func(env map[string]string) { env["PR_AUTHOR"] = "dependabot[bot]" }, 0, "Dependabot"},
		{"invalid result", func(env map[string]string) { env["RESULT_TEST"] = "unknown" }, 2, "invalid job result"},
		{"cancelled", func(env map[string]string) { env["RESULT_E2E"] = "cancelled" }, 0, "run cancelled"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			result := runSyncScript(t, nil, testCase.mutate, nil, nil, nil)
			if result.exit != testCase.exit || !strings.Contains(result.stdout+result.stderr, testCase.output) ||
				len(result.calls) != 0 {
				t.Fatalf("run = %+v, want exit %d containing %q", result, testCase.exit, testCase.output)
			}
		})
	}
}

func TestSyncPullRequestStateGitHub(t *testing.T) {
	t.Run("promote", func(t *testing.T) {
		result := runSyncScript(t, nil, nil,
			[]string{"pr-draft.json", "mutation-ready.json"}, nil, nil)
		if result.exit != 0 || !strings.Contains(result.stdout, "marked pull request ready for review") ||
			len(result.calls) != 2 ||
			!strings.HasPrefix(result.calls[0], "GET\thttps://api.github.test/repos/owner/repo/pulls/751\t") ||
			!strings.HasPrefix(result.calls[1], "POST\thttps://api.github.test/graphql\t") ||
			!strings.Contains(result.calls[1], "markPullRequestReadyForReview") {
			t.Fatalf("promote = %+v", result)
		}
	})
	t.Run("demote", func(t *testing.T) {
		result := runSyncScript(t, nil, func(env map[string]string) {
			env["RESULT_LINT"] = "failure"
			env["RESULT_E2E"] = "skipped"
			env["RESULT_BUILD_AMD64"] = "skipped"
			env["RESULT_BUILD_ARM64"] = "skipped"
		}, []string{"pr-ready.json", "mutation-draft.json"}, nil, nil)
		if result.exit != 0 || !strings.Contains(result.stdout, "converted pull request to draft") ||
			len(result.calls) != 2 || !strings.Contains(result.calls[1], "convertPullRequestToDraft") {
			t.Fatalf("demote = %+v", result)
		}
	})
	t.Run("already ready", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"pr-ready.json"}, nil, nil)
		if result.exit != 0 || !strings.Contains(result.stdout, "already ready") ||
			len(result.calls) != 1 {
			t.Fatalf("already ready = %+v", result)
		}
	})
	t.Run("already draft", func(t *testing.T) {
		result := runSyncScript(t, nil, func(env map[string]string) {
			env["RESULT_TEST"] = "failure"
		}, []string{"pr-draft.json"}, nil, nil)
		if result.exit != 0 || !strings.Contains(result.stdout, "already a draft") ||
			len(result.calls) != 1 {
			t.Fatalf("already draft = %+v", result)
		}
	})
	t.Run("skipped results promote", func(t *testing.T) {
		result := runSyncScript(t, nil, func(env map[string]string) {
			env["RESULT_E2E"] = "skipped"
			env["RESULT_BUILD_AMD64"] = "skipped"
			env["RESULT_BUILD_ARM64"] = "skipped"
		}, []string{"pr-draft.json", "mutation-ready.json"}, nil, nil)
		if result.exit != 0 || len(result.calls) != 2 {
			t.Fatalf("skipped promote = %+v", result)
		}
	})
	t.Run("malformed pull request", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"pr-malformed.json"}, nil, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "no draft state") ||
			len(result.calls) != 1 {
			t.Fatalf("malformed = %+v", result)
		}
	})
	t.Run("missing node id", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"pr-no-node.json"}, nil, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "no node_id") ||
			len(result.calls) != 1 {
			t.Fatalf("missing node = %+v", result)
		}
	})
	t.Run("read HTTP error", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"error.json"},
			map[int]string{1: "500"}, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "server error") ||
			!strings.Contains(result.stderr, "HTTP 500") {
			t.Fatalf("read error = %+v", result)
		}
	})
	t.Run("read curl failure", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, nil, nil, map[int]string{1: "7"})
		if result.exit != 1 || !strings.Contains(result.stderr, "reading pull request") {
			t.Fatalf("read curl failure = %+v", result)
		}
	})
	t.Run("update HTTP error", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"pr-draft.json", "error.json"},
			map[int]string{2: "500"}, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "HTTP 500") ||
			len(result.calls) != 2 {
			t.Fatalf("update error = %+v", result)
		}
	})
	t.Run("update state unchanged", func(t *testing.T) {
		result := runSyncScript(t, nil, nil,
			[]string{"pr-draft.json", "mutation-stale.json"}, nil, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "state did not change") {
			t.Fatalf("stale mutation = %+v", result)
		}
	})
	t.Run("update curl failure", func(t *testing.T) {
		result := runSyncScript(t, nil, nil, []string{"pr-draft.json"},
			nil, map[int]string{2: "7"})
		if result.exit != 1 || !strings.Contains(result.stderr, "updating pull request") {
			t.Fatalf("update curl failure = %+v", result)
		}
	})
}

func TestSyncPullRequestStateForgejo(t *testing.T) {
	forgejo := func(env map[string]string) { env["PR_STATE_PROVIDER"] = "forgejo" }
	t.Run("promote", func(t *testing.T) {
		result := runSyncScript(t, nil, forgejo,
			[]string{"pr-draft.json", "forgejo-ready.json"}, nil, nil)
		if result.exit != 0 || len(result.calls) != 2 ||
			!strings.HasPrefix(result.calls[1], "PATCH\thttps://api.github.test/repos/owner/repo/pulls/751\t") ||
			!strings.Contains(result.calls[1], `{"draft":false}`) {
			t.Fatalf("forgejo promote = %+v", result)
		}
	})
	t.Run("demote", func(t *testing.T) {
		result := runSyncScript(t, nil, func(env map[string]string) {
			forgejo(env)
			env["RESULT_TEST"] = "failure"
		}, []string{"pr-ready.json", "forgejo-draft.json"}, nil, nil)
		if result.exit != 0 || len(result.calls) != 2 ||
			!strings.Contains(result.calls[1], `{"draft":true}`) {
			t.Fatalf("forgejo demote = %+v", result)
		}
	})
	t.Run("update HTTP error", func(t *testing.T) {
		result := runSyncScript(t, nil, forgejo,
			[]string{"pr-draft.json", "error.json"}, map[int]string{2: "500"}, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "HTTP 500") {
			t.Fatalf("forgejo http error = %+v", result)
		}
	})
	t.Run("update state unchanged", func(t *testing.T) {
		result := runSyncScript(t, nil, forgejo,
			[]string{"pr-draft.json", "forgejo-draft.json"}, nil, nil)
		if result.exit != 1 || !strings.Contains(result.stderr, "state did not change") {
			t.Fatalf("forgejo stale = %+v", result)
		}
	})
	t.Run("update curl failure", func(t *testing.T) {
		result := runSyncScript(t, nil, forgejo, []string{"pr-draft.json"},
			nil, map[int]string{2: "7"})
		if result.exit != 1 || !strings.Contains(result.stderr, "updating pull request") {
			t.Fatalf("forgejo curl failure = %+v", result)
		}
	})
}

func TestPullRequestDescriptionRequiresTickedBoxes(t *testing.T) {
	runDescription := func(t *testing.T, body, draft, action string) (string, string, int) {
		t.Helper()
		data, err := os.ReadFile(fixturePath(t, body))
		if err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(testRoot(t), "scripts", "quality-checks",
			"pull-request-description.sh")
		cmd := exec.Command("sh", script)
		cmd.Dir = testRoot(t)
		cmd.Env = environment(map[string]string{
			"PR_BODY":     string(data),
			"PR_TITLE":    "HP-751: Testing",
			"PR_AUTHOR":   "someone",
			"PR_IS_DRAFT": draft,
			"PR_ACTION":   action,
		})
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err = cmd.Run()
		exit := 0
		if err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatal(err)
			}
			exit = exitErr.ExitCode()
		}
		return stdout.String(), stderr.String(), exit
	}
	stdout, stderr, exit := runDescription(t, "pr-body-checked.md", "true", "edited")
	if exit != 0 || !strings.Contains(stdout, "PASS") {
		t.Fatalf("checked draft = exit %d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	_, stderr, exit = runDescription(t, "pr-body-unchecked.md", "true", "edited")
	if exit != 1 || !strings.Contains(stderr, "all Testing tick boxes must be ticked") {
		t.Fatalf("unchecked draft = exit %d stderr=%q", exit, stderr)
	}
	_, stderr, exit = runDescription(t, "pr-body-checked.md", "false", "opened")
	if exit != 1 || !strings.Contains(stderr, "opened as drafts") {
		t.Fatalf("ready opened = exit %d stderr=%q", exit, stderr)
	}
}
