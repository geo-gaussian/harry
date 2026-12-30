package helper

import (
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
)

// ObserveStatsParams is the closed helper jail stats request.
type ObserveStatsParams struct {
	Jails []jail.Jail `json:"jails"`
	Refs  []string    `json:"refs,omitempty"`
	All   bool        `json:"all,omitempty"`
}

// ObserveStatsResult reports jail resource statistics.
type ObserveStatsResult struct {
	Records []observe.StatsRecord `json:"records"`
}

// ObserveDFParams is the closed helper disk usage request snapshot.
type ObserveDFParams struct {
	Images  state.ImagesFile  `json:"images"`
	Jails   state.JailsFile   `json:"jails"`
	Volumes state.VolumesFile `json:"volumes"`
}

// ObserveDFResult reports typed disk usage sections.
type ObserveDFResult struct {
	Usage observe.DiskUsage `json:"usage"`
}

// ObserveSystemParams is the closed helper host information request.
type ObserveSystemParams struct {
	Version string `json:"version,omitempty"`
}

// ObserveSystemResult reports host information with availability states.
type ObserveSystemResult struct {
	Info observe.HostInfo `json:"info"`
}
