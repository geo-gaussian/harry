package image

import (
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// Error classes reported by image lookup.
var (
	// ErrImageNotFound reports that no record matches the reference.
	ErrImageNotFound = errors.New("image not found")
	// ErrAmbiguousImage reports that a tag resolves to more than one digest.
	ErrAmbiguousImage = errors.New("image reference is ambiguous")
)

// Lookup resolves an image reference against the image records.
//
// A reference with a digest must match the canonical identity exactly. A
// reference without one matches repository and tag; more than one match is
// ambiguous. The dataset path is never consulted.
func Lookup(images []jail.Image, ref string) (jail.Image, error) {
	parsed, err := ParseReference(ref)
	if err != nil {
		return jail.Image{}, err
	}

	if parsed.Digest != "" {
		for _, record := range images {
			if record.Identity == parsed.Identity {
				return record, nil
			}
		}
		return jail.Image{}, fmt.Errorf("%w: %s", ErrImageNotFound, ref)
	}

	matches := make([]jail.Image, 0, 1)
	for _, record := range images {
		if record.Repository == parsed.Repository && record.Tag == parsed.Tag {
			matches = append(matches, record)
		}
	}

	switch len(matches) {
	case 0:
		return jail.Image{}, fmt.Errorf("%w: %s", ErrImageNotFound, ref)
	case 1:
		return matches[0], nil
	default:
		return jail.Image{}, fmt.Errorf("%w: %s matches %d images", ErrAmbiguousImage, ref, len(matches))
	}
}
