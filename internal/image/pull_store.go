package image

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func (p *Puller) lookup(ctx context.Context, identity, repository, tag string) (jail.Image, bool, error) {
	unlock, err := p.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := p.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: loading images: %w", err)
	}
	for i := range images.Images {
		if images.Images[i].Identity == identity {
			return images.Images[i], true, nil
		}
	}
	if err := p.tagConflict(ctx, images.Images, repository, tag); err != nil {
		return jail.Image{}, false, err
	}
	return jail.Image{}, false, nil
}

func (p *Puller) save(ctx context.Context, record jail.Image) (jail.Image, bool, error) {
	unlock, err := p.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := p.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: loading images: %w", err)
	}
	for i := range images.Images {
		if images.Images[i].Identity == record.Identity {
			return images.Images[i], true, nil
		}
	}
	if err := p.tagConflict(ctx, images.Images, record.Repository, record.Tag); err != nil {
		return jail.Image{}, false, err
	}

	images.Images = append(images.Images, record)
	if err := p.store.SaveImages(ctx, images); err != nil {
		return jail.Image{}, false, fmt.Errorf("pull: saving images: %w", err)
	}
	return record, false, nil
}

func (p *Puller) tagConflict(ctx context.Context, images []jail.Image, repository, tag string) error {
	for _, existing := range images {
		if existing.Repository != repository || existing.Tag != tag {
			continue
		}

		jails, err := p.store.LoadJails(ctx)
		if err != nil {
			return fmt.Errorf("pull: loading jails: %w", err)
		}
		for _, record := range jails.Jails {
			if record.Image.Identity == existing.Identity ||
				(record.Image.Repository == existing.Repository && record.Image.Tag == existing.Tag) {
				return fmt.Errorf("%w: %s is used by jail %s (%s); stop and remove it before pulling a different archive",
					ErrImageInUse, existing.Identity, record.Name, record.ID)
			}
		}
		return fmt.Errorf("%w: %s already points to %s; remove it before pulling a different archive",
			ErrImageDigestConflict, tag, existing.Digest)
	}
	return nil
}
