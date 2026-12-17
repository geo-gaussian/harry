package build

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

func TestApplyChmodForms(t *testing.T) {
	cases := []struct {
		base  uint32
		isDir bool
		expr  string
		want  uint32
	}{
		{base: 0o644, expr: "", want: 0o644},
		{base: 0o644, expr: "644", want: 0o644},
		{base: 0o644, expr: "4755", want: 0o4755},
		{base: 0o644, expr: "u+x", want: 0o744},
		{base: 0o600, expr: "u=rwx,g=rx,o=", want: 0o750},
		{base: 0o644, expr: "+x", want: 0o755},
		{base: 0o644, expr: "a-w", want: 0o444},
		{base: 0o640, expr: "g=u", want: 0o660},
		{base: 0o244, expr: "u+r-w", want: 0o444},
		{base: 0o644, expr: "u+X", want: 0o644},
		{base: 0o755, expr: "u+X", want: 0o755},
		{base: 0o644, isDir: true, expr: "u+X", want: 0o744},
		{base: 0o755, expr: "u+s,g+s,o+t", want: 0o7755},
		{base: 0o600, expr: "u=,g+r", want: 0o040},
		{base: 0o644, expr: "u+rw,g+u", want: 0o664},
		{base: 0o644, expr: "o=g", want: 0o644},
	}
	for _, testCase := range cases {
		got, err := ApplyChmod(testCase.base, testCase.isDir, testCase.expr)
		if err != nil || got != testCase.want {
			t.Errorf("ApplyChmod(%o, dir=%v, %q) = %o, %v; want %o",
				testCase.base, testCase.isDir, testCase.expr, got, err, testCase.want)
		}
	}
	for _, expression := range []string{
		"12", "u", "u+", "u+x?", "u!r", ",u+x", "u+x,", "u+r,",
	} {
		if _, err := ApplyChmod(0o644, false, expression); err == nil {
			t.Errorf("ApplyChmod(%q) returned no error", expression)
		}
	}
}

func TestResolveOwnershipAndProfiles(t *testing.T) {
	passwd := []byte("root:x:0:0:root:/root:/bin/sh\napp:x:1000:1001::/app:/bin/sh\n")
	group := []byte("wheel:x:0:\nstaff:x:1000:\n")
	owner, err := resolveOwnership("", passwd, group)
	if err != nil || owner != nil {
		t.Fatalf("empty ownership = %v, %v", owner, err)
	}
	owner, err = resolveOwnership("1000", passwd, group)
	if err != nil || owner.UID != 1000 || owner.GID != 1000 {
		t.Errorf("numeric ownership = %+v, %v", owner, err)
	}
	owner, err = resolveOwnership("app", passwd, group)
	if err != nil || owner.UID != 1000 || owner.GID != 1001 {
		t.Errorf("named ownership = %+v, %v", owner, err)
	}
	owner, err = resolveOwnership("app:staff", passwd, group)
	if err != nil || owner.UID != 1000 || owner.GID != 1000 {
		t.Errorf("named group ownership = %+v, %v", owner, err)
	}
	if _, err := resolveOwnership("missing", passwd, group); err == nil ||
		!strings.Contains(err.Error(), "--chown") {
		t.Errorf("unknown ownership error = %v", err)
	}

	docker := effectiveProfile(jailfile.ModeDocker, jailfile.Profile{})
	if docker.Mode != jailfile.ModeDocker {
		t.Errorf("effective Docker profile = %+v", docker)
	}
	custom := effectiveProfile(jailfile.ModeBSD, jailfile.Profile{Mode: jailfile.ModeDocker})
	if custom.Mode != jailfile.ModeDocker {
		t.Errorf("provided profile was replaced: %+v", custom)
	}
	defaults := resolveBounds(ArchiveBounds{}, jailfile.ProfileFor(jailfile.ModeDocker))
	if defaults.MaxFiles != 100000 || defaults.MaxDepth != 64 {
		t.Errorf("default bounds = %+v", defaults)
	}
	strict := resolveBounds(ArchiveBounds{MaxFiles: 7, MaxDepth: 2, MaxArchiveBytes: 3, MaxDecompressedBytes: 4},
		jailfile.ProfileFor(jailfile.ModeBSD))
	if strict.MaxFiles != 7 || strict.MaxDepth != 2 || strict.MaxArchiveBytes != 3 ||
		strict.MaxDecompressedBytes != 4 {
		t.Errorf("override bounds = %+v", strict)
	}
}

func TestApplyFileMetadataProfilesAndFailures(t *testing.T) {
	var chownUID, chownGID int
	var chmodMode os.FileMode
	var chownPath, chmodPath, lchownPath string
	ops := defaultFileOps()
	ops.chown = func(path string, uid, gid int) error {
		chownPath, chownUID, chownGID = path, uid, gid
		return nil
	}
	ops.chmod = func(path string, mode os.FileMode) error {
		chmodPath, chmodMode = path, mode
		return nil
	}
	ops.lchown = func(path string, _, _ int) error { lchownPath = path; return nil }

	var warnings []string
	if err := applyFileMetadata(ops, "/file", false, false, 0o4755, Ownership{UID: 1, GID: 2},
		"", jailfile.ProfileFor(jailfile.ModeDocker), &warnings); err != nil {
		t.Fatalf("Docker metadata error: %v", err)
	}
	if chownPath != "/file" || chownUID != 1 || chownGID != 2 || chmodPath != "/file" ||
		chmodMode&os.ModeSetuid == 0 || len(warnings) != 0 {
		t.Errorf("Docker metadata = %s %d:%d %s %o warnings=%v",
			chownPath, chownUID, chownGID, chmodPath, chmodMode, warnings)
	}
	if err := applyFileMetadata(ops, "/file", false, false, 0o4755, Ownership{},
		"", jailfile.ProfileFor(jailfile.ModeBSD), &warnings); err != nil {
		t.Fatalf("BSD metadata error: %v", err)
	}
	if chmodMode&(os.ModeSetuid|os.ModeSetgid) != 0 || len(warnings) != 1 ||
		!strings.Contains(warnings[0], "stripped implicit") {
		t.Errorf("BSD metadata mode=%o warnings=%v", chmodMode, warnings)
	}
	warnings = nil
	if err := applyFileMetadata(ops, "/file", false, false, 0o644, Ownership{},
		"4755", jailfile.ProfileFor(jailfile.ModeBSD), &warnings); err != nil {
		t.Fatalf("BSD explicit chmod error: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "honoured explicit") ||
		chmodMode&os.ModeSetuid == 0 {
		t.Errorf("BSD explicit chmod warnings=%v mode=%o", warnings, chmodMode)
	}
	warnings = nil
	if err := applyFileMetadata(ops, "/file", false, false, 0o644, Ownership{},
		"4755", jailfile.ProfileFor(jailfile.ModeDocker), &warnings); err != nil {
		t.Fatalf("Docker chmod error: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("Docker chmod emitted warnings: %v", warnings)
	}
	if err := applyFileMetadata(ops, "/link", true, false, 0o777, Ownership{},
		"755", jailfile.ProfileFor(jailfile.ModeDocker), &warnings); err != nil {
		t.Fatalf("symlink metadata error: %v", err)
	}
	if lchownPath != "/link" {
		t.Errorf("symlink metadata did not use lchown: %q", lchownPath)
	}
	// A chmod error and ownership errors surface explicitly.
	badOps := defaultFileOps()
	badOps.chown = func(string, int, int) error { return errors.New("chown") }
	if err := applyFileMetadata(badOps, "/f", false, false, 0o644, Ownership{}, "", jailfile.Profile{}, nil); err == nil ||
		!strings.Contains(err.Error(), "chown") {
		t.Errorf("chown error = %v", err)
	}
	badOps = defaultFileOps()
	badOps.lchown = func(string, int, int) error { return errors.New("lchown") }
	if err := applyFileMetadata(badOps, "/l", true, false, 0o777, Ownership{}, "", jailfile.Profile{}, nil); err == nil ||
		!strings.Contains(err.Error(), "lchown") {
		t.Errorf("lchown error = %v", err)
	}
	badOps = defaultFileOps()
	badOps.chown = func(string, int, int) error { return nil }
	badOps.chmod = func(string, os.FileMode) error { return errors.New("chmod") }
	if err := applyFileMetadata(badOps, "/f", false, false, 0o644, Ownership{}, "", jailfile.Profile{}, nil); err == nil ||
		!strings.Contains(err.Error(), "chmod") {
		t.Errorf("chmod error = %v", err)
	}
	if err := applyFileMetadata(ops, "/f", false, false, 0o644, Ownership{}, "bad", jailfile.Profile{}, nil); err == nil {
		t.Errorf("invalid chmod accepted")
	}
	appendWarning(nil, "ignored %d", 1)
	mode := osFileMode(0o7755)
	if mode.Perm() != 0o755 || mode&os.ModeSetuid == 0 || mode&os.ModeSetgid == 0 || mode&os.ModeSticky == 0 {
		t.Errorf("osFileMode = %o", mode)
	}
}

func TestModifiersAdditionalReferenceCases(t *testing.T) {
	for _, testCase := range []struct {
		expr string
		want uint32
	}{
		{expr: "u=o", want: 0o040},
		{expr: "u=g", want: 0o440},
	} {
		got, err := ApplyChmod(0o640, false, testCase.expr)
		if err != nil || got != testCase.want {
			t.Errorf("ApplyChmod(%q) = %o, %v; want %o", testCase.expr, got, err, testCase.want)
		}
	}
}
