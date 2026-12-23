// Package state persists jail, image, volume and port metadata as versioned
// JSON documents and an append-only event log.
//
// Writes replace a whole document through a temporary file, fsync and rename,
// so a crash leaves either the old file or the new one. A reader never mutates
// a document it failed to parse, and an exclusive flock serialises writers.
package state

import (
	"context"
	"errors"
	"time"
)

const (
	// SchemaVersion is the legacy Phase 1/2 version accepted for reads and the
	// unchanged version of ports.json and events.jsonl.
	SchemaVersion = 1
	// JailsSchemaVersion is the Phase 3 jails.json schema.
	JailsSchemaVersion = 2
	// ImagesSchemaVersion is the Phase 3 images and layers schema.
	ImagesSchemaVersion = 3
	// VolumesSchemaVersion is the volumes.json schema.
	VolumesSchemaVersion = 1
	// BuildsSchemaVersion is the builds.json schema.
	BuildsSchemaVersion = 1
	// imagesSchemaVersionV2 is the legacy Phase 2 images schema.
	imagesSchemaVersionV2 = 2
)

// File names below the data directory.
const (
	JailsName   = "jails.json"
	ImagesName  = "images.json"
	VolumesName = "volumes.json"
	BuildsName  = "builds.json"
	PortsName   = "ports.json"
	EventsName  = "events.jsonl"
	LockName    = "state.lock"
)

// Error classes reported by the store.
var (
	// ErrLocked reports that another process holds the state lock.
	ErrLocked = errors.New("state lock is held")
	// ErrStateCorrupt reports a parse or required-field failure.
	ErrStateCorrupt = errors.New("state file is corrupt")
	// ErrSchemaTooNew reports an unknown higher schema version.
	ErrSchemaTooNew = errors.New("state schema is newer than this binary")
	// ErrInvalidEvent reports an event that cannot be appended.
	ErrInvalidEvent = errors.New("event is invalid")
	// ErrEncodingVersion reports an image dataset whose encoding version is
	// newer than this binary understands.
	ErrEncodingVersion = errors.New("unknown encoding version")
	// ErrBuildCleanup reports a build cleanup that could not release a resource.
	ErrBuildCleanup = errors.New("build cleanup failed")
)

// Unlock releases the state lock.
type Unlock func() error

// Event outcomes.
const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
	OutcomeWarning = "warning"
)

// Event is one line of events.jsonl. Detail is optional and never contains
// environment values, image contents or secrets.
type Event struct {
	SchemaVersion int            `json:"schema_version"`
	Timestamp     time.Time      `json:"timestamp"`
	Action        string         `json:"action"`
	Subject       string         `json:"subject"`
	Outcome       string         `json:"outcome"`
	Detail        map[string]any `json:"detail,omitempty"`
}

// Store persists the versioned domain records.
type Store interface {
	Lock(ctx context.Context) (Unlock, error)
	LoadJails(ctx context.Context) (JailsFile, error)
	SaveJails(ctx context.Context, file JailsFile) error
	LoadImages(ctx context.Context) (ImagesFile, error)
	SaveImages(ctx context.Context, file ImagesFile) error
	LoadVolumes(ctx context.Context) (VolumesFile, error)
	SaveVolumes(ctx context.Context, file VolumesFile) error
	LoadBuilds(ctx context.Context) (BuildsFile, error)
	SaveBuilds(ctx context.Context, file BuildsFile) error
	LoadPorts(ctx context.Context) (PortsFile, error)
	SavePorts(ctx context.Context, file PortsFile) error
	AppendEvent(ctx context.Context, event Event) error
}
