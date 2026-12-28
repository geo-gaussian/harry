package jailimage

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestNewAndDiffReportsFilteredSortedEntries(t *testing.T) {
	fixture := newCommitFixture(t, nil)
	service := New(fixture.store, fixture.datasets, fixture.jails)
	if service == nil || service.store != fixture.store {
		t.Fatal("New did not configure the operations")
	}
	reader, err := service.open(fixture.root)
	if err != nil {
		t.Fatalf("default open error: %v", err)
	}
	_ = reader.Close()
	if NewService(fixture.store, fixture.datasets, fixture.jails) == nil {
		t.Fatal("NewService returned nil")
	}
	fixture = newCommitFixture(t, func(f *commitFixture) {
		f.record.Mounts = []jail.Mount{{
			Destination: "/data", Type: jail.MountTypeVolume, VolumeName: "data", Origin: jail.MountOriginExplicit,
		}}
		if err := f.store.SaveJails(context.Background(), state.JailsFile{
			SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record},
		}); err != nil {
			t.Fatal(err)
		}
		f.setDiff(
			zfs.DiffEntry{Path: f.diffPath("/zeta"), Kind: DiffChanged},
			zfs.DiffEntry{Path: f.diffPath("/alpha"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/alpha"), Kind: DiffChanged},
			zfs.DiffEntry{Path: f.diffPath("/alpha"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/deleted"), Kind: DiffDeleted},
			zfs.DiffEntry{Path: f.diffPath("/data/file"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.diffPath("/dev/null"), Kind: DiffChanged},
			zfs.DiffEntry{Path: f.diffPath("/proc/cpuinfo"), Kind: DiffAdded},
			zfs.DiffEntry{Path: f.root, Kind: DiffChanged},
		)
	})
	entries, err := fixture.ops.Diff(context.Background(), "demo")
	if err != nil {
		t.Fatalf("Diff error: %v", err)
	}
	want := []DiffEntry{
		{Path: "/alpha", Kind: DiffAdded}, {Path: "/alpha", Kind: DiffChanged},
		{Path: "/deleted", Kind: DiffDeleted}, {Path: "/zeta", Kind: DiffChanged},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("Diff = %+v, want %+v", entries, want)
	}
}

func TestDiffAndBaseErrors(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	fixture := newCommitFixture(t, nil)
	if _, err := fixture.ops.Diff(cancelled, "demo"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled error = %v", err)
	}
	if _, err := fixture.ops.Diff(ctx, " "); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("blank ref error = %v", err)
	}
	if _, err := fixture.ops.Diff(ctx, "missing"); !errors.Is(err, ErrJailNotFound) {
		t.Errorf("missing jail error = %v", err)
	}
	ambiguous := newCommitFixture(t, nil)
	ambiguous.store.loadJailsFile = &state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{ambiguous.record, ambiguous.record},
	}
	if _, err := ambiguous.ops.Diff(ctx, "demo"); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("ambiguous error = %v", err)
	}

	errorCases := []struct {
		name      string
		configure func(*commitFixture)
		want      error
	}{
		{"jail load", func(f *commitFixture) { f.store.loadJailsErr = errBoom }, errBoom},
		{"image load", func(f *commitFixture) { f.store.loadImagesErr = errBoom }, errBoom},
		{"snapshot check", func(f *commitFixture) { f.datasets.snapshotExistsErr = errBoom }, errBoom},
		{"missing snapshot", func(f *commitFixture) {
			delete(f.datasets.snapshots, f.base.Dataset+"@"+f.base.Snapshot)
		}, ErrSourceUnavailable},
		{"dataset check", func(f *commitFixture) { f.datasets.existsErr = errBoom }, errBoom},
		{"missing dataset", func(f *commitFixture) { delete(f.datasets.datasets, f.record.Dataset) }, ErrSourceUnavailable},
		{"mountpoint get", func(f *commitFixture) {
			f.datasets.getErrAt, f.datasets.getErr = "mountpoint", errBoom
		}, errBoom},
		{"invalid mountpoint", func(f *commitFixture) {
			f.datasets.mountpoints[f.record.Dataset] = "relative"
		}, ErrSourceUnavailable},
		{"diff failure", func(f *commitFixture) { f.datasets.diffErr = errBoom }, errBoom},
		{"diff missing", func(f *commitFixture) { f.datasets.diffErr = zfs.ErrNotFound }, ErrSourceUnavailable},
		{"outside path", func(f *commitFixture) {
			f.setDiff(zfs.DiffEntry{Path: "/elsewhere/file", Kind: DiffAdded})
		}, ErrSourceUnavailable},
		{"escape path", func(f *commitFixture) {
			f.setDiff(zfs.DiffEntry{Path: f.root + "/../escape", Kind: DiffAdded})
		}, ErrSourceUnavailable},
		{"unknown kind", func(f *commitFixture) {
			f.setDiff(zfs.DiffEntry{Path: f.diffPath("/x"), Kind: "renamed"})
		}, ErrSourceUnavailable},
	}
	for _, testCase := range errorCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCommitFixture(t, testCase.configure)
			if _, err := fixture.ops.Diff(ctx, "demo"); !errors.Is(err, testCase.want) {
				t.Fatalf("Diff error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestBaseReferenceFormsAndErrors(t *testing.T) {
	ctx := context.Background()
	for _, withDigest := range []bool{false, true} {
		fixture := newCommitFixture(t, func(f *commitFixture) {
			f.record.Image = jail.ImageRef{Repository: f.base.Repository, Tag: f.base.Tag}
			if withDigest {
				f.record.Image.Digest = f.base.Digest
			}
			if err := f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion,
				Jails: []jail.Jail{f.record}}); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := fixture.ops.Diff(ctx, "demo"); err != nil {
			t.Errorf("digest=%v Diff error = %v", withDigest, err)
		}
	}
	baseErrors := []struct {
		name      string
		configure func(*commitFixture)
	}{
		{"no ref", func(f *commitFixture) {
			f.record.Image = jail.ImageRef{}
			_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
		}},
		{"missing image", func(f *commitFixture) {
			f.record.Image.Identity = "missing:latest"
			_ = f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion, Jails: []jail.Jail{f.record}})
		}},
		{"no dataset", func(f *commitFixture) {
			base := f.base
			base.Dataset, base.Snapshot = "", ""
			if err := f.store.SaveImages(ctx, state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
				Images: []jail.Image{base}}); err != nil {
				t.Fatal(err)
			}
		}},
		{"no digest", func(f *commitFixture) {
			base := f.base
			base.Digest, base.Identity = "", "freebsd:14.5-RELEASE"
			if err := f.store.SaveImages(ctx, state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion,
				Images: []jail.Image{base}}); err != nil {
				t.Fatal(err)
			}
			f.record.Image = jail.ImageRef{Repository: "freebsd", Tag: "14.5-RELEASE"}
			if err := f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion,
				Jails: []jail.Jail{f.record}}); err != nil {
				t.Fatal(err)
			}
		}},
		{"no jail dataset", func(f *commitFixture) {
			f.record.Dataset = ""
			if err := f.store.SaveJails(ctx, state.JailsFile{SchemaVersion: state.JailsSchemaVersion,
				Jails: []jail.Jail{f.record}}); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, testCase := range baseErrors {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCommitFixture(t, testCase.configure)
			if _, err := fixture.ops.Diff(ctx, "demo"); !errors.Is(err, ErrSourceUnavailable) {
				t.Fatalf("Diff error = %v, want ErrSourceUnavailable", err)
			}
		})
	}
}

func TestPathHelpersAndJailRoot(t *testing.T) {
	root := "/tank/jails/demo"
	cases := []struct {
		mount, raw, want string
	}{
		{root, root + "/a/b", "/a/b"}, {root, root, ""}, {root, root + "/..", ""},
		{"", "/a/b", "/a/b"}, {root, "relative/path", "/relative/path"}, {root, root + "/.", ""},
	}
	for _, testCase := range cases {
		got, err := relativeJailPath(testCase.mount, testCase.raw)
		if testCase.want == "" && testCase.raw == root+"/.." {
			if err == nil {
				t.Errorf("relativeJailPath(%q) = %q, want escape error", testCase.raw, got)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("relativeJailPath(%q, %q) = %q, %v; want %q", testCase.mount, testCase.raw, got, err, testCase.want)
		}
	}
	if _, err := relativeJailPath(root, "/other/path"); err == nil {
		t.Error("outside path accepted")
	}
	mounts := []jail.Mount{{Destination: "/data"}, {Destination: "/"}}
	for value, want := range map[string]bool{
		"/dev": true, "/dev/null": true, "/proc/x": true, "/data": true,
		"/database": false, "/etc": false,
	} {
		if got := excludedJailPath(value, mounts); got != want {
			t.Errorf("excludedJailPath(%q) = %v, want %v", value, got, want)
		}
	}
	fixture := newCommitFixture(t, nil)
	rootValue, err := fixture.ops.jailRoot(context.Background(), fixture.record)
	if err != nil || rootValue != filepath.Clean(fixture.root) {
		t.Fatalf("jailRoot = %q, %v", rootValue, err)
	}
	jailRootErrors := []struct {
		name      string
		configure func(*commitFixture)
		want      error
	}{
		{"mounted error", func(f *commitFixture) { f.datasets.getErrAt, f.datasets.getErr = "mounted", errBoom }, errBoom},
		{"not mounted", func(f *commitFixture) { f.datasets.mounted[f.record.Dataset] = "no" }, ErrSourceUnavailable},
		{
			"mountpoint error",
			func(f *commitFixture) { f.datasets.getErrAt, f.datasets.getErr = "mountpoint", errBoom },
			errBoom,
		},
		{
			"unusable mountpoint",
			func(f *commitFixture) { f.datasets.mountpoints[f.record.Dataset] = "none" },
			ErrSourceUnavailable,
		},
	}
	for _, testCase := range jailRootErrors {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCommitFixture(t, testCase.configure)
			if _, err := fixture.ops.jailRoot(context.Background(), fixture.record); !errors.Is(err, testCase.want) {
				t.Errorf("jailRoot error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestDiffEntryKindNormalization(t *testing.T) {
	for _, kind := range []string{DiffAdded, DiffChanged, DiffDeleted} {
		if got, err := normalizeDiffKind(kind); err != nil || got != kind {
			t.Errorf("normalizeDiffKind(%q) = %q, %v", kind, got, err)
		}
	}
	if _, err := normalizeDiffKind("other"); !errors.Is(err, ErrSourceUnavailable) ||
		!strings.Contains(err.Error(), "other") {
		t.Errorf("unknown kind error = %v", err)
	}
}
