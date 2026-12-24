package command

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/format"
	"github.com/geo-gaussian/harry-potter/internal/image"
	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/runner"
	"github.com/geo-gaussian/harry-potter/internal/zfs"
	"github.com/spf13/cobra"
)

var (
	errInspectNotFound  = errors.New("inspect target not found")
	errInspectAmbiguous = errors.New("inspect target is ambiguous")
)

type inspectEntry struct {
	Type    string
	Name    string
	Record  any
	dataset string
}

type inspectService interface {
	Inspect(ctx context.Context, refs []string, kind string, size bool) ([]inspectEntry, error)
}

// inspectFactory is a seam so command tests never touch host state.
var inspectFactory = func() (inspectService, error) {
	jails, err := listFactory()
	if err != nil {
		return nil, err
	}
	images, err := imagesFactory()
	if err != nil {
		return nil, err
	}
	volumes, err := volumeFactory()
	if err != nil {
		return nil, err
	}
	return &inspector{
		jails: jails, images: images, volumes: volumes, datasets: zfs.New(runner.New()),
	}, nil
}

type inspector struct {
	jails    listService
	images   imagesService
	volumes  volumeService
	datasets zfs.Manager
}

func (i *inspector) Inspect(ctx context.Context, refs []string, kind string, size bool) ([]inspectEntry, error) {
	needJails, needImages, needVolumes := false, false, false
	switch kind {
	case "":
		needJails, needImages, needVolumes = true, true, true
	case "jail":
		needJails = true
	case "image":
		needImages = true
	case "volume":
		needVolumes = true
	default:
		return nil, fmt.Errorf("unknown inspect kind %q", kind)
	}
	var jails []jail.Jail
	var images []jail.Image
	var volumes []volumeOutputRecord
	var err error
	if needJails {
		if jails, err = i.jails.List(ctx, true); err != nil {
			return nil, fmt.Errorf("loading jails: %w", err)
		}
	}
	if needImages {
		if images, err = i.images.List(ctx); err != nil {
			return nil, fmt.Errorf("loading images: %w", err)
		}
	}
	if needVolumes {
		if volumes, err = i.volumes.List(ctx); err != nil {
			return nil, fmt.Errorf("loading volumes: %w", err)
		}
	}

	entries := make([]inspectEntry, 0, len(refs))
	for _, ref := range refs {
		matches := make([]inspectEntry, 0, 1)
		if needJails {
			for _, record := range jails {
				if record.ID == ref || record.Name == ref {
					entry := inspectEntry{Type: "jail", Name: record.Name, Record: jailOutput(record), dataset: record.Dataset}
					matches = append(matches, entry)
				}
			}
		}
		if needImages {
			record, lookupErr := image.Lookup(images, ref)
			switch {
			case lookupErr == nil:
				output := imageOutput(record)
				matches = append(matches, inspectEntry{
					Type: "image", Name: imageIdentityValue(output), Record: output,
				})
			case errors.Is(lookupErr, image.ErrAmbiguousImage):
				return nil, fmt.Errorf("%w: %s", errInspectAmbiguous, ref)
			case kind == "image":
				return nil, lookupErr
			}
		}
		if needVolumes {
			for _, record := range volumes {
				if record.Name == ref || record.ID == ref {
					matches = append(matches, inspectEntry{Type: "volume", Name: record.Name, Record: record})
				}
			}
		}
		switch len(matches) {
		case 0:
			return nil, fmt.Errorf("%w: %s", errInspectNotFound, ref)
		case 1:
			entry := matches[0]
			if size && entry.Type == "jail" {
				if entry, err = i.jailWithSize(ctx, entry); err != nil {
					return nil, err
				}
			}
			entries = append(entries, entry)
		default:
			return nil, fmt.Errorf("%w: %s", errInspectAmbiguous, ref)
		}
	}
	return entries, nil
}

func (i *inspector) jailWithSize(ctx context.Context, entry inspectEntry) (inspectEntry, error) {
	record, ok := entry.Record.(jailOutputRecord)
	if !ok {
		return inspectEntry{}, fmt.Errorf("inspect jail %s has no output record", entry.Name)
	}
	if record.ID == "" || i.datasets == nil {
		return entry, nil
	}
	raw, err := i.datasets.GetProperty(ctx, entry.dataset, "used")
	if err != nil {
		return inspectEntry{}, fmt.Errorf("reading size of jail %s: %w", entry.Name, err)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || size < 0 {
		return inspectEntry{}, fmt.Errorf("jail %s reported invalid size %q", entry.Name, raw)
	}
	record.SizeBytes = &size
	entry.Record = record
	return entry, nil
}

func inspectMaps(entries []inspectEntry) []map[string]any {
	records := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		record := recordFields(entry.Record)
		record["type"] = entry.Type
		records = append(records, record)
	}
	return records
}

func recordFields(record any) map[string]any {
	value := reflect.ValueOf(record)
	recordType := value.Type()
	fields := make(map[string]any, recordType.NumField())
	for index := 0; index < recordType.NumField(); index++ {
		field := recordType.Field(index)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = strings.ToLower(field.Name)
		}
		fields[name] = value.Field(index).Interface()
	}
	return fields
}

func runInspect(invoked *cobra.Command, args []string) error {
	return runInspectKind(invoked, args, "")
}

func runJailInspect(invoked *cobra.Command, args []string) error {
	return runInspectKind(invoked, args, "jail")
}

func runImageInspect(invoked *cobra.Command, args []string) error {
	return runInspectKind(invoked, args, "image")
}

func runInspectKind(invoked *cobra.Command, args []string, kind string) error {
	if len(args) == 0 {
		return fmt.Errorf("inspect requires at least one target")
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	size, _ := invoked.Flags().GetBool("size")
	service, err := inspectFactory()
	if err != nil {
		return err
	}
	entries, err := service.Inspect(invoked.Context(), args, kind, size)
	if err != nil {
		return err
	}
	records := inspectMaps(entries)
	columns := inspectColumns(kind)
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, columns, records)
}

func inspectColumns(kind string) []format.Column {
	switch kind {
	case "jail":
		return jailInspectColumns()
	case "image":
		return imageInspectColumns()
	case "volume":
		return volumeInspectColumns()
	default:
		return inspectColumnsMixed()
	}
}

func inspectColumnsMixed() []format.Column {
	return []format.Column{
		{Header: "TYPE", Field: "type"},
		{Header: "NAME", Field: "name", Format: dashCell},
		{Header: "SUMMARY", Field: "", Format: inspectSummaryCell},
	}
}

func jailInspectColumns() []format.Column {
	return []format.Column{
		{Header: "ID", Field: "id"},
		{Header: "NAME", Field: "name"},
		{Header: "IMAGE", Field: "image", Format: dashCell},
		{Header: "STATE", Field: "state"},
		{Header: "RUNTIME", Field: "runtime_mode", Format: dashCell},
		{Header: "HOSTNAME", Field: "hostname", Format: dashCell},
		{Header: "ADDRESS", Field: "address", Format: dashCell},
		{Header: "PORTS", Field: "ports", Format: portsCell},
		{Header: "RESOURCES", Field: "resources", Format: resourceCell},
		{Header: "APPLIED", Field: "applied_resources", Format: resourceCell},
		{Header: "SIZE", Field: "size_bytes", Format: humanSizeCell},
	}
}

func imageInspectColumns() []format.Column {
	return []format.Column{
		{Header: "IDENTITY", Field: "", Format: imageIdentityCell},
		{Header: "KIND", Field: "kind", Format: dashCell},
		{Header: "DIGEST", Field: "digest", Format: shortDigestCell},
		{Header: "ARCH", Field: "architecture", Format: dashCell},
		{Header: "RELEASE", Field: "release", Format: dashCell},
		{Header: "SIZE", Field: "size_bytes", Format: humanSizeCell},
		{Header: "ENV", Field: "config.env", Format: mapCell},
		{Header: "EXPOSE", Field: "config.expose", Format: listCell},
		{Header: "WORKDIR", Field: "config.workdir", Format: dashCell},
		{Header: "USER", Field: "config.user", Format: dashCell},
		{Header: "SHELL", Field: "config.shell", Format: listCell},
		{Header: "ENTRYPOINT", Field: "config.entrypoint", Format: commandCell},
		{Header: "CMD", Field: "config.cmd", Format: commandCell},
		{Header: "LABELS", Field: "config.labels", Format: mapCell},
		{Header: "MAINTAINER", Field: "config.maintainer", Format: dashCell},
		{Header: "STOP_SIGNAL", Field: "config.stop_signal", Format: dashCell},
		{Header: "HEALTHCHECK", Field: "config.healthcheck", Format: healthcheckCell},
		{Header: "VOLUMES", Field: "config.volumes", Format: listCell},
	}
}

func inspectSummaryCell(row any) string {
	switch cellString(cellValue(row, "type")) {
	case "jail":
		return joinNonEmpty(" ",
			cellString(cellValue(row, "state")),
			cellString(cellValue(row, "image")),
			cellString(cellValue(row, "address")),
		)
	case "image":
		identity := cellString(cellValue(row, "identity"))
		if identity == "" {
			identity = imageIdentityCell(row)
		}
		return joinNonEmpty(" ", identity, cellString(cellValue(row, "kind")), cellString(cellValue(row, "digest")))
	case "volume":
		return joinNonEmpty(" ", cellString(cellValue(row, "mountpoint")), cellString(cellValue(row, "driver")))
	default:
		return "-"
	}
}

func joinNonEmpty(separator string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			parts = append(parts, value)
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, separator)
}
