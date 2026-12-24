package command

import (
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

type idOutput struct {
	ID string `json:"id"`
}

// jailOutputRecord is the documented structured jail model shared by table
// columns, JSON output and Go templates.
type jailOutputRecord struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	Image            string              `json:"image"`
	State            string              `json:"state"`
	RuntimeMode      string              `json:"runtime_mode"`
	Hostname         string              `json:"hostname"`
	Address          string              `json:"address"`
	Command          []string            `json:"command"`
	Entrypoint       []string            `json:"entrypoint"`
	User             string              `json:"user"`
	WorkDir          string              `json:"workdir"`
	Env              map[string]string   `json:"env"`
	Labels           map[string]string   `json:"labels"`
	Mounts           []jail.Mount        `json:"mounts"`
	Volumes          []string            `json:"volumes"`
	Ports            []jail.PortBinding  `json:"ports"`
	Resources        jail.ResourceConfig `json:"resources"`
	AppliedResources jail.ResourceConfig `json:"applied_resources"`
	RestartPolicy    jail.RestartPolicy  `json:"restart_policy"`
	ExitCode         *int                `json:"exit_code"`
	SizeBytes        *int64              `json:"size_bytes,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
	StartedAt        *time.Time          `json:"started_at"`
	FinishedAt       *time.Time          `json:"finished_at"`
}

func jailOutput(record jail.Jail) jailOutputRecord {
	return jailOutputRecord{
		ID:               record.ID,
		Name:             record.Name,
		Image:            jailImageName(record.Image),
		State:            string(record.State),
		RuntimeMode:      string(record.RuntimeMode),
		Hostname:         record.Hostname,
		Address:          record.Address,
		Command:          nonNilStrings(record.Command),
		Entrypoint:       nonNilStrings(record.Entrypoint),
		User:             record.User,
		WorkDir:          record.WorkDir,
		Env:              redactedEnv(record.Env),
		Labels:           nonNilMap(record.Labels),
		Mounts:           nonNilMounts(record.Mounts),
		Volumes:          jailVolumeNames(record.Mounts),
		Ports:            nonNilPorts(record.Ports),
		Resources:        record.Resources,
		AppliedResources: record.AppliedResources,
		RestartPolicy:    record.RestartPolicy,
		ExitCode:         record.ExitCode,
		CreatedAt:        record.CreatedAt,
		StartedAt:        record.StartedAt,
		FinishedAt:       record.FinishedAt,
	}
}

func jailImageName(ref jail.ImageRef) string {
	switch {
	case ref.Repository != "" && ref.Tag != "":
		return ref.Repository + ":" + ref.Tag
	case ref.Repository != "":
		return ref.Repository
	case ref.Tag != "":
		return ref.Tag
	case ref.Identity != "":
		return ref.Identity
	default:
		return ""
	}
}

func jailVolumeNames(mounts []jail.Mount) []string {
	names := make([]string, 0)
	for _, mount := range mounts {
		if mount.VolumeName != "" {
			names = append(names, mount.VolumeName)
		}
	}
	return names
}

func redactedEnv(values map[string]string) map[string]string {
	redacted := make(map[string]string, len(values))
	for key := range values {
		redacted[key] = "***"
	}
	return redacted
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return append([]string(nil), values...)
}

func nonNilMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func nonNilMounts(values []jail.Mount) []jail.Mount {
	if values == nil {
		return []jail.Mount{}
	}
	return append([]jail.Mount(nil), values...)
}

func nonNilPorts(values []jail.PortBinding) []jail.PortBinding {
	if values == nil {
		return []jail.PortBinding{}
	}
	return append([]jail.PortBinding(nil), values...)
}

func jailOutputs(records []jail.Jail) []jailOutputRecord {
	output := make([]jailOutputRecord, 0, len(records))
	for _, record := range records {
		output = append(output, jailOutput(record))
	}
	return output
}
