package image

import (
	"errors"
	"testing"
)

func TestArchiveURL(t *testing.T) {
	cases := []struct {
		name    string
		base    string
		release string
		arch    string
		want    string
	}{
		{
			name: "amd64", base: "https://download.freebsd.org/releases",
			release: "14.5-RELEASE", arch: "amd64",
			want: "https://download.freebsd.org/releases/amd64/amd64/14.5-RELEASE/base.txz",
		},
		{
			name: "arm64", base: "https://download.freebsd.org/releases/",
			release: "14.5-RELEASE", arch: "arm64",
			want: "https://download.freebsd.org/releases/arm64/aarch64/14.5-RELEASE/base.txz",
		},
		{
			name: "custom mirror path", base: "https://mirror.example.com/freebsd",
			release: "14.5-RELEASE", arch: "amd64",
			want: "https://mirror.example.com/freebsd/amd64/amd64/14.5-RELEASE/base.txz",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ArchiveURL(testCase.base, testCase.release, testCase.arch)
			if err != nil {
				t.Fatalf("ArchiveURL error: %v", err)
			}
			if got != testCase.want {
				t.Errorf("ArchiveURL = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestManifestURL(t *testing.T) {
	got, err := ManifestURL("https://download.freebsd.org/releases/", "14.5-RELEASE", "arm64")
	if err != nil {
		t.Fatalf("ManifestURL error: %v", err)
	}
	want := "https://download.freebsd.org/releases/arm64/aarch64/14.5-RELEASE/MANIFEST"
	if got != want {
		t.Errorf("ManifestURL = %q, want %q", got, want)
	}
}

func TestArchiveURLRejectsAnInvalidMirror(t *testing.T) {
	cases := []string{
		"",
		"http://download.freebsd.org/releases",
		"ftp://download.freebsd.org/releases",
		"https://",
		"not a url",
	}
	for _, base := range cases {
		if _, err := ArchiveURL(base, "14.5-RELEASE", "amd64"); !errors.Is(err, ErrInvalidMirror) {
			t.Errorf("ArchiveURL(%q) error = %v, want ErrInvalidMirror", base, err)
		}
	}
}

func TestArchiveURLRejectsAnUnsafeRelease(t *testing.T) {
	cases := []string{"", "14.5/RELEASE", "..", "14.5 RELEASE", "-14.5", ".hidden"}
	for _, release := range cases {
		if _, err := ArchiveURL("https://download.freebsd.org/releases", release, "amd64"); !errors.Is(
			err,
			ErrInvalidMirror,
		) {
			t.Errorf("ArchiveURL release %q error = %v, want ErrInvalidMirror", release, err)
		}
	}
}

func TestArchiveURLRejectsAnUnsupportedArchitecture(t *testing.T) {
	for _, arch := range []string{"", "386", "riscv64"} {
		if _, err := ArchiveURL("https://download.freebsd.org/releases", "14.5-RELEASE", arch); !errors.Is(
			err,
			ErrUnsupportedArchitecture,
		) {
			t.Errorf("ArchiveURL arch %q error = %v, want ErrUnsupportedArchitecture", arch, err)
		}
	}
}
