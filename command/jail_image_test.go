package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailimage"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type stubCommitService struct {
	record  jail.Image
	err     error
	options jailimage.CommitOptions
	calls   int
}

func (s *stubCommitService) Commit(_ context.Context, options jailimage.CommitOptions) (jail.Image, error) {
	s.calls++
	s.options = options
	return s.record, s.err
}

type stubDiffService struct {
	entries []jailimage.DiffEntry
	err     error
	ref     string
	calls   int
}

func (s *stubDiffService) Diff(_ context.Context, jailID string) ([]jailimage.DiffEntry, error) {
	s.calls++
	s.ref = jailID
	return append([]jailimage.DiffEntry(nil), s.entries...), s.err
}

func resetJailImageCommands(t *testing.T) {
	t.Helper()
	oldCommit, oldDiff := commitFactory, diffFactory
	t.Cleanup(func() {
		commitFactory, diffFactory = oldCommit, oldDiff
		for _, command := range []*cobra.Command{commitCommand, jailCommitCommand, diffCommand, jailDiffCommand} {
			command.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed {
					_ = command.Flags().Set(flag.Name, flag.DefValue)
					flag.Changed = false
				}
			})
			command.SetOut(&bytes.Buffer{})
			command.SetErr(nil)
		}
	})
	for _, command := range []*cobra.Command{commitCommand, jailCommitCommand, diffCommand, jailDiffCommand} {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			if flag.Changed {
				_ = command.Flags().Set(flag.Name, flag.DefValue)
				flag.Changed = false
			}
		})
		command.SetOut(&bytes.Buffer{})
	}
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return &stubCommitService{}, jailimage.CommitOptions{DatasetRoot: "tank/harry"}, nil
	}
	diffFactory = func() (diffService, error) { return &stubDiffService{}, nil }
}

func TestCommitAndDiffRegistrationAndFlags(t *testing.T) {
	for _, command := range []*cobra.Command{commitCommand, jailCommitCommand} {
		for _, flag := range []string{"author", "change", "message", "pause"} {
			if !hasFlag(command, flag) {
				t.Errorf("%s missing --%s", command.Name(), flag)
			}
		}
	}
	for _, command := range []*cobra.Command{diffCommand, jailDiffCommand} {
		if !hasFlag(command, "format") {
			t.Errorf("%s missing --format", command.Name())
		}
	}
	if !mutatingCommands["commit"] {
		t.Error("commit is not marked as mutating")
	}
}

func TestCommitHandlerPassesOptionsAndPrintsIdentity(t *testing.T) {
	resetJailImageCommands(t)
	service := &stubCommitService{record: jail.Image{Identity: "demo:latest@sha256:abc"}}
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return service, jailimage.CommitOptions{DatasetRoot: "tank/harry"}, nil
	}
	for flag, value := range map[string]string{
		"author": "Alice", "message": "release", "change": "ENV A=1,LABEL x=y", "pause": "false",
	} {
		if err := commitCommand.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	out := &bytes.Buffer{}
	commitCommand.SetOut(out)
	if err := runCommit(commitCommand, []string{"web", "demo:latest"}); err != nil {
		t.Fatalf("runCommit error: %v", err)
	}
	if out.String() != "demo:latest@sha256:abc\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if service.calls != 1 || service.options.Jail != "web" || service.options.Tag != "demo:latest" ||
		service.options.Author != "Alice" || service.options.Message != "release" ||
		strings.Join(service.options.Changes, ",") != "ENV A=1,LABEL x=y" ||
		service.options.Pause || service.options.DatasetRoot != "tank/harry" {
		t.Errorf("commit options = %+v", service.options)
	}
	// Default target is left empty and default pause remains true.
	resetJailImageCommands(t)
	service = &stubCommitService{record: jail.Image{Identity: "web:latest@sha256:abc"}}
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return service, jailimage.CommitOptions{DatasetRoot: "tank/harry"}, nil
	}
	if err := runCommit(jailCommitCommand, []string{"web"}); err != nil {
		t.Fatalf("runCommit default error: %v", err)
	}
	if service.options.Tag != "" || !service.options.Pause {
		t.Errorf("default commit options = %+v", service.options)
	}
}

func TestCommitValidationsAndErrors(t *testing.T) {
	resetJailImageCommands(t)
	if err := runCommit(commitCommand, nil); err == nil {
		t.Fatal("runCommit accepted no args")
	}
	if err := runCommit(commitCommand, []string{"a", "b", "c"}); err == nil {
		t.Fatal("runCommit accepted three args")
	}
	custom := &cobra.Command{Use: "commit"}
	custom.Flags().Bool("extra", false, "")
	_ = custom.Flags().Set("extra", "true")
	if err := rejectCommitFlags(custom); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("rejectCommitFlags error = %v", err)
	}
	if err := runCommit(custom, []string{"web"}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("runCommit unsupported flag error = %v", err)
	}
	boom := errors.New("boom")
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return nil, jailimage.CommitOptions{}, boom
	}
	if err := runCommit(commitCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetJailImageCommands(t)
	service := &stubCommitService{err: boom}
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return service, jailimage.CommitOptions{}, nil
	}
	if err := runCommit(commitCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetJailImageCommands(t)
	service = &stubCommitService{record: jail.Image{Identity: "demo:latest@sha256:abc"}}
	commitFactory = func() (commitService, jailimage.CommitOptions, error) {
		return service, jailimage.CommitOptions{}, nil
	}
	commitCommand.SetOut(failingWriter{})
	if err := runCommit(commitCommand, []string{"web"}); err == nil {
		t.Fatal("write failure returned no error")
	}
}

func TestDiffHandlerFormatsAndErrors(t *testing.T) {
	resetJailImageCommands(t)
	service := &stubDiffService{entries: []jailimage.DiffEntry{
		{Path: "/added", Kind: jailimage.DiffAdded},
		{Path: "/changed", Kind: jailimage.DiffChanged},
	}}
	diffFactory = func() (diffService, error) { return service, nil }
	out := &bytes.Buffer{}
	diffCommand.SetOut(out)
	if err := runDiff(diffCommand, []string{"web"}); err != nil {
		t.Fatalf("runDiff error: %v", err)
	}
	if !strings.Contains(out.String(), "PATH") || !strings.Contains(out.String(), "KIND") ||
		!strings.Contains(out.String(), "/added") || !strings.Contains(out.String(), "added") {
		t.Errorf("diff table = %q", out.String())
	}
	out.Reset()
	if err := diffCommand.Flags().Set("format", "json"); err != nil {
		t.Fatal(err)
	}
	if err := runDiff(diffCommand, []string{"web"}); err != nil {
		t.Fatalf("runDiff json error: %v", err)
	}
	if !strings.Contains(out.String(), `"path":"/added"`) || !strings.Contains(out.String(), `"kind":"changed"`) {
		t.Errorf("json output = %q", out.String())
	}
	out.Reset()
	if err := diffCommand.Flags().Set("format", "{{.path}}"); err != nil {
		t.Fatal(err)
	}
	if err := runDiff(diffCommand, []string{"web"}); err != nil || out.String() != "/added\n/changed\n" {
		t.Fatalf("template err=%v out=%q", err, out.String())
	}
	if service.calls != 3 || service.ref != "web" {
		t.Errorf("service calls=%d ref=%q", service.calls, service.ref)
	}
	if cols := diffColumns(); len(cols) != 2 || cols[0].Header != "PATH" || cols[1].Header != "KIND" {
		t.Errorf("diffColumns = %+v", cols)
	}

	resetJailImageCommands(t)
	if err := runDiff(diffCommand, nil); err == nil {
		t.Fatal("runDiff accepted no args")
	}
	if err := runDiff(diffCommand, []string{"a", "b"}); err == nil {
		t.Fatal("runDiff accepted two args")
	}
	custom := &cobra.Command{Use: "diff"}
	custom.Flags().Bool("extra", false, "")
	_ = custom.Flags().Set("extra", "true")
	if err := rejectDiffFlags(custom); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("rejectDiffFlags error = %v", err)
	}
	if err := runDiff(custom, []string{"web"}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("runDiff unsupported flag error = %v", err)
	}
	if err := diffCommand.Flags().Set("format", "{{"); err != nil {
		t.Fatal(err)
	}
	if err := runDiff(diffCommand, []string{"web"}); err == nil {
		t.Fatal("invalid format succeeded")
	}
	resetJailImageCommands(t)
	boom := errors.New("boom")
	diffFactory = func() (diffService, error) { return nil, boom }
	if err := runDiff(diffCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("factory error = %v", err)
	}
	resetJailImageCommands(t)
	diffFactory = func() (diffService, error) { return &stubDiffService{err: boom}, nil }
	if err := runDiff(diffCommand, []string{"web"}); !errors.Is(err, boom) {
		t.Fatalf("service error = %v", err)
	}
	resetJailImageCommands(t)
	diffFactory = func() (diffService, error) {
		return &stubDiffService{entries: []jailimage.DiffEntry{{Path: "/x", Kind: "added"}}}, nil
	}
	diffCommand.SetOut(failingWriter{})
	if err := runDiff(diffCommand, []string{"web"}); err == nil {
		t.Fatal("diff write failure returned no error")
	}
}

func TestJailImageFactories(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, options, err := commitFactory()
	if err != nil || service == nil || options.DatasetRoot != "zroot/harry" {
		t.Fatalf("commitFactory = %v, %+v, %v", service, options, err)
	}
	diffService, err := diffFactory()
	if err != nil || diffService == nil {
		t.Fatalf("diffFactory = %v, %v", diffService, err)
	}
	viper.Set("zfs.enabled", "invalid")
	if _, _, err := commitFactory(); err == nil {
		t.Fatal("commitFactory accepted invalid config")
	}
	if _, err := diffFactory(); err == nil {
		t.Fatal("diffFactory accepted invalid config")
	}
}

func TestJailImageFactoriesReportHelperErrors(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	oldClient, oldRemote, oldService := newHelperClient, newJailImageRemote, newJailImageService
	t.Cleanup(func() {
		newHelperClient, newJailImageRemote, newJailImageService = oldClient, oldRemote, oldService
	})
	boom := errors.New("helper")
	checkAll := func(t *testing.T) {
		t.Helper()
		if _, _, err := commitFactory(); !errors.Is(err, boom) {
			t.Errorf("commitFactory error = %v", err)
		}
		if _, err := diffFactory(); !errors.Is(err, boom) {
			t.Errorf("diffFactory error = %v", err)
		}
		if _, err := exportFactory(); !errors.Is(err, boom) {
			t.Errorf("exportFactory error = %v", err)
		}
		if _, _, err := importFactory(); !errors.Is(err, boom) {
			t.Errorf("importFactory error = %v", err)
		}
	}
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	checkAll(t)
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newJailImageRemote = func(*helper.Client) (jailimage.HelperRemote, error) {
		return nil, boom
	}
	checkAll(t)
	newJailImageRemote = oldRemote
	newJailImageService = func(state.Store, jailimage.HelperRemote) (jailimage.Service, error) {
		return nil, boom
	}
	checkAll(t)
}
