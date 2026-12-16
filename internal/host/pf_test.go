package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdatePFConfCreatesAndMaintainsTheBlock(t *testing.T) {
	updated, changed, err := UpdatePFConf("", "harry-potter")
	if err != nil {
		t.Fatalf("UpdatePFConf error: %v", err)
	}
	if !changed {
		t.Fatal("UpdatePFConf reported no change for an empty file")
	}
	want := ManagedBegin + "\n" +
		"rdr-anchor \"harry-potter/*\"\n" +
		"anchor \"harry-potter/*\"\n" +
		ManagedEnd + "\n"
	if updated != want {
		t.Errorf("UpdatePFConf =\n%s\nwant\n%s", updated, want)
	}

	same, changed, err := UpdatePFConf(updated, "harry-potter")
	if err != nil {
		t.Fatalf("UpdatePFConf idempotent error: %v", err)
	}
	if changed || same != updated {
		t.Errorf("UpdatePFConf was not idempotent: changed=%v\n%s", changed, same)
	}

	operator := "# operator config\nset skip on lo0\n\npass in all\n"
	updated, changed, err = UpdatePFConf(operator, "harry-potter")
	if err != nil {
		t.Fatalf("UpdatePFConf operator error: %v", err)
	}
	if !changed {
		t.Fatal("UpdatePFConf reported no change for operator config")
	}
	if !strings.HasPrefix(updated, "# operator config\nset skip on lo0\n\n"+ManagedBegin+"\n") {
		t.Errorf("UpdatePFConf did not preserve and place the block:\n%s", updated)
	}
	if !strings.HasSuffix(updated, ManagedEnd+"\npass in all\n") {
		t.Errorf("UpdatePFConf did not keep the filter rule after the block:\n%s", updated)
	}

	commentsOnly := "# comment\nset limit states 100\n"
	updated, changed, err = UpdatePFConf(commentsOnly, "harry-potter")
	if err != nil || !changed {
		t.Fatalf("UpdatePFConf comments-only = %q, %v, %v", updated, changed, err)
	}
	if !strings.HasPrefix(updated, commentsOnly+"\n"+ManagedBegin+"\n") {
		t.Errorf("UpdatePFConf did not append after options:\n%s", updated)
	}

	// Exact anchor lines outside the managed block are accepted when both are
	// present, including with trailing comments.
	existing := "# keep\n" + "rdr-anchor \"harry-potter/*\" # translation\n" +
		"anchor \"harry-potter/*\"\n"
	unchanged, changed, err := UpdatePFConf(existing, "harry-potter")
	if err != nil {
		t.Fatalf("UpdatePFConf existing anchors error: %v", err)
	}
	if changed || unchanged != existing {
		t.Errorf("UpdatePFConf changed existing anchors:\n%s", unchanged)
	}
}

func TestUpdatePFConfRejectsConflicts(t *testing.T) {
	cases := []struct {
		name    string
		content string
		anchor  string
	}{
		{name: "invalid empty anchor", content: "", anchor: ""},
		{name: "invalid anchor space", content: "", anchor: "bad anchor"},
		{name: "invalid anchor quote", content: "", anchor: `bad"anchor`},
		{name: "invalid anchor hash", content: "", anchor: "bad#anchor"},
		{name: "partial rdr anchor", content: "rdr-anchor \"harry-potter/*\"\npass all\n", anchor: "harry-potter"},
		{name: "partial filter anchor", content: "anchor \"harry-potter/*\"\npass all\n", anchor: "harry-potter"},
		{
			name: "duplicate rdr anchor",
			content: "rdr-anchor \"harry-potter/*\"\n" + "rdr-anchor \"harry-potter/*\"\n" +
				"anchor \"harry-potter/*\"\n",
			anchor: "harry-potter",
		},
		{
			name: "anchor outside block",
			content: ManagedBegin + "\n" + "rdr-anchor \"harry-potter/*\"\nanchor \"harry-potter/*\"\n" +
				ManagedEnd + "\nanchor \"harry-potter/*\"\n",
			anchor: "harry-potter",
		},
		{name: "duplicate begin", content: ManagedBegin + "\n" + ManagedBegin + "\n" + ManagedEnd + "\n", anchor: "harry-potter"},
		{name: "duplicate end", content: ManagedBegin + "\n" + ManagedEnd + "\n" + ManagedEnd + "\n", anchor: "harry-potter"},
		{name: "reversed markers", content: ManagedEnd + "\n" + ManagedBegin + "\n", anchor: "harry-potter"},
		{name: "orphan begin", content: ManagedBegin + "\n", anchor: "harry-potter"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, _, err := UpdatePFConf(testCase.content, testCase.anchor)
			if !errors.Is(err, ErrManagedConflict) && !strings.Contains(err.Error(), "invalid pf anchor") {
				t.Fatalf("UpdatePFConf error = %v", err)
			}
		})
	}
}

func TestUpdatePFConfReplacesTheBlockAndFindsEveryFilterKeyword(t *testing.T) {
	stale := "# keep\n" + ManagedBegin + "\n" + "rdr-anchor \"harry-potter/*\"\n" + ManagedEnd + "\npass all\n"
	updated, changed, err := UpdatePFConf(stale, "harry-potter")
	if err != nil {
		t.Fatalf("UpdatePFConf error: %v", err)
	}
	if !changed || !strings.Contains(updated, "anchor \"harry-potter/*\"\n"+ManagedEnd) {
		t.Errorf("UpdatePFConf did not replace the stale block:\n%s", updated)
	}

	for _, keyword := range []string{"block in", "pass in", "match all", "anchor \"other/*\"", "antispoof for em0"} {
		content := "set skip on lo0\n" + keyword + "\n"
		updated, changed, err := UpdatePFConf(content, "harry-potter")
		if err != nil || !changed {
			t.Fatalf("UpdatePFConf(%q) = %v, %v", keyword, changed, err)
		}
		if !strings.Contains(updated, ManagedEnd+"\n"+keyword+"\n") {
			t.Errorf("filter keyword %q was not kept after the block:\n%s", keyword, updated)
		}
	}
}

func TestPFConfPlanValidateAndReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pf.conf")
	files := OSFileWriter{}
	config := &stubPFConfig{}
	manager := NewPFConf(files, config)
	ctx := context.Background()

	block, action, err := manager.Plan(path)
	if err != nil {
		t.Fatalf("Plan missing error: %v", err)
	}
	if action != ActionCreate || block.BackupPath != path+BackupSuffix {
		t.Errorf("Plan missing = %+v, action %q", block, action)
	}
	if err := files.WriteAtomic(path, []byte("pass all\n"), 0o644); err != nil {
		t.Fatalf("write operator file: %v", err)
	}
	block, action, err = manager.Plan(path)
	if err != nil || action != ActionUpdate {
		t.Fatalf("Plan update = %+v, %q, %v", block, action, err)
	}
	if err := files.WriteAtomic(path, block.Content, 0o644); err != nil {
		t.Fatalf("write planned file: %v", err)
	}
	block, action, err = manager.Plan(path)
	if err != nil || action != ActionUnchanged {
		t.Fatalf("Plan unchanged = %+v, %q, %v", block, action, err)
	}

	if err := manager.Validate(ctx, path); err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if err := manager.Reload(ctx, path); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	if strings.Join(config.validated, ",") != path || strings.Join(config.reloaded, ",") != path {
		t.Errorf("validated/reloaded = %v/%v", config.validated, config.reloaded)
	}

	config.validateErr = errors.New("invalid")
	config.reloadErr = errors.New("reload failed")
	if err := manager.Validate(ctx, path); !errors.Is(err, config.validateErr) {
		t.Errorf("Validate error = %v", err)
	}
	if err := manager.Reload(ctx, path); !errors.Is(err, config.reloadErr) {
		t.Errorf("Reload error = %v", err)
	}

	if _, _, err := manager.Plan(dir); err == nil {
		t.Error("Plan returned no error for an unreadable path")
	}
	if err := os.WriteFile(path, []byte("rdr-anchor \"harry-potter/*\"\n"), 0o644); err != nil {
		t.Fatalf("write conflict: %v", err)
	}
	if _, _, err := manager.Plan(path); !errors.Is(err, ErrManagedConflict) {
		t.Errorf("Plan conflict error = %v, want ErrManagedConflict", err)
	}
}
