package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

// ErrImageReferenced reports an image that a jail still uses.
var ErrImageReferenced = errors.New("image is referenced by a jail")

// ImagesService lists and removes registered images.
type ImagesService struct {
	store      state.Store
	datasets   zfs.Manager
	reconciler ReconcileService
	now        func() time.Time
}

// NewImages returns an image service. A nil reconciler leaves the stored jail
// records untouched before a reference check.
func NewImages(store state.Store, datasets zfs.Manager, reconciler ReconcileService) *ImagesService {
	return &ImagesService{store: store, datasets: datasets, reconciler: reconciler, now: time.Now}
}

// List returns every registered image ordered by identity.
func (s *ImagesService) List(ctx context.Context) ([]jail.Image, error) {
	file, err := s.store.LoadImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading images: %w", err)
	}
	records := append([]jail.Image(nil), file.Images...)
	sort.Slice(records, func(i, j int) bool {
		return records[i].Identity < records[j].Identity
	})
	return records, nil
}

// Remove destroys one image dataset and its snapshots, then purges the record.
// A missing dataset is treated as already removed, so an interrupted pull can
// be cleaned up.
func (s *ImagesService) Remove(ctx context.Context, ref string) (jail.Image, error) {
	return s.removeWithAction(ctx, ref, "image.rmi")
}

func (s *ImagesService) removeWithAction(ctx context.Context, ref, action string) (jail.Image, error) {
	records, err := s.jails(ctx)
	if err != nil {
		return jail.Image{}, err
	}

	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	target, err := lookupRemovalTarget(images.Images, ref)
	if err != nil {
		return jail.Image{}, err
	}
	if hasOtherTag(images.Images, target) {
		return s.finishImageRemoval(ctx, target, withoutImage(images.Images, target.Identity), images.Layers, action)
	}
	if used := referencingJails(records, target); len(used) > 0 {
		return jail.Image{}, fmt.Errorf("%w: %s is used by %s; stop and remove those jails first",
			ErrImageReferenced, target.Identity, strings.Join(used, ", "))
	}
	if dependents := dependentImages(images.Images, target); len(dependents) > 0 {
		return jail.Image{}, fmt.Errorf("%w: %s is used by %s; remove the dependent images first",
			ErrImageReferenced, target.Identity, strings.Join(dependents, ", "))
	}

	remaining := withoutImage(images.Images, target.Identity)
	layers, err := unreachableLayers(images.Layers, remaining, target)
	if err != nil {
		return jail.Image{}, err
	}
	if target.Kind == jail.ImageBuilt {
		for _, layer := range layers {
			if err := s.datasets.Destroy(ctx, layer.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
				return jail.Image{}, fmt.Errorf("destroying %s: %w", layer.Dataset, err)
			}
		}
	} else if target.Dataset != "" {
		if err := s.datasets.Destroy(ctx, target.Dataset, true); err != nil && !errors.Is(err, zfs.ErrNotFound) {
			return jail.Image{}, fmt.Errorf("destroying %s: %w", target.Dataset, err)
		}
	}
	return s.finishImageRemoval(ctx, target, remaining, withoutLayers(images.Layers, layers), action)
}

func (s *ImagesService) finishImageRemoval(ctx context.Context, target jail.Image,
	records []jail.Image, layers []jail.Layer, action string) (jail.Image, error) {
	images := state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion, Images: records, Layers: layers}
	if err := s.store.SaveImages(ctx, images); err != nil {
		return jail.Image{}, fmt.Errorf("removing image %s: %w", target.Identity, err)
	}
	if err := s.store.AppendEvent(ctx, state.Event{
		Action:  action,
		Subject: target.Identity,
		Outcome: state.OutcomeSuccess,
	}); err != nil {
		return jail.Image{}, fmt.Errorf("recording removal of %s: %w", target.Identity, err)
	}
	return target, nil
}

// RemoveAll attempts every reference and joins the failures.
func (s *ImagesService) RemoveAll(ctx context.Context, refs []string) ([]jail.Image, error) {
	removed := make([]jail.Image, 0, len(refs))
	failures := make([]error, 0)
	for _, ref := range refs {
		record, err := s.Remove(ctx, ref)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		removed = append(removed, record)
	}
	return removed, errors.Join(failures...)
}

// Tag creates or moves an image tag alias without copying layers or datasets.
func (s *ImagesService) Tag(ctx context.Context, source, target string) (jail.Image, error) {
	targetRef, err := image.ParseReference(target)
	if err != nil {
		return jail.Image{}, fmt.Errorf("invalid target image %q: %w", target, err)
	}
	if targetRef.Digest != "" {
		return jail.Image{}, fmt.Errorf("%w: target image %q must not include a digest", image.ErrInvalidIdentity, target)
	}

	unlock, err := s.store.Lock(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	images, err := s.store.LoadImages(ctx)
	if err != nil {
		return jail.Image{}, fmt.Errorf("loading images: %w", err)
	}
	sourceRecord, err := image.Lookup(images.Images, source)
	if err != nil {
		return jail.Image{}, fmt.Errorf("resolving source image %q: %w", source, err)
	}

	record := sourceRecord
	record.Repository = targetRef.Repository
	record.Tag = targetRef.Tag
	record.Identity = targetRef.Repository + ":" + targetRef.Tag
	if sourceRecord.Digest != "" {
		record.Identity += "@" + sourceRecord.Digest
	}

	existing := -1
	for index, candidate := range images.Images {
		if candidate.Repository != targetRef.Repository || candidate.Tag != targetRef.Tag {
			continue
		}
		if candidate.Digest == sourceRecord.Digest && candidate.Identity == record.Identity {
			return candidate, nil
		}
		existing = index
	}
	if existing >= 0 {
		images.Images[existing] = record
	} else {
		images.Images = append(images.Images, record)
	}
	if err := s.store.SaveImages(ctx, images); err != nil {
		return jail.Image{}, fmt.Errorf("tagging image %s as %s: %w", sourceRecord.Identity, record.Identity, err)
	}
	action := state.ActionImageTag
	if existing >= 0 {
		action = state.ActionImageMove
	}
	if err := s.store.AppendEvent(ctx, state.Event{
		Action: action, Subject: record.Identity, Outcome: state.OutcomeSuccess,
		Detail: state.SafeDetail(map[string]any{"source": sourceRecord.Identity}),
	}); err != nil {
		return jail.Image{}, fmt.Errorf("recording tag %s: %w", record.Identity, err)
	}
	return record, nil
}

func lookupRemovalTarget(records []jail.Image, ref string) (jail.Image, error) {
	for _, record := range records {
		if record.Identity == ref {
			return record, nil
		}
	}
	return image.Lookup(records, ref)
}

func (s *ImagesService) jails(ctx context.Context) ([]jail.Jail, error) {
	if s.reconciler != nil {
		return s.reconciler.Reconcile(ctx)
	}
	file, err := s.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}
	return file.Jails, nil
}

func referencingJails(records []jail.Jail, target jail.Image) []string {
	used := make([]string, 0)
	for _, record := range records {
		if !referencesImage(record.Image, target) {
			continue
		}
		used = append(used, fmt.Sprintf("%s (%s)", record.Name, record.ID))
	}
	sort.Strings(used)
	return used
}

func referencesImage(ref jail.ImageRef, target jail.Image) bool {
	if ref.Identity != "" && ref.Identity == target.Identity {
		return true
	}
	if ref.Repository != "" && ref.Repository == target.Repository && ref.Tag == target.Tag {
		return true
	}
	return ref.Digest != "" && target.Digest != "" && ref.Digest == target.Digest
}

// RenderImages writes the stable images table.
func RenderImages(w io.Writer, records []jail.Image, now time.Time) error {
	ordered := append([]jail.Image(nil), records...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Identity < ordered[j].Identity
	})

	table := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "IDENTITY\tDIGEST\tSIZE\tAGE")
	for _, record := range ordered {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\n",
			imageIdentity(record),
			shortDigest(record.Digest),
			humanBytes(record.SizeBytes),
			humanAge(now, record.CreatedAt),
		)
	}
	return table.Flush()
}

func imageIdentity(record jail.Image) string {
	if record.Identity != "" {
		return record.Identity
	}
	if record.Repository != "" && record.Tag != "" {
		return record.Repository + ":" + record.Tag
	}
	return "-"
}

func shortDigest(digest string) string {
	digest = strings.TrimPrefix(digest, "sha256:")
	if digest == "" {
		return "-"
	}
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return "sha256:" + digest
}

func humanBytes(size int64) string {
	if size < 1024 {
		return strconv.FormatInt(size, 10) + "B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size)
	unit := units[0]
	for _, candidate := range units {
		value /= 1024
		unit = candidate
		if value < 1024 {
			break
		}
	}
	return strconv.FormatFloat(value, 'f', 1, 64) + unit
}

func humanAge(now, created time.Time) string {
	if created.IsZero() {
		return "-"
	}
	age := now.Sub(created)
	if age < 0 {
		age = 0
	}
	switch {
	case age < time.Minute:
		return strconv.Itoa(int(age.Seconds())) + "s"
	case age < time.Hour:
		return strconv.Itoa(int(age.Minutes())) + "m"
	case age < 24*time.Hour:
		return strconv.Itoa(int(age.Hours())) + "h"
	case age < 365*24*time.Hour:
		return strconv.Itoa(int(age.Hours()/24)) + "d"
	default:
		return strconv.Itoa(int(age.Hours()/(24*365))) + "y"
	}
}
