package image

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func TestPullIsIdempotentForTheSameDigest(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	digest := sha256.Sum256(fixture.archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     checksum,
		Dataset:    "zroot/harry/images/existing",
	}
	fixture.store.images.Images = []jail.Image{existing}

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if image.Identity != existing.Identity || image.Dataset != existing.Dataset {
		t.Errorf("image = %+v, want the existing record", image)
	}
	if fixture.downloader.calls != 0 || fixture.extractor.calls != 0 {
		t.Error("idempotent pull downloaded or extracted")
	}
	if len(fixture.datasets.calls) != 0 {
		t.Errorf("zfs calls = %v, want none", fixture.datasets.calls)
	}
	if len(fixture.store.saved.Images) != 0 {
		t.Error("idempotent pull rewrote images.json")
	}
}

func TestPullRejectsADifferentDigestReferencedByAJail(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.images.Images = []jail.Image{existing}
	fixture.store.jails.Jails = []jail.Jail{{
		ID:   "a1b2c3d4e5",
		Name: "demo",
		Image: jail.ImageRef{
			Identity:   existing.Identity,
			Repository: existing.Repository,
			Tag:        existing.Tag,
			Digest:     existing.Digest,
		},
	}}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageInUse) {
		t.Fatalf("Pull error = %v, want ErrImageInUse", err)
	}
	if len(fixture.datasets.calls) != 0 || fixture.downloader.calls != 0 {
		t.Error("a rejected pull touched a dataset or downloaded the archive")
	}
}

func TestPullRejectsADifferentDigestWithoutAReference(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.images.Images = []jail.Image{
		{
			Identity:   "example.com/team/image:Tag@sha256:" + strings.Repeat("c", 64),
			Repository: "example.com/team/image",
			Tag:        "Tag",
			Digest:     "sha256:" + strings.Repeat("c", 64),
		},
		existing,
	}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageDigestConflict) {
		t.Fatalf("Pull error = %v, want ErrImageDigestConflict", err)
	}
	if len(fixture.datasets.calls) != 0 || fixture.downloader.calls != 0 {
		t.Error("a rejected pull touched a dataset or downloaded the archive")
	}
}

func TestPullReportsStateFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name   string
		mutate func(*pullFixture)
	}{
		{
			name:   "lookup lock",
			mutate: func(f *pullFixture) { f.store.lockErrAt = 1; f.store.lockErr = boom },
		},
		{
			name:   "lookup images",
			mutate: func(f *pullFixture) { f.store.loadImagesErr = boom },
		},
		{
			name: "lookup jails",
			mutate: func(f *pullFixture) {
				f.store.images.Images = []jail.Image{{
					Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
					Repository: "freebsd", Tag: "14.5-RELEASE", Digest: "sha256:" + strings.Repeat("b", 64),
				}}
				f.store.loadJailsErr = boom
			},
		},
		{
			name:   "save lock",
			mutate: func(f *pullFixture) { f.store.lockErrAt = 2; f.store.lockErr = boom },
		},
		{
			name: "save images",
			mutate: func(f *pullFixture) {
				f.store.loadImages = func(call int) (state.ImagesFile, error) {
					if call == 2 {
						return state.ImagesFile{}, boom
					}
					return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPullFixture(t, []byte("archive"))
			testCase.mutate(fixture)
			_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
			if !errors.Is(err, boom) {
				t.Fatalf("Pull error = %v, want %v", err, boom)
			}
			if strings.HasPrefix(testCase.name, "save") && len(fixture.datasets.destroyed) != 1 {
				t.Errorf("destroyed = %v, want the partial dataset", fixture.datasets.destroyed)
			}
		})
	}
}

func TestPullHandlesAConcurrentRegistration(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	digest := sha256.Sum256(fixture.archive)
	checksum := "sha256:" + hex.EncodeToString(digest[:])
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@" + checksum,
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     checksum,
		Dataset:    "zroot/harry/images/existing",
	}
	fixture.store.loadImages = func(call int) (state.ImagesFile, error) {
		if call == 2 {
			return state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{existing}}, nil
		}
		return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
	}

	image, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if err != nil {
		t.Fatalf("Pull error: %v", err)
	}
	if image.Identity != existing.Identity {
		t.Errorf("image = %+v, want the concurrent record", image)
	}
	if len(fixture.datasets.destroyed) != 0 {
		t.Errorf("destroyed = %v, want none", fixture.datasets.destroyed)
	}
}

func TestPullHandlesAConcurrentTagConflict(t *testing.T) {
	fixture := newPullFixture(t, []byte("archive"))
	existing := jail.Image{
		Identity:   "freebsd:14.5-RELEASE@sha256:" + strings.Repeat("b", 64),
		Repository: "freebsd",
		Tag:        "14.5-RELEASE",
		Digest:     "sha256:" + strings.Repeat("b", 64),
	}
	fixture.store.loadImages = func(call int) (state.ImagesFile, error) {
		if call == 2 {
			return state.ImagesFile{SchemaVersion: state.SchemaVersion, Images: []jail.Image{existing}}, nil
		}
		return state.ImagesFile{SchemaVersion: state.SchemaVersion}, nil
	}
	fixture.store.jails.Jails = []jail.Jail{{
		ID:   "a1b2c3d4e5",
		Name: "demo",
		Image: jail.ImageRef{
			Identity:   existing.Identity,
			Repository: existing.Repository,
			Tag:        existing.Tag,
			Digest:     existing.Digest,
		},
	}}

	_, err := fixture.puller.Pull(context.Background(), "freebsd:14.5-RELEASE", fixture.options)
	if !errors.Is(err, ErrImageInUse) {
		t.Fatalf("Pull error = %v, want ErrImageInUse", err)
	}
	if len(fixture.datasets.destroyed) != 1 {
		t.Errorf("destroyed = %v, want the partial dataset", fixture.datasets.destroyed)
	}
}
