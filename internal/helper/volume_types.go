package helper

import "github.com/geo-gaussian/harry/internal/jail"

// VolumeCreateParams is the closed helper volume creation request.
type VolumeCreateParams struct {
	DatasetRoot string            `json:"dataset_root"`
	Name        string            `json:"name,omitempty"`
	Driver      string            `json:"driver,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
	Anonymous   bool              `json:"anonymous,omitempty"`
}

// VolumeResult reports one helper volume record.
type VolumeResult struct {
	Volume jail.Volume `json:"volume"`
}

// VolumeRemoveParams is the closed helper volume removal request.
type VolumeRemoveParams struct {
	DatasetRoot string `json:"dataset_root"`
	ID          string `json:"id,omitempty"`
	Ref         string `json:"ref"`
}

// VolumeMountParams is the closed helper mount validation and mount request.
type VolumeMountParams struct {
	DatasetRoot  string       `json:"dataset_root"`
	Root         string       `json:"root,omitempty"`
	Mounts       []jail.Mount `json:"mounts"`
	ValidateOnly bool         `json:"validate_only,omitempty"`
}

// VolumeUnmountParams is the closed helper unmount request.
type VolumeUnmountParams struct {
	DatasetRoot string       `json:"dataset_root"`
	Root        string       `json:"root"`
	Mounts      []jail.Mount `json:"mounts"`
}

// VolumePruneParams is the closed helper volume prune request.
type VolumePruneParams struct {
	DatasetRoot string   `json:"dataset_root"`
	Refs        []string `json:"refs"`
}

// VolumePruneResult reports removed volumes and failed references.
type VolumePruneResult struct {
	Removed []jail.Volume `json:"removed"`
	Failed  []string      `json:"failed,omitempty"`
}
