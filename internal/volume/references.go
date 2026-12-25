package volume

import (
	"sort"

	"github.com/geo-gaussian/harry/internal/jail"
)

func References(name string, jails []jail.Jail) []string {
	references := make([]string, 0)
	for _, record := range matchingJails(name, jails) {
		references = append(references, record.ID)
	}
	sort.Strings(references)
	return references
}

func referencingJails(name string, jails []jail.Jail) []string {
	references := make([]string, 0)
	for _, record := range matchingJails(name, jails) {
		label := record.ID
		if record.Name != "" {
			label = record.Name + " (" + record.ID + ")"
		}
		references = append(references, label)
	}
	sort.Strings(references)
	return references
}

func volumeIsReferenced(name string, jails []jail.Jail) bool {
	return len(matchingJails(name, jails)) > 0
}

func matchingJails(name string, jails []jail.Jail) []jail.Jail {
	matches := make([]jail.Jail, 0)
	for _, record := range jails {
		for _, mount := range record.Mounts {
			if mount.VolumeName == name {
				matches = append(matches, record)
				break
			}
		}
	}
	return matches
}
