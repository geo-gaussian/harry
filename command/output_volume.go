package command

import (
	"sort"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

type nameOutput struct {
	Name string `json:"name"`
}

// volumeOutputRecord is the documented structured volume model, including
// derived in-use references from jail mounts.
type volumeOutputRecord struct {
	Name       string            `json:"name"`
	ID         string            `json:"id"`
	Driver     string            `json:"driver"`
	Dataset    string            `json:"dataset"`
	Mountpoint string            `json:"mountpoint"`
	Options    map[string]string `json:"options"`
	SizeBytes  int64             `json:"size_bytes"`
	Anonymous  bool              `json:"anonymous"`
	Labels     map[string]string `json:"labels"`
	Scope      string            `json:"scope"`
	CreatedAt  time.Time         `json:"created_at"`
	InUse      bool              `json:"in_use"`
	References []string          `json:"references"`
}

func volumeOutput(volume jail.Volume, jails []jail.Jail) volumeOutputRecord {
	references := volumeReferences(volume.Name, jails)
	output := volumeOutputRecord{
		Name:       volume.Name,
		ID:         volume.ID,
		Driver:     volume.Driver,
		Dataset:    volume.Dataset,
		Mountpoint: volume.Mountpoint,
		Options:    nonNilMap(volume.Options),
		SizeBytes:  volume.SizeBytes,
		Anonymous:  volume.Anonymous,
		Labels:     nonNilMap(volume.Labels),
		Scope:      volume.Scope,
		CreatedAt:  volume.CreatedAt,
		InUse:      len(references) > 0,
		References: references,
	}
	return output
}

func volumeReferences(name string, jails []jail.Jail) []string {
	references := make([]string, 0)
	for _, record := range jails {
		for _, mount := range record.Mounts {
			if mount.VolumeName == name {
				references = append(references, record.ID)
				break
			}
		}
	}
	sort.Strings(references)
	return references
}

func volumeOutputs(volumes []jail.Volume, jails []jail.Jail) []volumeOutputRecord {
	output := make([]volumeOutputRecord, 0, len(volumes))
	for _, volume := range volumes {
		output = append(output, volumeOutput(volume, jails))
	}
	return output
}
