package zfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/runner"
)

func TestDiffBuildsArgumentsAndParsesFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "synthetic", "zfs-diff.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	fake := runner.NewFake(runner.Response{Stdout: data})
	paths, err := New(fake).Diff(context.Background(), "pool/base@base", "pool/build/id")
	if err != nil {
		t.Fatalf("Diff error: %v", err)
	}
	want := []string{"/mnt/layer/created", "/mnt/layer/deleted", "/mnt/layer/modified",
		"/mnt/layer/file name", "/mnt/layer/old", "/mnt/layer/new", "/mnt/layer/linked"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("Diff paths = %#v, want %#v", paths, want)
	}
	if calls := fake.Calls(); len(calls) != 1 ||
		strings.Join(calls[0].Args, " ") != "diff -H pool/base@base pool/build/id" {
		t.Fatalf("Diff calls = %+v", calls)
	}
}
func TestDiffEntriesReportsTypedChanges(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "zfs", "synthetic", "zfs-diff.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	fake := runner.NewFake(runner.Response{Stdout: data})
	entries, err := New(fake).DiffEntries(context.Background(), "pool/base@base", "pool/build/id")
	if err != nil {
		t.Fatalf("DiffEntries error: %v", err)
	}
	want := []DiffEntry{
		{Path: "/mnt/layer/created", Kind: "added"},
		{Path: "/mnt/layer/deleted", Kind: "deleted"},
		{Path: "/mnt/layer/modified", Kind: "changed"},
		{Path: "/mnt/layer/file name", Kind: "changed"},
		{Path: "/mnt/layer/old", Kind: "deleted"},
		{Path: "/mnt/layer/new", Kind: "added"},
		{Path: "/mnt/layer/linked", Kind: "changed"},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("DiffEntries = %#v, want %#v", entries, want)
	}
	fake = runner.NewFake(fakeResponse("dataset does not exist\n"))
	if _, err := New(fake).DiffEntries(context.Background(), "pool/base@base", "pool/id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DiffEntries error = %v, want ErrNotFound", err)
	}
}

func TestDiffReportsRunFailure(t *testing.T) {
	fake := runner.NewFake(fakeResponse("dataset does not exist\n"))
	_, err := New(fake).Diff(context.Background(), "pool/base@base", "pool/build/id")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Diff error = %v, want ErrNotFound", err)
	}
	boom := errors.New("exec failed")
	fake = runner.NewFake(runner.Response{Err: boom})
	_, err = New(fake).Diff(context.Background(), "pool/base@base", "pool/build/id")
	if !errors.Is(err, boom) {
		t.Fatalf("Diff error = %v, want %v", err, boom)
	}
}

func TestParseDiffRejectsMalformedOutput(t *testing.T) {
	for _, output := range []string{
		"M", "X\t/path", "M\t/path\\04", "M\t/path\\008x", "R\t/old", "R\t/old\t/new\\04",
	} {
		if _, err := parseDiff([]byte(output)); err == nil {
			t.Fatalf("parseDiff(%q) returned no error", output)
		}
	}
	paths, err := parseDiff([]byte("M\t/path\\0134\\0040caf\\0303\\0251\n\n"))
	if err != nil || len(paths) != 1 || paths[0] != "/path\\ café" {
		t.Fatalf("parseDiff escaped path = %#v, %v", paths, err)
	}
}
