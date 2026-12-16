package build

import "github.com/geo-gaussian/harry-potter/internal/jailfile"

func effectiveProfile(mode jailfile.Mode, profile jailfile.Profile) jailfile.Profile {
	if profile.Mode == "" {
		return jailfile.ProfileFor(mode)
	}
	return profile
}

func resolveBounds(bounds ArchiveBounds, profile jailfile.Profile) ArchiveBounds {
	defaults := ArchiveBounds{
		MaxArchiveBytes:      256 << 20,
		MaxDecompressedBytes: 1 << 30,
		MaxFiles:             100000,
		MaxDepth:             64,
	}
	if profile.StrictArchiveLimits {
		defaults = ArchiveBounds{
			MaxArchiveBytes:      64 << 20,
			MaxDecompressedBytes: 512 << 20,
			MaxFiles:             50000,
			MaxDepth:             32,
		}
	}
	if bounds.MaxArchiveBytes > 0 {
		defaults.MaxArchiveBytes = bounds.MaxArchiveBytes
	}
	if bounds.MaxDecompressedBytes > 0 {
		defaults.MaxDecompressedBytes = bounds.MaxDecompressedBytes
	}
	if bounds.MaxFiles > 0 {
		defaults.MaxFiles = bounds.MaxFiles
	}
	if bounds.MaxDepth > 0 {
		defaults.MaxDepth = bounds.MaxDepth
	}
	return defaults
}
