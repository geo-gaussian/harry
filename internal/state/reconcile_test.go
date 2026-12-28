package state

import (
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name           string
		current        jail.State
		jailPresent    bool
		datasetPresent bool
		want           jail.State
		changed        bool
	}{
		{
			name:           "running, jail and dataset",
			current:        jail.StateRunning,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StateRunning,
		},
		{
			name:           "running, dataset only",
			current:        jail.StateRunning,
			jailPresent:    false,
			datasetPresent: true,
			want:           jail.StateStopped,
			changed:        true,
		},
		{
			name:           "running, nothing",
			current:        jail.StateRunning,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StateError,
			changed:        true,
		},
		{
			name:           "running, jail only",
			current:        jail.StateRunning,
			jailPresent:    true,
			datasetPresent: false,
			want:           jail.StateError,
			changed:        true,
		},
		{
			name:           "paused, jail and dataset",
			current:        jail.StatePaused,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StatePaused,
		},
		{
			name:           "paused, dataset only",
			current:        jail.StatePaused,
			jailPresent:    false,
			datasetPresent: true,
			want:           jail.StateStopped,
			changed:        true,
		},
		{
			name:           "paused, nothing",
			current:        jail.StatePaused,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StateError,
			changed:        true,
		},
		{
			name:           "creating, jail and dataset",
			current:        jail.StateCreating,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StatePartial,
			changed:        true,
		},
		{
			name:           "creating, nothing",
			current:        jail.StateCreating,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StatePartial,
			changed:        true,
		},
		{
			name:           "partial stays partial",
			current:        jail.StatePartial,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StatePartial,
		},
		{
			name:           "stopped, jail and dataset",
			current:        jail.StateStopped,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StateRunning,
			changed:        true,
		},
		{
			name:           "stopped, dataset only",
			current:        jail.StateStopped,
			jailPresent:    false,
			datasetPresent: true,
			want:           jail.StateStopped,
		},
		{
			name:           "stopped, nothing",
			current:        jail.StateStopped,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StateStopped,
		},
		{
			name:           "exited, jail and dataset",
			current:        jail.StateExited,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StateRunning,
			changed:        true,
		},
		{
			name:           "exited, nothing",
			current:        jail.StateExited,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StateExited,
		},
		{
			name:           "error is unchanged",
			current:        jail.StateError,
			jailPresent:    true,
			datasetPresent: true,
			want:           jail.StateError,
		},
		{
			name:           "removing is unchanged",
			current:        jail.StateRemoving,
			jailPresent:    false,
			datasetPresent: false,
			want:           jail.StateRemoving,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, changed := Classify(testCase.current, testCase.jailPresent, testCase.datasetPresent)
			if got != testCase.want {
				t.Errorf("Classify state = %q, want %q", got, testCase.want)
			}
			if changed != testCase.changed {
				t.Errorf("Classify changed = %v, want %v", changed, testCase.changed)
			}
		})
	}
}
