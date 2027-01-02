package command

import (
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

type identityOutput struct {
	Identity string `json:"identity"`
}

type layerOutput struct {
	Layer string `json:"layer"`
}

type imageOutputRecord struct {
	ID           string                  `json:"id"`
	Identity     string                  `json:"identity"`
	Repository   string                  `json:"repository"`
	Tag          string                  `json:"tag"`
	Digest       string                  `json:"digest"`
	Kind         jail.ImageKind          `json:"kind"`
	BaseImage    string                  `json:"base_image"`
	Layers       []string                `json:"layers"`
	SizeBytes    int64                   `json:"size_bytes"`
	Architecture string                  `json:"architecture"`
	Release      string                  `json:"release"`
	SourceURL    string                  `json:"source_url"`
	Checksum     string                  `json:"checksum"`
	CreatedAt    time.Time               `json:"created_at"`
	Config       imageConfigOutputRecord `json:"config"`
	Labels       map[string]string       `json:"labels"`
}

type imageConfigOutputRecord struct {
	Env                map[string]string `json:"env"`
	Expose             []string          `json:"expose"`
	WorkDir            string            `json:"workdir"`
	User               string            `json:"user"`
	Shell              []string          `json:"shell"`
	Entrypoint         *jail.CommandSpec `json:"entrypoint"`
	Cmd                *jail.CommandSpec `json:"cmd"`
	Labels             map[string]string `json:"labels"`
	Maintainer         string            `json:"maintainer"`
	StopSignal         string            `json:"stop_signal"`
	Healthcheck        *jail.Healthcheck `json:"healthcheck"`
	HealthcheckCleared bool              `json:"healthcheck_cleared"`
	Volumes            []string          `json:"volumes"`
}

func imageOutput(record jail.Image) imageOutputRecord {
	record.ApplyDefaults()
	config := record.Config.Clone()
	return imageOutputRecord{
		ID:           record.ID,
		Identity:     record.Identity,
		Repository:   record.Repository,
		Tag:          record.Tag,
		Digest:       record.Digest,
		Kind:         record.Kind,
		BaseImage:    record.BaseImage,
		Layers:       nonNilStrings(record.Layers),
		SizeBytes:    record.SizeBytes,
		Architecture: record.Architecture,
		Release:      record.Release,
		SourceURL:    redactSecrets(record.SourceURL),
		Checksum:     record.Checksum,
		CreatedAt:    record.CreatedAt,
		Labels:       nonNilMap(record.Labels),
		Config: imageConfigOutputRecord{
			Env:                redactedEnv(config.Env),
			Expose:             nonNilStrings(config.Expose),
			WorkDir:            config.WorkDir,
			User:               config.User,
			Shell:              nonNilStrings(config.Shell),
			Entrypoint:         config.Entrypoint,
			Cmd:                config.Cmd,
			Labels:             nonNilMap(config.Labels),
			Maintainer:         config.Maintainer,
			StopSignal:         config.StopSignal,
			Healthcheck:        config.Healthcheck,
			HealthcheckCleared: config.HealthcheckCleared,
			Volumes:            nonNilStrings(config.Volumes),
		},
	}
}

func imageIdentityValue(record imageOutputRecord) string {
	if record.Identity != "" {
		return record.Identity
	}
	if record.Repository != "" && record.Tag != "" {
		return record.Repository + ":" + record.Tag
	}
	if record.Repository != "" {
		return record.Repository
	}
	if record.Tag != "" {
		return record.Tag
	}
	return "-"
}

func imageOutputs(records []jail.Image) []imageOutputRecord {
	output := make([]imageOutputRecord, 0, len(records))
	for _, record := range records {
		output = append(output, imageOutput(record))
	}
	return output
}
