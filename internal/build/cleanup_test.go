package build

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/state"
)

func TestCleanupFailureEmptySessionUsesDetachedContext(t *testing.T) {
	h := newEngineHarness(t)
	session := h.directSession(plannedBuild{})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	session.ctx = cancelled
	if err := session.cleanupFailure(); err != nil {
		t.Fatalf("empty cleanup error: %v", err)
	}
	if !hasEventAction(h.store.events, state.ActionBuildFail) {
		t.Errorf("events = %v", eventActions(h.store.events))
	}
	if err := session.clearRecord(context.Background()); err != nil {
		t.Errorf("clearRecord on unsaved session = %v", err)
	}
}

func TestCleanupFailureRollbackImageBranches(t *testing.T) {
	boom := errors.New("rollback")
	t.Run("load error", func(t *testing.T) {
		h := newEngineHarness(t)
		session := h.directSession(plannedBuild{})
		session.imageSaved = true
		session.recordSaved = true
		session.previousImages = []jail.Image{h.base}
		h.store.onLoadImages = func() error { return boom }
		err := session.cleanupFailure()
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "loading image state") {
			t.Fatalf("cleanup error = %v", err)
		}
		if !session.imageSaved || !session.recordSaved {
			t.Error("failed rollback cleared residue flags")
		}
	})
	t.Run("save error", func(t *testing.T) {
		h := newEngineHarness(t)
		session := h.directSession(plannedBuild{})
		session.imageSaved = true
		session.previousImages = []jail.Image{h.base}
		h.store.onSaveImages = func(state.ImagesFile) error { return boom }
		err := session.cleanupFailure()
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "rolling back built image") {
			t.Fatalf("cleanup error = %v", err)
		}
		if !session.imageSaved {
			t.Error("failed rollback marked images clean")
		}
	})
	t.Run("success restores previous tags", func(t *testing.T) {
		h := newEngineHarness(t)
		session := h.directSession(plannedBuild{})
		session.imageSaved = true
		session.previousImages = []jail.Image{h.base}
		// Save a different built record first so rollback visibly removes it.
		images := h.loadsImages(t)
		extra := jail.Image{Identity: "demo:latest@sha256:" + strings.Repeat("b", 64),
			Repository: "demo", Tag: "latest", Digest: "sha256:" + strings.Repeat("b", 64),
			Kind: jail.ImagePulled, CreatedAt: engineFixedTime}
		images.Images = append(images.Images, extra)
		if err := h.realStore.SaveImages(context.Background(), images); err != nil {
			t.Fatal(err)
		}
		if err := session.cleanupFailure(); err != nil {
			t.Fatalf("rollback cleanup error: %v", err)
		}
		if session.imageSaved {
			t.Error("successful rollback left imageSaved set")
		}
		restored := h.loadsImages(t)
		if len(restored.Images) != 1 || restored.Images[0].Identity != h.base.Identity {
			t.Errorf("restored images = %+v", restored.Images)
		}
	})
}

func TestCleanupFailureResourceBranches(t *testing.T) {
	boom := errors.New("cleanup")
	cases := []struct {
		name      string
		arrange   func(*engineHarness, *buildSession)
		wantError bool
		check     func(*testing.T, *buildSession)
	}{
		{
			name: "uncommitted layer success",
			arrange: func(h *engineHarness, s *buildSession) {
				s.uncommittedLayer = "zroot/azkaban/layers/abc"
			},
			check: func(t *testing.T, s *buildSession) {
				if s.uncommittedLayer != "" {
					t.Error("uncommitted layer was not cleared")
				}
			},
		},
		{
			name: "uncommitted layer error leaves residue",
			arrange: func(h *engineHarness, s *buildSession) {
				s.uncommittedLayer = "zroot/azkaban/layers/abc"
				s.recordSaved = true
				h.publisher.destroyErr = boom
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if s.uncommittedLayer == "" || !s.recordSaved {
					t.Error("failed uncommitted cleanup cleared residue state")
				}
			},
		},
		{
			name: "working clone success",
			arrange: func(h *engineHarness, s *buildSession) {
				s.workingCreated = true
			},
			check: func(t *testing.T, s *buildSession) {
				if s.workingCreated {
					t.Error("working clone flag was not cleared")
				}
			},
		},
		{
			name: "working clone error",
			arrange: func(h *engineHarness, s *buildSession) {
				s.workingCreated = true
				s.recordSaved = true
				h.publisher.destroyErr = boom
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if !s.workingCreated || !s.recordSaved {
					t.Error("failed working cleanup cleared residue state")
				}
			},
		},
		{
			name: "jail remove not found",
			arrange: func(h *engineHarness, s *buildSession) {
				s.jailActive = true
				h.jails.removeErr = jail.ErrNotFound
			},
			check: func(t *testing.T, s *buildSession) {
				if s.jailActive {
					t.Error("jailActive was not cleared for not found")
				}
			},
		},
		{
			name: "jail remove success",
			arrange: func(h *engineHarness, s *buildSession) {
				s.jailActive = true
				s.jailMountpoint = "/tmp/hp-build-mount"
				h.jails.removeErr = nil
				h.jails.unmountErr = boom
			},
			check: func(t *testing.T, s *buildSession) {
				if s.jailActive {
					t.Error("jailActive was not cleared for success")
				}
				jails := s.e.buildJail.(*fakeBuildJail)
				if len(jails.unmountCalls) != 1 || jails.unmountCalls[0] != "/tmp/hp-build-mount/dev" {
					t.Errorf("unmount calls = %v, want /tmp/hp-build-mount/dev", jails.unmountCalls)
				}
			},
		},
		{
			name: "jail remove error",
			arrange: func(h *engineHarness, s *buildSession) {
				s.jailActive = true
				s.recordSaved = true
				h.jails.removeErr = boom
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if !s.jailActive || !s.recordSaved {
					t.Error("failed jail cleanup cleared residue state")
				}
			},
		},
		{
			name: "config removal error",
			arrange: func(h *engineHarness, s *buildSession) {
				s.recordSaved = true
				h.engine.removeFile = func(string) error { return boom }
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if !s.recordSaved {
					t.Error("failed config cleanup cleared build record")
				}
			},
		},
		{
			name: "lease release error",
			arrange: func(h *engineHarness, s *buildSession) {
				s.leaseAcquired = true
				s.recordSaved = true
				h.leases.releaseErr = boom
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if !s.leaseAcquired || !s.recordSaved {
					t.Error("failed lease cleanup cleared residue state")
				}
			},
		},
		{
			name: "nil leaser is already clean",
			arrange: func(h *engineHarness, s *buildSession) {
				s.leaseAcquired = true
				h.engine.leases = nil
			},
			check: func(t *testing.T, s *buildSession) {
				if !s.leaseAcquired {
					t.Error("nil leaser changed leaseAcquired")
				}
			},
		},
		{
			name: "clear record error",
			arrange: func(h *engineHarness, s *buildSession) {
				s.recordSaved = true
				h.store.onSaveBuilds = func(file state.BuildsFile) error {
					if len(file.Builds) == 0 {
						return boom
					}
					return nil
				}
			},
			wantError: true,
			check: func(t *testing.T, s *buildSession) {
				if !s.recordSaved {
					t.Error("failed clearRecord cleared recordSaved")
				}
			},
		},
		{
			name: "failure event error",
			arrange: func(h *engineHarness, _ *buildSession) {
				h.store.onAppendEvent = func(event state.Event) error {
					if event.Action == state.ActionBuildFail {
						return boom
					}
					return nil
				}
			},
			wantError: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			h := newEngineHarness(t)
			session := h.directSession(plannedBuild{})
			testCase.arrange(h, session)
			err := session.cleanupFailure()
			if testCase.wantError && !errors.Is(err, boom) {
				t.Fatalf("cleanup error = %v, want boom", err)
			}
			if !testCase.wantError && err != nil {
				t.Fatalf("cleanup error = %v, want nil", err)
			}
			if testCase.check != nil {
				testCase.check(t, session)
			}
		})
	}
}
