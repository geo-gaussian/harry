package state

import (
	"net"
	"path"
	"strings"
	"time"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func (f BuildsFile) validate(filePath string) error {
	if err := checkSchema(f.SchemaVersion, filePath); err != nil {
		return err
	}
	ids := make(map[string]bool, len(f.Builds))
	datasets := make(map[string]bool, len(f.Builds))
	jailNames := make(map[string]bool, len(f.Builds))
	configPaths := make(map[string]bool, len(f.Builds))
	addresses := make(map[string]bool, len(f.Builds))
	for _, record := range f.Builds {
		if ids[record.ID] {
			return corrupt(filePath, "build id %q appears more than once", record.ID)
		}
		ids[record.ID] = true
		if datasets[record.WorkingDataset] {
			return corrupt(filePath, "build dataset %q appears more than once", record.WorkingDataset)
		}
		datasets[record.WorkingDataset] = true
		if record.JailName != "" {
			if jailNames[record.JailName] {
				return corrupt(filePath, "build jail %q appears more than once", record.JailName)
			}
			jailNames[record.JailName] = true
		}
		if record.JailConfigPath != "" {
			if configPaths[record.JailConfigPath] {
				return corrupt(filePath, "build config %q appears more than once", record.JailConfigPath)
			}
			configPaths[record.JailConfigPath] = true
		}
		if record.Address != "" {
			if addresses[record.Address] {
				return corrupt(filePath, "build address %q appears more than once", record.Address)
			}
			addresses[record.Address] = true
		}
	}
	for _, record := range f.Builds {
		if err := validateBuildRecord(filePath, record); err != nil {
			return err
		}
	}
	if len(f.Builds) > 1 {
		return corrupt(filePath, "builds.json contains %d active builds; at most one is allowed", len(f.Builds))
	}
	return nil
}

func validateBuildRecord(filePath string, record jail.BuildRecord) error {
	if !jailIDPattern.MatchString(record.ID) {
		return corrupt(filePath, "build id %q is not ten lowercase hexadecimal characters", record.ID)
	}
	if strings.TrimSpace(record.SourcePath) == "" || hasControl(record.SourcePath) {
		return corrupt(filePath, "build %q has an invalid source path", record.ID)
	}
	if record.Mode != "docker" && record.Mode != "bsd" {
		return corrupt(filePath, "build %q has unknown mode %q", record.ID, record.Mode)
	}
	if record.Step < 0 {
		return corrupt(filePath, "build %q has a negative step", record.ID)
	}
	if strings.TrimSpace(record.Parent) == "" || hasControl(record.Parent) {
		return corrupt(filePath, "build %q has no parent", record.ID)
	}
	if !datasetUnderBuild(record.WorkingDataset, record.ID) {
		return corrupt(filePath, "build %q working dataset %q must be <root>/build/%s",
			record.ID, record.WorkingDataset, record.ID)
	}
	if record.StagingSnapshot != "" && record.StagingSnapshot != "layer" {
		return corrupt(filePath, "build %q staging snapshot %q must be layer", record.ID, record.StagingSnapshot)
	}
	if record.JailName != "" && record.JailName != "hp-build-"+record.ID {
		return corrupt(filePath, "build %q jail name %q must be hp-build-%s", record.ID, record.JailName, record.ID)
	}
	if record.JailConfigPath != "" && !buildConfigPath(record.JailConfigPath, record.ID) {
		return corrupt(filePath, "build %q config path %q must be under <data_dir>/build/%s.conf",
			record.ID, record.JailConfigPath, record.ID)
	}
	if record.Address != "" {
		ip := net.ParseIP(record.Address)
		if ip == nil || ip.To4() == nil {
			return corrupt(filePath, "build %q address %q is not IPv4", record.ID, record.Address)
		}
	}
	if record.StartedAt.IsZero() || record.UpdatedAt.IsZero() {
		return corrupt(filePath, "build %q is missing timestamps", record.ID)
	}
	if record.StartedAt.Location() != time.UTC || record.UpdatedAt.Location() != time.UTC {
		return corrupt(filePath, "build %q timestamps must be UTC", record.ID)
	}
	if record.UpdatedAt.Before(record.StartedAt) {
		return corrupt(filePath, "build %q updated before it started", record.ID)
	}
	return nil
}

func datasetUnderBuild(dataset, id string) bool {
	if dataset == "" || path.Clean(dataset) != dataset || hasControl(dataset) {
		return false
	}
	return path.Base(dataset) == id && path.Base(path.Dir(dataset)) == "build" &&
		path.Dir(path.Dir(dataset)) != "."
}

func buildConfigPath(configPath, id string) bool {
	if configPath == "" || !path.IsAbs(configPath) || path.Clean(configPath) != configPath ||
		hasControl(configPath) || !strings.HasSuffix(configPath, ".conf") {
		return false
	}
	return path.Base(configPath) == id+".conf" && path.Base(path.Dir(configPath)) == "build" &&
		path.Dir(path.Dir(configPath)) != "/"
}

func hasControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}
