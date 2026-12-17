// Package image parses and resolves image identities independently of dataset
// names.
package image

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// ErrInvalidIdentity reports an image reference that cannot be canonicalised.
var ErrInvalidIdentity = errors.New("invalid image identity")

// ErrUnsupportedRelease reports a release outside the pinned Phase 1 branch.
var ErrUnsupportedRelease = errors.New("unsupported FreeBSD release")

const (
	// SupportedRelease is the only release branch pull accepts in Phase 1.
	SupportedRelease = "14.5-RELEASE"
)

var (
	repositoryPattern = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
	tagPattern        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestPattern     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	releasePattern    = regexp.MustCompile(`^([0-9]+\.[0-9]+)(?:-release)?(-p[0-9]+)?$`)
)

// Parse turns a user reference into a canonical jail.ImageRef.
//
// The accepted form is repository:tag or repository:tag@sha256:<hex>. The
// repository is lowercased. A freebsd release tag is normalised to its branch,
// so 14.5, 14.5-release, 14.5-RELEASE and 14.5-RELEASE-p5 all become
// 14.5-RELEASE; the patch level belongs to the image record's release field,
// not the tag.
func Parse(ref string) (jail.ImageRef, error) {
	return parseReference(ref, false)
}

// ParseReference parses a command image reference, normalising an omitted tag
// to latest. It is used by image lookup and tag operations for built images.
func ParseReference(ref string) (jail.ImageRef, error) {
	return parseReference(ref, true)
}

func parseReference(ref string, defaultTag bool) (jail.ImageRef, error) {
	if ref == "" {
		return jail.ImageRef{}, fmt.Errorf("%w: reference is empty", ErrInvalidIdentity)
	}

	base := ref
	digest := ""
	if at := strings.Index(base, "@"); at >= 0 {
		digest = base[at+1:]
		base = base[:at]
		if strings.Contains(digest, "@") {
			return jail.ImageRef{}, fmt.Errorf("%w: %q has more than one digest", ErrInvalidIdentity, ref)
		}
		if !digestPattern.MatchString(digest) {
			return jail.ImageRef{}, fmt.Errorf("%w: %q has an invalid digest", ErrInvalidIdentity, ref)
		}
	}

	colon := strings.LastIndex(base, ":")
	slash := strings.LastIndex(base, "/")
	if colon <= slash {
		if !defaultTag {
			return jail.ImageRef{}, fmt.Errorf("%w: %q has no tag", ErrInvalidIdentity, ref)
		}
		base += ":latest"
		colon = strings.LastIndex(base, ":")
	}
	repository := strings.ToLower(base[:colon])
	tag := base[colon+1:]
	if !repositoryPattern.MatchString(repository) {
		return jail.ImageRef{}, fmt.Errorf("%w: %q has an invalid repository", ErrInvalidIdentity, ref)
	}
	if !tagPattern.MatchString(tag) {
		return jail.ImageRef{}, fmt.Errorf("%w: %q has an invalid tag", ErrInvalidIdentity, ref)
	}
	if repository == "freebsd" {
		tag = normalizeRelease(tag)
	}

	identity := repository + ":" + tag
	if digest != "" {
		identity += "@" + digest
	}
	return jail.ImageRef{
		Identity:   identity,
		Repository: repository,
		Tag:        tag,
		Digest:     digest,
	}, nil
}

// normalizeRelease maps a freebsd release spelling to its branch tag. Values
// that are not a release spelling are returned unchanged; pull rejects an
// unsupported release.
func normalizeRelease(tag string) string {
	match := releasePattern.FindStringSubmatch(strings.ToLower(tag))
	if match == nil {
		return tag
	}
	return match[1] + "-RELEASE"
}

// ReleaseName returns the release recorded on an image record. The dataset tag
// is canonicalised to x.y-RELEASE, while any patch suffix is preserved, so
// freebsd:14.5-RELEASE-p5 records 14.5-RELEASE-p5.
func ReleaseName(ref string) (string, error) {
	base := ref
	if at := strings.Index(base, "@"); at >= 0 {
		base = base[:at]
	}
	colon := strings.LastIndex(base, ":")
	if colon < 0 {
		return "", fmt.Errorf("%w: %q has no tag", ErrInvalidIdentity, ref)
	}

	match := releasePattern.FindStringSubmatch(strings.ToLower(base[colon+1:]))
	if match == nil {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedRelease, ref)
	}
	return match[1] + "-RELEASE" + match[2], nil
}
