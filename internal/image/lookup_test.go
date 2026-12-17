package image

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func imageRecord(repo, tag, digest, dataset string) jail.Image {
	identity := repo + ":" + tag
	if digest != "" {
		identity += "@" + digest
	}
	return jail.Image{
		Identity:   identity,
		Repository: repo,
		Tag:        tag,
		Digest:     digest,
		Dataset:    dataset,
	}
}

func TestLookupByTagIgnoresDataset(t *testing.T) {
	digest := testDigest()
	images := []jail.Image{
		imageRecord("freebsd", "14.5-RELEASE", digest, "zroot/azkaban/potions/one"),
	}

	got, err := Lookup(images, "freebsd:14.5-release")
	if err != nil {
		t.Fatalf("Lookup error: %v", err)
	}
	if got.Dataset != "zroot/azkaban/potions/one" {
		t.Errorf("Dataset = %q", got.Dataset)
	}
}

func TestLookupByDigest(t *testing.T) {
	first := testDigest()
	second := "sha256:" + strings.Repeat("b", 64)
	images := []jail.Image{
		imageRecord("freebsd", "14.5-RELEASE", first, "zroot/azkaban/potions/first"),
		imageRecord("freebsd", "14.5-RELEASE", second, "zroot/azkaban/potions/second"),
	}

	got, err := Lookup(images, "freebsd:14.5-RELEASE@"+second)
	if err != nil {
		t.Fatalf("Lookup error: %v", err)
	}
	if got.Digest != second {
		t.Errorf("Digest = %q, want %q", got.Digest, second)
	}
}

func TestLookupRejectsAmbiguousTags(t *testing.T) {
	images := []jail.Image{
		imageRecord("freebsd", "14.5-RELEASE", testDigest(), "zroot/azkaban/potions/first"),
		imageRecord("freebsd", "14.5-RELEASE", "sha256:"+strings.Repeat("b", 64), "zroot/azkaban/potions/second"),
	}

	if _, err := Lookup(images, "freebsd:14.5-RELEASE"); !errors.Is(err, ErrAmbiguousImage) {
		t.Fatalf("Lookup error = %v, want ErrAmbiguousImage", err)
	}
}

func TestLookupNotFound(t *testing.T) {
	images := []jail.Image{
		imageRecord("freebsd", "14.5-RELEASE", testDigest(), "zroot/azkaban/potions/one"),
	}

	cases := []string{
		"freebsd:15.0-RELEASE",
		"freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
	}
	for _, ref := range cases {
		if _, err := Lookup(images, ref); !errors.Is(err, ErrImageNotFound) {
			t.Errorf("Lookup(%q) error = %v, want ErrImageNotFound", ref, err)
		}
	}
}

func TestLookupIgnoresDatasetAsIdentity(t *testing.T) {
	images := []jail.Image{
		{
			Identity:   "other:1",
			Repository: "other",
			Tag:        "1",
			Dataset:    "zroot/azkaban/potions/freebsd_3A14.5-RELEASE",
		},
	}

	if _, err := Lookup(images, "freebsd:14.5-RELEASE"); !errors.Is(err, ErrImageNotFound) {
		t.Fatalf("Lookup error = %v, want ErrImageNotFound", err)
	}
}

func TestLookupRejectsAnInvalidReference(t *testing.T) {
	if _, err := Lookup(nil, "freebsd:bad tag"); !errors.Is(err, ErrInvalidIdentity) {
		t.Fatalf("Lookup error = %v, want ErrInvalidIdentity", err)
	}
}

func TestLookupNormalisesOmittedTags(t *testing.T) {
	digest := testDigest()
	images := []jail.Image{
		imageRecord("demo", "latest", digest, "zroot/azkaban/potions/demo"),
	}

	byTag, err := Lookup(images, "demo")
	if err != nil || byTag.Digest != digest || byTag.Tag != "latest" {
		t.Fatalf("Lookup(demo) = %+v, %v", byTag, err)
	}
	byDigest, err := Lookup(images, "demo@"+digest)
	if err != nil || byDigest.Identity != byTag.Identity {
		t.Fatalf("Lookup(demo@digest) = %+v, %v", byDigest, err)
	}
}
