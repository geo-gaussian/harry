package build

import (
	"context"
	"fmt"

	"github.com/geo-gaussian/harry-potter/internal/state"
)

func (s *buildSession) appendEvent(ctx context.Context, action, outcome string, detail map[string]any) error {
	if err := s.e.store.AppendEvent(ctx, state.Event{
		Action: action, Subject: s.id, Outcome: outcome, Detail: state.SafeDetail(detail),
	}); err != nil {
		return fmt.Errorf("recording %s event: %w", action, err)
	}
	return nil
}
