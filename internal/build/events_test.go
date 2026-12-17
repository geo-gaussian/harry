package build

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestAppendEventRecordsAndWrapsFailures(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	ctx := context.Background()
	if err := session.appendEvent(ctx, state.ActionBuildStart, state.OutcomeSuccess, map[string]any{"mode": "bsd"}); err != nil {
		t.Fatalf("appendEvent error: %v", err)
	}
	if len(h.store.events) != 1 {
		t.Fatalf("events = %+v, want one", h.store.events)
	}
	event := h.store.events[0]
	if event.Action != state.ActionBuildStart || event.Subject != session.id ||
		event.Outcome != state.OutcomeSuccess || event.Detail["mode"] != "bsd" {
		t.Errorf("event = %+v", event)
	}

	h = newEngineHarness(t)
	boom := errors.New("append failed")
	h.store.onAppendEvent = func(state.Event) error { return boom }
	session = h.directSession(plannedBuild{})
	err := session.appendEvent(ctx, state.ActionBuildStart, state.OutcomeSuccess, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "recording build.start event") {
		t.Errorf("appendEvent failure = %v", err)
	}
}
