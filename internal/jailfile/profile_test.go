package jailfile

import "testing"

func TestProfileForModes(t *testing.T) {
	docker := ProfileFor(ModeDocker)
	if docker.Mode != ModeDocker || docker.RejectSourceEscapes || docker.RejectRootEscapes ||
		docker.IgnoreImplicitTarOwnership || docker.StripImplicitSpecialBits ||
		docker.WarnExplicitSpecialBits || docker.StrictArchiveLimits {
		t.Errorf("Docker profile = %+v", docker)
	}
	if docker.DefaultUID != 0 || docker.DefaultGID != 0 {
		t.Errorf("Docker defaults = %d:%d", docker.DefaultUID, docker.DefaultGID)
	}

	bsd := ProfileFor(ModeBSD)
	if bsd.Mode != ModeBSD || !bsd.RejectSourceEscapes || !bsd.RejectRootEscapes ||
		!bsd.IgnoreImplicitTarOwnership || !bsd.StripImplicitSpecialBits ||
		!bsd.WarnExplicitSpecialBits || !bsd.StrictArchiveLimits {
		t.Errorf("BSD profile = %+v", bsd)
	}
	if bsd.DefaultUID != 0 || bsd.DefaultGID != 0 {
		t.Errorf("BSD defaults = %d:%d", bsd.DefaultUID, bsd.DefaultGID)
	}

	unknown := ProfileFor(Mode("other"))
	if unknown.Mode != ModeBSD || !unknown.StrictArchiveLimits {
		t.Errorf("unknown mode profile = %+v, want BSD safety defaults", unknown)
	}
}
