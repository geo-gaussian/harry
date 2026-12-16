package jailfile

// Profile describes the documented differences between strict Docker mode and
// BSD mode. Copy, archive and permission steps use these policies so both
// profiles share the grammar and runtime rules while BSD applies stricter
// safety and FreeBSD defaults.
type Profile struct {
	Mode                       Mode
	RejectSourceEscapes        bool
	RejectRootEscapes          bool
	DefaultUID                 int
	DefaultGID                 int
	IgnoreImplicitTarOwnership bool
	StripImplicitSpecialBits   bool
	WarnExplicitSpecialBits    bool
	StrictArchiveLimits        bool
}

// ProfileFor returns the profile policy for a resolved mode.
func ProfileFor(mode Mode) Profile {
	if mode == ModeDocker {
		return Profile{
			Mode:       ModeDocker,
			DefaultUID: 0,
			DefaultGID: 0,
		}
	}
	return Profile{
		Mode:                       ModeBSD,
		RejectSourceEscapes:        true,
		RejectRootEscapes:          true,
		DefaultUID:                 0,
		DefaultGID:                 0,
		IgnoreImplicitTarOwnership: true,
		StripImplicitSpecialBits:   true,
		WarnExplicitSpecialBits:    true,
		StrictArchiveLimits:        true,
	}
}
