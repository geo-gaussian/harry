package image

import (
	"errors"
	"strings"
	"testing"
)

func testDigest() string {
	return "sha256:" + strings.Repeat("a", 64)
}

func TestParse(t *testing.T) {
	digest := testDigest()

	cases := []struct {
		name     string
		ref      string
		repo     string
		tag      string
		digest   string
		identity string
	}{
		{
			name: "release",
			ref:  "freebsd:14.5-RELEASE", repo: "freebsd", tag: "14.5-RELEASE",
			identity: "freebsd:14.5-RELEASE",
		},
		{
			name: "lowercase repository and release",
			ref:  "FreeBSD:14.5-release", repo: "freebsd", tag: "14.5-RELEASE",
			identity: "freebsd:14.5-RELEASE",
		},
		{
			name: "bare version",
			ref:  "freebsd:14.5", repo: "freebsd", tag: "14.5-RELEASE",
			identity: "freebsd:14.5-RELEASE",
		},
		{
			name: "patch suffix",
			ref:  "freebsd:14.5-RELEASE-p5", repo: "freebsd", tag: "14.5-RELEASE",
			identity: "freebsd:14.5-RELEASE",
		},
		{
			name: "lowercase patch suffix",
			ref:  "freebsd:14.5-release-p5", repo: "freebsd", tag: "14.5-RELEASE",
			identity: "freebsd:14.5-RELEASE",
		},
		{
			name: "other tag is preserved",
			ref:  "freebsd:latest", repo: "freebsd", tag: "latest",
			identity: "freebsd:latest",
		},
		{
			name: "non-release tag keeps its case",
			ref:  "freebsd:14.5-STABLE", repo: "freebsd", tag: "14.5-STABLE",
			identity: "freebsd:14.5-STABLE",
		},
		{
			name: "digest",
			ref:  "freebsd:14.5-RELEASE@" + digest, repo: "freebsd", tag: "14.5-RELEASE",
			digest: digest, identity: "freebsd:14.5-RELEASE@" + digest,
		},
		{
			name: "registry path and tag case",
			ref:  "Example.COM/Team/Image:Tag", repo: "example.com/team/image", tag: "Tag",
			identity: "example.com/team/image:Tag",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := Parse(testCase.ref)
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", testCase.ref, err)
			}
			if got.Repository != testCase.repo {
				t.Errorf("Repository = %q, want %q", got.Repository, testCase.repo)
			}
			if got.Tag != testCase.tag {
				t.Errorf("Tag = %q, want %q", got.Tag, testCase.tag)
			}
			if got.Digest != testCase.digest {
				t.Errorf("Digest = %q, want %q", got.Digest, testCase.digest)
			}
			if got.Identity != testCase.identity {
				t.Errorf("Identity = %q, want %q", got.Identity, testCase.identity)
			}
		})
	}
}

func TestParseRejectsInvalidReferences(t *testing.T) {
	cases := []string{
		"",
		"freebsd",
		"freebsd:",
		":14.5-RELEASE",
		"freebsd:bad tag",
		"freebsd:tag/extra",
		"FreeBSD!:tag",
		"-bad:tag",
		"freebsd:tag@sha256:abc",
		"freebsd:tag@sha256:" + strings.Repeat("A", 64),
		"freebsd:tag@sha256:" + strings.Repeat("a", 63),
		"freebsd:tag@" + testDigest() + "@" + testDigest(),
		"freebsd:tag@",
		"freebsd::tag",
	}

	for _, ref := range cases {
		if _, err := Parse(ref); !errors.Is(err, ErrInvalidIdentity) {
			t.Errorf("Parse(%q) error = %v, want ErrInvalidIdentity", ref, err)
		}
	}
}

func TestNormalizeRelease(t *testing.T) {
	cases := map[string]string{
		"14.5":            "14.5-RELEASE",
		"14.5-release":    "14.5-RELEASE",
		"14.5-RELEASE":    "14.5-RELEASE",
		"14.5-RELEASE-p5": "14.5-RELEASE",
		"14.5-release-p5": "14.5-RELEASE",
		"14.5.1":          "14.5.1",
		"latest":          "latest",
		"14.5-CUSTOM":     "14.5-CUSTOM",
	}
	for tag, want := range cases {
		if got := normalizeRelease(tag); got != want {
			t.Errorf("normalizeRelease(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestReleaseName(t *testing.T) {
	digest := strings.Repeat("a", 64)
	cases := map[string]string{
		"freebsd:14.5":                             "14.5-RELEASE",
		"freebsd:14.5-release":                     "14.5-RELEASE",
		"freebsd:14.5-RELEASE":                     "14.5-RELEASE",
		"freebsd:14.5-RELEASE-p5":                  "14.5-RELEASE-p5",
		"freebsd:14.5-release-p5":                  "14.5-RELEASE-p5",
		"freebsd:14.5-RELEASE-p5@sha256:" + digest: "14.5-RELEASE-p5",
	}
	for ref, want := range cases {
		got, err := ReleaseName(ref)
		if err != nil {
			t.Errorf("ReleaseName(%q) error: %v", ref, err)
			continue
		}
		if got != want {
			t.Errorf("ReleaseName(%q) = %q, want %q", ref, got, want)
		}
	}

	for _, ref := range []string{"freebsd", "freebsd:latest", "freebsd:14.5-STABLE", "freebsd:14.5.1"} {
		if _, err := ReleaseName(ref); !errors.Is(err, ErrUnsupportedRelease) && !errors.Is(err, ErrInvalidIdentity) {
			t.Errorf("ReleaseName(%q) error = %v, want an unsupported or invalid identity error", ref, err)
		}
	}
}

func TestParseReferenceDefaultsOmittedTags(t *testing.T) {
	digest := testDigest()
	cases := []struct {
		ref      string
		repo     string
		tag      string
		digest   string
		identity string
	}{
		{ref: "demo", repo: "demo", tag: "latest", identity: "demo:latest"},
		{ref: "team/app", repo: "team/app", tag: "latest", identity: "team/app:latest"},
		{ref: "demo@" + digest, repo: "demo", tag: "latest", digest: digest,
			identity: "demo:latest@" + digest},
		{ref: "demo:v1", repo: "demo", tag: "v1", identity: "demo:v1"},
	}
	for _, testCase := range cases {
		got, err := ParseReference(testCase.ref)
		if err != nil {
			t.Fatalf("ParseReference(%q) error: %v", testCase.ref, err)
		}
		if got.Repository != testCase.repo || got.Tag != testCase.tag ||
			got.Digest != testCase.digest || got.Identity != testCase.identity {
			t.Errorf("ParseReference(%q) = %+v", testCase.ref, got)
		}
	}
	for _, ref := range []string{"", "demo:", "demo:bad tag", "Bad!:latest", "demo@sha256:bad"} {
		if _, err := ParseReference(ref); !errors.Is(err, ErrInvalidIdentity) {
			t.Errorf("ParseReference(%q) error = %v, want ErrInvalidIdentity", ref, err)
		}
	}
}
