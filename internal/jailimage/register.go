package jailimage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func (o *Operations) registerCommit(ctx context.Context, recordImage jail.Image,
	layer jail.Layer, layerExists bool, jailID string) (bool, error) {
	unlock, err := o.store.Lock(ctx)
	if err != nil {
		return false, fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	images, err := o.store.LoadImages(ctx)
	if err != nil {
		return false, fmt.Errorf("loading images: %w", err)
	}
	previous := append([]jail.Image(nil), images.Images...)
	previousLayers := append([]jail.Layer(nil), images.Layers...)
	keptImages := make([]jail.Image, 0, len(images.Images)+1)
	for _, existing := range images.Images {
		if existing.Identity == recordImage.Identity ||
			(existing.Repository == recordImage.Repository && existing.Tag == recordImage.Tag) {
			continue
		}
		keptImages = append(keptImages, existing)
	}
	images.Images = append(keptImages, recordImage)
	if !layerExists {
		images.Layers = append(append([]jail.Layer(nil), images.Layers...), layer)
	}
	if err := o.store.SaveImages(ctx, images); err != nil {
		return false, fmt.Errorf("saving committed image: %w", err)
	}
	if err := o.store.AppendEvent(ctx, state.Event{
		Action: "image.commit", Subject: recordImage.Identity, Outcome: state.OutcomeSuccess,
		Detail: state.SafeDetail(map[string]any{"jail": jailID, "parent": recordImage.BaseImage}),
	}); err != nil {
		restoreErr := o.restoreImages(ctx, previous, previousLayers)
		return true, errors.Join(fmt.Errorf("recording commit event: %w", err), restoreErr)
	}
	return false, nil
}

func (o *Operations) restoreImages(ctx context.Context, images []jail.Image, layers []jail.Layer) error {
	if err := o.store.SaveImages(ctx, state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion, Images: images, Layers: layers,
	}); err != nil {
		return fmt.Errorf("restoring previous images: %w", err)
	}
	return nil
}

func (o *Operations) commitFailureEvent(ctx context.Context, jailID string, _ error) error {
	unlock, err := o.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state to record commit failure: %w", err)
	}
	defer func() { _ = unlock() }()
	if err := o.store.AppendEvent(ctx, state.Event{
		Action: "image.commit", Subject: jailID, Outcome: state.OutcomeFailure,
		Detail: state.SafeDetail(map[string]any{"jail": jailID}),
	}); err != nil {
		return fmt.Errorf("recording commit failure for %s: %w", jailID, err)
	}
	return nil
}

func (o *Operations) signal(ctx context.Context, record jail.Jail, signal, verb string) error {
	result, err := o.jails.Exec(ctx, record.Name, []string{"/bin/kill", signal, "-1"}, false)
	if err != nil {
		return fmt.Errorf("%s jail %s: %w", verb, record.Name, err)
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = fmt.Sprintf("exit status %d", result.ExitCode)
		}
		return fmt.Errorf("%s jail %s: %s", verb, record.Name, message)
	}
	return nil
}
