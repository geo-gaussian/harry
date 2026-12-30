package helper

import (
	"fmt"
	"path/filepath"

	"github.com/geo-gaussian/harry/internal/vnet"
)

const (
	// NetworksFileName is the helper-authoritative network state document.
	NetworksFileName = "networks.json"
	// NetworksSchemaVersion is the networks.json schema version.
	NetworksSchemaVersion = 1
)

// NetworksFile is the root-private networks.json state document.
type NetworksFile struct {
	SchemaVersion int                  `json:"schema_version"`
	Networks      []vnet.NetworkRecord `json:"networks"`
}

// Validate checks every network record and rejects duplicate or overlapping
// entries.
func (file NetworksFile) Validate() error {
	if file.SchemaVersion != NetworksSchemaVersion {
		return fmt.Errorf("%w: unsupported networks schema version %d",
			ErrStateInvalid, file.SchemaVersion)
	}
	seen := make([]vnet.NetworkRecord, 0, len(file.Networks))
	for _, network := range file.Networks {
		if err := vnet.ValidateNetwork(network); err != nil {
			return fmt.Errorf("%w: %v", ErrStateInvalid, err)
		}
		if err := vnet.ValidateNetworkOverlaps(network, seen, nil); err != nil {
			return fmt.Errorf("%w: %v", ErrStateInvalid, err)
		}
		seen = append(seen, network)
	}
	return nil
}

// LoadNetworks reads and validates networks.json.
func (s *HelperState) LoadNetworks() (NetworksFile, error) {
	empty := NetworksFile{SchemaVersion: NetworksSchemaVersion}
	return loadStateDocument(s, NetworksFileName, empty, NetworksFile.Validate)
}

// SaveNetworks validates and atomically replaces networks.json.
func (s *HelperState) SaveNetworks(file NetworksFile) error {
	file.SchemaVersion = NetworksSchemaVersion
	if err := file.Validate(); err != nil {
		return err
	}
	return writeStateJSON(filepath.Join(s.dir, NetworksFileName), file)
}
