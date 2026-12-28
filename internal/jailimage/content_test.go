package jailimage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

type failingReader struct {
	failRead  bool
	failClose bool
}

func (f failingReader) Read([]byte) (int, error) {
	if f.failRead {
		return 0, errBoom
	}
	return 0, io.EOF
}

func (f failingReader) Close() error {
	if f.failClose {
		return errBoom
	}
	return nil
}

type fakeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (f fakeInfo) Mode() os.FileMode { return f.mode }
func (f fakeInfo) IsDir() bool       { return f.mode.IsDir() }

func writeFixtureFile(t *testing.T, root, relative, content string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(relative, "/")))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestCommitConfigChangesAndUserResolution(t *testing.T) {
	ctx := context.Background()
	fixture := newCommitFixture(t, nil)
	config, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{
		Env: map[string]string{"BASE": "1"},
	}, []string{
		"ENV APP=1", "LABEL tier=web", "WORKDIR /app", "EXPOSE 8080",
		`SHELL ["/bin/sh", "-c"]`, "MAINTAINER Team", `ENTRYPOINT ["/bin/sh"]`,
		`CMD ["-c", "true"]`, "VOLUME /data", "STOPSIGNAL SIGTERM",
		"HEALTHCHECK --interval=10s --timeout=2s CMD true",
	}, fixture.root)
	if err != nil {
		t.Fatalf("commitConfig error: %v", err)
	}
	if config.Env["BASE"] != "1" || config.Env["APP"] != "1" || config.Labels["tier"] != "web" ||
		config.WorkDir != "/app" || config.Expose[0] != "8080/tcp" || len(config.Shell) != 2 ||
		config.Maintainer != "Team" || config.Entrypoint == nil || config.Cmd == nil ||
		config.Volumes[0] != "/data" || config.StopSignal != "SIGTERM" ||
		config.Healthcheck == nil || config.Healthcheck.Interval != "10s" {
		t.Fatalf("config = %+v", config)
	}
	writeFixtureFile(t, fixture.root, "etc/passwd", "app:x:1000:1001::/home/app:/bin/sh\n", 0o644)
	writeFixtureFile(t, fixture.root, "etc/group", "staff:x:1001:\n", 0o644)
	config, err = fixture.ops.commitConfig(ctx, jail.ImageConfig{}, []string{"USER app"}, fixture.root)
	if err != nil || config.User != "app" || config.UserID == nil || *config.UserID != 1000 ||
		config.GroupID == nil || *config.GroupID != 1001 {
		t.Fatalf("named user config = %+v, %v", config, err)
	}

	invalidChanges := [][]string{
		{""}, {"ENV X=1\x01"}, {"RUN echo hi"}, {"COPY a /b"}, {"ENV"},
	}
	for _, changes := range invalidChanges {
		if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{}, changes, fixture.root); !errors.Is(
			err,
			ErrInvalidOptions,
		) {
			t.Errorf("changes %q error = %v", changes, err)
		}
	}
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{}, []string{"LABEL"}, fixture.root); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("invalid label error = %v", err)
	}
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{StopSignal: "TERM"}, nil, fixture.root); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("invalid base config error = %v", err)
	}
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{StopSignal: "TERM"},
		[]string{"LABEL a=b"}, fixture.root); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("compose error = %v", err)
	}
	fixture = newCommitFixture(t, nil)
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{User: "app"}, nil, fixture.root); err == nil ||
		!strings.Contains(err.Error(), "passwd") {
		t.Errorf("missing passwd error = %v", err)
	}
	writeFixtureFile(t, fixture.root, "etc/passwd", "app:x:1000:1001::/home/app:/bin/sh\n", 0o644)
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{User: "app"}, nil, fixture.root); err == nil ||
		!strings.Contains(err.Error(), "group") {
		t.Errorf("missing group error = %v", err)
	}
	writeFixtureFile(t, fixture.root, "etc/group", "other:x:1001:\n", 0o644)
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{User: "missing"}, nil, fixture.root); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("resolve user error = %v", err)
	}
	fixture.ops.readFile = func(string) ([]byte, error) { return nil, errBoom }
	if _, err := fixture.ops.commitConfig(ctx, jail.ImageConfig{User: "app"}, nil, fixture.root); !errors.Is(
		err,
		errBoom,
	) {
		t.Errorf("passwd read error = %v", err)
	}
}

func TestImportSummaryAndResolvedConfigValidation(t *testing.T) {
	config := jail.ImageConfig{StopSignal: "TERM"}
	if err := resolveChangeUser(&config, nil, nil); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("resolveChangeUser validation error = %v", err)
	}
	if got := importSummary(""); got != "IMPORT" {
		t.Errorf("default import summary = %q", got)
	}
	if got := importSummary("token: abc"); strings.Contains(got, "abc") || !strings.Contains(got, "token=***") {
		t.Errorf("redacted import summary = %q", got)
	}
	if got := importSummary(strings.Repeat("x", 600)); len(got) != 512 {
		t.Errorf("long import summary length = %d", len(got))
	}
}

func TestCommitTagAndSummaryHelpers(t *testing.T) {
	for _, testCase := range []struct {
		raw       string
		repo, tag string
		wantErr   bool
	}{
		{raw: "demo", repo: "demo", tag: "latest"},
		{raw: "team/app:v1", repo: "team/app", tag: "v1"},
		{raw: "freebsd:14.5", repo: "freebsd", tag: "14.5-RELEASE"},
		{raw: "", wantErr: true},
		{raw: "demo@sha256:abc", wantErr: true},
		{raw: "Bad Tag", wantErr: true},
	} {
		repo, tag, err := parseCommitTag(testCase.raw)
		if testCase.wantErr {
			if !errors.Is(err, ErrInvalidOptions) {
				t.Errorf("parseCommitTag(%q) error = %v", testCase.raw, err)
			}
			continue
		}
		if err != nil || repo != testCase.repo || tag != testCase.tag {
			t.Errorf("parseCommitTag(%q) = %q, %q, %v", testCase.raw, repo, tag, err)
		}
	}
	if got := commitSummary("demo", "", ""); got != "COMMIT demo" {
		t.Errorf("default summary = %q", got)
	}
	if got := commitSummary("demo", "Alice", "message"); got != "COMMIT message author: Alice" {
		t.Errorf("summary = %q", got)
	}
	if got := commitSummary("demo", "", "password=hunter2 https://u:p@host/x"); strings.Contains(got, "hunter2") ||
		strings.Contains(got, "u:p") || !strings.Contains(got, "password=***") || !strings.Contains(got, "https://***@") {
		t.Errorf("redacted summary = %q", got)
	}
	if got := commitSummary("demo", "", strings.Repeat("x", 600)); len(got) != 512 {
		t.Errorf("long summary length = %d", len(got))
	}
	if redactText("token: abc") != "token=***" {
		t.Errorf("redactText token = %q", redactText("token: abc"))
	}
}

func TestContentDigestBranches(t *testing.T) {
	fixture := newCommitFixture(t, nil)
	writeFixtureFile(t, fixture.root, "old", "content", 0o644)
	if err := os.MkdirAll(filepath.Join(fixture.root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old", filepath.Join(fixture.root, "link")); err != nil {
		t.Fatal(err)
	}
	changes := []DiffEntry{
		{Path: "/old", Kind: DiffAdded},
		{Path: "/dir", Kind: DiffChanged},
		{Path: "/link", Kind: DiffChanged},
		{Path: "/deleted", Kind: DiffDeleted},
	}
	digest, err := fixture.ops.changeDigest(changes, fixture.root)
	if err != nil || !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("changeDigest = %q, %v", digest, err)
	}
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/missing", Kind: DiffAdded}}, fixture.root); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("lstat error = %v", err)
	}
	oldReadLink := fixture.ops.readLink
	fixture.ops.readLink = func(string) (string, error) { return "", errBoom }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/link", Kind: DiffChanged}}, fixture.root); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("readlink error = %v", err)
	}
	fixture.ops.readLink = oldReadLink
	badRoot := t.TempDir()
	if err := os.Symlink("/etc/passwd", filepath.Join(badRoot, "abs")); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/abs", Kind: DiffAdded}}, badRoot); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("absolute symlink error = %v", err)
	}
	escapeRoot := t.TempDir()
	if err := os.Symlink("../outside", filepath.Join(escapeRoot, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/escape", Kind: DiffAdded}}, escapeRoot); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("escaping symlink error = %v", err)
	}
	fixture.ops.lstat = func(string) (os.FileInfo, error) { return fakeInfo{mode: os.ModeNamedPipe | 0o600}, nil }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/pipe", Kind: DiffAdded}}, t.TempDir()); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("special file error = %v", err)
	}
	fixture.ops.lstat = func(string) (os.FileInfo, error) { return nil, errBoom }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/x", Kind: DiffAdded}}, t.TempDir()); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("lstat injected error = %v", err)
	}
	fixture.ops.lstat = os.Lstat
	fixture.ops.open = func(string) (io.ReadCloser, error) { return nil, errBoom }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/old", Kind: DiffAdded}}, fixture.root); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("open error = %v", err)
	}
	fixture.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failRead: true}, nil }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/old", Kind: DiffAdded}}, fixture.root); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("read error = %v", err)
	}
	fixture.ops.open = func(string) (io.ReadCloser, error) { return failingReader{failClose: true}, nil }
	if _, err := fixture.ops.changeDigest([]DiffEntry{{Path: "/old", Kind: DiffAdded}}, fixture.root); !errors.Is(
		err,
		ErrSourceUnavailable,
	) {
		t.Errorf("close error = %v", err)
	}
	if mode := unixMode(os.ModeSetuid | os.ModeSetgid | os.ModeSticky | 0o755); mode != 0o7755 {
		t.Errorf("unixMode = %o", mode)
	}
	for _, testCase := range []struct {
		target string
		valid  bool
	}{
		{"", false}, {"/abs", false}, {"../outside", false}, {"target", true},
		{"sub/target", true}, {"sub/../../outside", false},
	} {
		err := validateCommitLink("/root/x/link", testCase.target, "/root/x")
		if (err == nil) != testCase.valid {
			t.Errorf("validateCommitLink(%q) error = %v", testCase.target, err)
		}
	}
	if !containsControl("a\nb") || containsControl("abc") {
		t.Error("containsControl mismatch")
	}
}
