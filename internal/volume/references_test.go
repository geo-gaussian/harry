package volume

import (
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestReferencesAcrossJailMounts(t *testing.T) {
	jails := []jail.Jail{
		{ID: "bbbbbbbbbb", Name: "web", Mounts: []jail.Mount{{VolumeName: "data"}, {VolumeName: "data"}}},
		{ID: "aaaaaaaaaa", Name: "db", Mounts: []jail.Mount{{VolumeName: "data"}}},
		{ID: "cccccccccc", Mounts: []jail.Mount{{VolumeName: "other"}, {VolumeName: "data"}}},
		{ID: "dddddddddd", Name: "empty"},
	}
	if got := strings.Join(References("data", jails), ","); got != "aaaaaaaaaa,bbbbbbbbbb,cccccccccc" {
		t.Errorf("References = %s", got)
	}
	if got := strings.Join(referencingJails("data", jails), ","); got != "cccccccccc,db (aaaaaaaaaa),web (bbbbbbbbbb)" {
		t.Errorf("referencingJails = %s", got)
	}
	if len(References("missing", jails)) != 0 || volumeIsReferenced("missing", jails) ||
		!volumeIsReferenced("data", jails) {
		t.Error("missing or referenced volume classification mismatch")
	}
}
