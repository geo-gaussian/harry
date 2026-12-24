package state

import "github.com/geo-gaussian/harry-potter/internal/jail"

// Classify corrects one jail record against the host. The caller matches the
// record to a running jail by its stored name and JID and confirms the dataset
// with zfs list; the dataset path is never an identity key.
//
// It returns the corrected state and whether the record changed.
func Classify(current jail.State, jailPresent, datasetPresent bool) (jail.State, bool) {
	switch current {
	case jail.StateRunning, jail.StatePaused:
		switch {
		case jailPresent && datasetPresent:
			return current, false
		case datasetPresent:
			return jail.StateStopped, true
		default:
			return jail.StateError, true
		}
	case jail.StateCreating:
		return jail.StatePartial, true
	case jail.StatePartial:
		return current, false
	case jail.StateStopped, jail.StateExited:
		if jailPresent && datasetPresent {
			return jail.StateRunning, true
		}
		return current, false
	default:
		return current, false
	}
}
