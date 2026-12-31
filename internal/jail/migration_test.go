package jail

import (
	"errors"
	"strings"
	"testing"
)

func TestRequireVNETNetwork(t *testing.T) {
	endpoint := NetworkEndpoint{
		NetworkID: "a1b2c3d4e5", NetworkName: "harry",
		EpairHost: "hv12345678a", EpairJail: "hv12345678b", IPAddress: "10.60.0.2",
	}
	if NetworkModeVNET != "vnet" {
		t.Fatalf("NetworkModeVNET = %q", NetworkModeVNET)
	}
	if err := RequireVNETNetwork(Jail{Name: "web", NetworkMode: NetworkModeVNET,
		Networks: []NetworkEndpoint{endpoint}}); err != nil {
		t.Fatalf("VNET record error = %v", err)
	}
	if err := RequireVNETNetwork(Jail{Name: "web", NetworkMode: NetworkModeVNET}); !errors.Is(
		err, ErrInvalidParams) {
		t.Fatalf("VNET without endpoints error = %v", err)
	}
	err := RequireVNETNetwork(Jail{Name: "legacy", NetworkMode: NetworkLoopbackAlias})
	if !errors.Is(err, ErrLegacyLoopback) || !strings.Contains(err.Error(), MigrationGuide) ||
		!strings.Contains(err.Error(), LegacyJailsPath) || !strings.Contains(err.Error(), "legacy") {
		t.Fatalf("legacy loopback error = %v", err)
	}
	if err := RequireVNETNetwork(Jail{Name: "web", NetworkMode: "other"}); !errors.Is(
		err, ErrInvalidParams) {
		t.Fatalf("unknown mode error = %v", err)
	}
}
