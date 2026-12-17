package build

import (
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

func TestEffectiveProfileAndBounds(t *testing.T) {
	docker := effectiveProfile(jailfile.ModeDocker, jailfile.Profile{})
	if docker.Mode != jailfile.ModeDocker {
		t.Errorf("effective Docker profile = %+v", docker)
	}
	custom := effectiveProfile(jailfile.ModeBSD, jailfile.Profile{Mode: jailfile.ModeDocker})
	if custom.Mode != jailfile.ModeDocker {
		t.Errorf("provided profile was replaced: %+v", custom)
	}
	defaults := resolveBounds(ArchiveBounds{}, jailfile.ProfileFor(jailfile.ModeDocker))
	if defaults.MaxFiles != 100000 || defaults.MaxDepth != 64 {
		t.Errorf("default bounds = %+v", defaults)
	}
	strict := resolveBounds(ArchiveBounds{MaxFiles: 7, MaxDepth: 2, MaxArchiveBytes: 3, MaxDecompressedBytes: 4},
		jailfile.ProfileFor(jailfile.ModeBSD))
	if strict.MaxFiles != 7 || strict.MaxDepth != 2 || strict.MaxArchiveBytes != 3 ||
		strict.MaxDecompressedBytes != 4 {
		t.Errorf("override bounds = %+v", strict)
	}
}
