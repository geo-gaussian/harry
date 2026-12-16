package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestCheckDevfsRulesetAcceptsTheNamedSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")
	contents := "[harry-potter=10]\nadd include $devfsrules_hide_all\n"
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write rules: %v", err)
	}

	if err := CheckDevfsRuleset(path); err != nil {
		t.Fatalf("CheckDevfsRuleset error: %v", err)
	}
}

func TestCheckDevfsRulesetNamesTheMissingSet(t *testing.T) {
	cases := map[string]string{
		"empty":         "",
		"unrelated":     "[other=10]\n",
		"malformed set": "[harry-potter=x]\n",
		"no set header": "add include $devfsrules_hide_all\n",
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "devfs.rules")
			if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
				t.Fatalf("write rules: %v", err)
			}

			err := CheckDevfsRuleset(path)
			if !errors.Is(err, ErrDevfsRulesetMissing) {
				t.Fatalf("CheckDevfsRuleset error = %v, want ErrDevfsRulesetMissing", err)
			}
			if !strings.Contains(err.Error(), "[harry-potter=10]") {
				t.Errorf("error %q does not name a set to add", err)
			}
		})
	}
}

func TestCheckDevfsRulesetReportsAMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")

	err := CheckDevfsRuleset(path)
	if !errors.Is(err, ErrDevfsRulesetMissing) {
		t.Fatalf("CheckDevfsRuleset error = %v, want ErrDevfsRulesetMissing", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name the path", err)
	}
}

func TestCheckDevfsRulesetReportsAReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}

	if err := CheckDevfsRuleset(path); err == nil {
		t.Fatal("CheckDevfsRuleset returned no error for a directory")
	} else if errors.Is(err, ErrDevfsRulesetMissing) {
		t.Fatalf("read error was misclassified: %v", err)
	}
}

func TestDevfsRulesetNumber(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")
	contents := "# other rules\n[other=4]\n[harry-potter=12]\nadd include $devfsrules_hide_all\n"
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write rules: %v", err)
	}

	number, err := DevfsRulesetNumber(path)
	if err != nil {
		t.Fatalf("DevfsRulesetNumber error: %v", err)
	}
	if number != "12" {
		t.Errorf("number = %q, want 12", number)
	}
}

func TestDevfsRulesetNumberReportsMissingSets(t *testing.T) {
	cases := map[string]string{
		"empty":         "",
		"unrelated":     "[other=10]\n",
		"malformed set": "[harry-potter=x]\n",
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "devfs.rules")
			if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
				t.Fatalf("write rules: %v", err)
			}

			if _, err := DevfsRulesetNumber(path); !errors.Is(err, ErrDevfsRulesetMissing) {
				t.Fatalf("DevfsRulesetNumber error = %v, want ErrDevfsRulesetMissing", err)
			}
		})
	}
}

func TestDevfsRulesetNumberReportsAMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")

	if _, err := DevfsRulesetNumber(path); !errors.Is(err, ErrDevfsRulesetMissing) {
		t.Fatalf("DevfsRulesetNumber error = %v, want ErrDevfsRulesetMissing", err)
	}
}

func TestDevfsRulesetNumberReportsAReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("create directory: %v", err)
	}

	if _, err := DevfsRulesetNumber(path); err == nil {
		t.Fatal("DevfsRulesetNumber returned no error for a directory")
	} else if errors.Is(err, ErrDevfsRulesetMissing) {
		t.Fatalf("read error was misclassified: %v", err)
	}
}

func TestUpdateDevfsRulesCreatesReusesAndUpdatesTheBlock(t *testing.T) {
	updated, number, err := UpdateDevfsRules("")
	if err != nil {
		t.Fatalf("UpdateDevfsRules error: %v", err)
	}
	if number != 10 || !strings.Contains(updated, "[harry-potter=10]") {
		t.Errorf("UpdateDevfsRules = %q, number %d", updated, number)
	}
	same, number, err := UpdateDevfsRules(updated)
	if err != nil || same != updated || number != 10 {
		t.Errorf("UpdateDevfsRules idempotent = %q, %d, %v", same, number, err)
	}

	operator := "# keep\n[other=10]\n[other2=11]\n"
	updated, number, err = UpdateDevfsRules(operator)
	if err != nil {
		t.Fatalf("UpdateDevfsRules used error: %v", err)
	}
	if number != 12 || !strings.HasPrefix(updated, operator+"\n"+ManagedBegin+"\n") {
		t.Errorf("UpdateDevfsRules used = %q, number %d", updated, number)
	}

	manual := "[harry-potter=7]\nadd include $devfsrules_hide_all\n"
	same, number, err = UpdateDevfsRules(manual)
	if err != nil || same != manual || number != 7 {
		t.Errorf("UpdateDevfsRules manual = %q, %d, %v", same, number, err)
	}

	stale := ManagedBegin + "\n[harry-potter=9]\n" + ManagedEnd + "\n"
	updated, number, err = UpdateDevfsRules(stale)
	if err != nil {
		t.Fatalf("UpdateDevfsRules stale error: %v", err)
	}
	if number != 9 || !strings.Contains(updated, "add include $devfsrules_unhide_login") {
		t.Errorf("UpdateDevfsRules stale = %q, number %d", updated, number)
	}
}

func TestUpdateDevfsRulesRejectsConflicts(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "duplicate marker", content: ManagedBegin + "\n" + ManagedBegin + "\n" + ManagedEnd + "\n"},
		{name: "same number different names", content: "[other=10]\n[harry-potter=10]\n"},
		{name: "duplicate same name", content: "[harry-potter=10]\n[harry-potter=10]\n"},
		{name: "multiple harry numbers", content: "[harry-potter=10]\n[harry-potter=11]\n"},
		{
			name:    "harry outside managed block",
			content: ManagedBegin + "\n[harry-potter=10]\n" + ManagedEnd + "\n" + "[harry-potter=11]\n",
		},
		{
			name:    "harry outside block without inside header",
			content: ManagedBegin + "\n[other=10]\n" + ManagedEnd + "\n" + "[harry-potter=11]\n",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, _, err := UpdateDevfsRules(testCase.content); !errors.Is(err, ErrManagedConflict) {
				t.Fatalf("UpdateDevfsRules error = %v, want ErrManagedConflict", err)
			}
		})
	}
}

func TestParseDevfsHeaderIgnoresCommentsAndInvalidLines(t *testing.T) {
	for _, line := range []string{
		"# [other=10]",
		"[broken]",
		"[zero=0]",
		"[name=abc]",
		"",
	} {
		if name, number, ok := parseDevfsHeader(line); ok || name != "" || number != 0 {
			t.Errorf("parseDevfsHeader(%q) = %q, %d, %v; want rejected", line, name, number, ok)
		}
	}
	if name, number, ok := parseDevfsHeader("[name = 4]"); !ok || name != "name" || number != 4 {
		t.Errorf("parseDevfsHeader valid = %q, %d, %v", name, number, ok)
	}
}

func TestSelectDevfsNumber(t *testing.T) {
	number, err := selectDevfsNumber(map[int]string{})
	if err != nil || number != 10 {
		t.Errorf("selectDevfsNumber empty = %d, %v", number, err)
	}
	number, err = selectDevfsNumber(map[int]string{10: "a", 11: "b"})
	if err != nil || number != 12 {
		t.Errorf("selectDevfsNumber used = %d, %v", number, err)
	}
	full := make(map[int]string)
	for candidate := 10; candidate <= 65535; candidate++ {
		full[candidate] = "full"
	}
	if _, err := selectDevfsNumber(full); !errors.Is(err, ErrManagedConflict) {
		t.Errorf("selectDevfsNumber full error = %v, want ErrManagedConflict", err)
	}
}

func TestDevfsRulesPlanAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devfs.rules")
	files := OSFileWriter{}
	reloader := &stubDevfsReloader{}
	manager := NewDevfsRules(files, reloader)

	block, number, err := manager.Plan(path)
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	if number != 10 || block.Path != path || block.BackupPath != path+BackupSuffix {
		t.Errorf("Plan = %+v, number %d", block, number)
	}
	if err := files.WriteAtomic(path, block.Content, 0o644); err != nil {
		t.Fatalf("write planned devfs: %v", err)
	}
	unchanged, number, err := manager.Plan(path)
	if err != nil || number != 10 || string(unchanged.Content) != string(block.Content) {
		t.Errorf("Plan idempotent = %+v, %d, %v", unchanged, number, err)
	}
	if err := manager.Reload(context.Background()); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	if reloader.calls != 1 {
		t.Errorf("reload calls = %d, want 1", reloader.calls)
	}
	reloader.err = errors.New("reload failed")
	if err := manager.Reload(context.Background()); !errors.Is(err, reloader.err) {
		t.Errorf("Reload error = %v", err)
	}
	if _, _, err := manager.Plan(t.TempDir()); err == nil {
		t.Error("Plan returned no error for a directory path")
	}
}

func TestServiceDevfsReloader(t *testing.T) {
	ctx := context.Background()
	fake := runner.NewFake(runner.Response{})
	if err := NewDevfsReloader(fake).Reload(ctx); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultServiceBinary ||
		strings.Join(calls[0].Args, " ") != "devfs restart" {
		t.Fatalf("calls = %+v", calls)
	}

	boom := errors.New("boom")
	if err := NewDevfsReloader(runner.NewFake(runner.Response{Err: boom})).Reload(ctx); !errors.Is(err, boom) {
		t.Errorf("Reload runner error = %v", err)
	}
	failure := runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("service failed\n")})
	if err := NewDevfsReloader(failure).Reload(ctx); err == nil ||
		!strings.Contains(err.Error(), "service failed") {
		t.Errorf("Reload failure error = %v", err)
	}
	failure = runner.NewFake(runner.Response{ExitCode: 1, Stdout: []byte("stdout failed\n")})
	if err := NewDevfsReloader(failure).Reload(ctx); err == nil ||
		!strings.Contains(err.Error(), "stdout failed") {
		t.Errorf("Reload stdout failure error = %v", err)
	}
	failure = runner.NewFake(runner.Response{ExitCode: 1})
	if err := NewDevfsReloader(failure).Reload(ctx); err == nil {
		t.Error("Reload returned no error for an empty failure")
	}
}

func TestUpdateDevfsRulesReportsNoFreeNumber(t *testing.T) {
	old := maxDevfsRuleset
	maxDevfsRuleset = 11
	t.Cleanup(func() { maxDevfsRuleset = old })
	if _, _, err := UpdateDevfsRules("[other=10]\n[other2=11]\n"); !errors.Is(err, ErrManagedConflict) {
		t.Fatalf("UpdateDevfsRules error = %v, want ErrManagedConflict", err)
	}
}
