package ops

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/host"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type observeBackend interface {
	Stats(
		ctx context.Context, params helper.ObserveStatsParams,
	) ([]observe.StatsRecord, error)
	DiskUsage(
		ctx context.Context, params helper.ObserveDFParams, policy *helper.Policy,
	) (observe.DiskUsage, error)
	HostInfo(
		ctx context.Context, params helper.ObserveSystemParams, policy *helper.Policy,
	) (observe.HostInfo, error)
}

type observeOperations struct {
	runner   runner.CommandRunner
	datasets zfs.Manager
	prober   host.Prober
}

// ObserveHandler exposes closed synchronous read-only observe operations.
type ObserveHandler struct {
	backend observeBackend
}

// NewObserveHandler returns production observe operations rooted in the helper.
func NewObserveHandler(commandRunner runner.CommandRunner) (*ObserveHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("observe handler requires a command runner")
	}
	return &ObserveHandler{backend: &observeOperations{
		runner: commandRunner, datasets: zfs.New(commandRunner), prober: host.NewProber(commandRunner),
	}}, nil
}

// Register adds observe.stats, observe.df and observe.system to registry.
func (h *ObserveHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("observe handler is not configured")
	}
	handlers := map[string]Handler{
		"observe.stats":  HandlerFunc(h.stats),
		"observe.df":     HandlerFunc(h.diskUsage),
		"observe.system": HandlerFunc(h.hostInfo),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *ObserveHandler) stats(ctx context.Context, call *Call) (any, error) {
	var params helper.ObserveStatsParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	visibility, err := observeVisibilityFor(call)
	if err != nil {
		return nil, observeOperationError(err)
	}
	params.Jails = visibility.filterJails(params.Jails)
	records, err := h.backend.Stats(ctx, params)
	if err != nil {
		return nil, observeOperationError(err)
	}
	return helper.ObserveStatsResult{Records: records}, nil
}

func (h *ObserveHandler) diskUsage(ctx context.Context, call *Call) (any, error) {
	var params helper.ObserveDFParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	visibility, err := observeVisibilityFor(call)
	if err != nil {
		return nil, observeOperationError(err)
	}
	params.Images.Images = visibility.filterImages(params.Images.Images)
	params.Jails.Jails = visibility.filterJails(params.Jails.Jails)
	params.Volumes.Volumes = visibility.filterVolumes(params.Volumes.Volumes)
	usage, err := h.backend.DiskUsage(ctx, params, call.Framework.Policy())
	if err != nil {
		return nil, observeOperationError(err)
	}
	return helper.ObserveDFResult{Usage: usage}, nil
}

func (h *ObserveHandler) hostInfo(ctx context.Context, call *Call) (any, error) {
	var params helper.ObserveSystemParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	info, err := h.backend.HostInfo(ctx, params, call.Framework.Policy())
	if err != nil {
		return nil, observeOperationError(err)
	}
	return helper.ObserveSystemResult{Info: info}, nil
}

type observeRequestStore struct {
	state.Store
	images  state.ImagesFile
	jails   state.JailsFile
	volumes state.VolumesFile
}

func (s *observeRequestStore) LoadImages(ctx context.Context) (state.ImagesFile, error) {
	if err := ctx.Err(); err != nil {
		return state.ImagesFile{}, err
	}
	return s.images, nil
}

func (s *observeRequestStore) LoadJails(ctx context.Context) (state.JailsFile, error) {
	if err := ctx.Err(); err != nil {
		return state.JailsFile{}, err
	}
	return s.jails, nil
}

func (s *observeRequestStore) LoadVolumes(ctx context.Context) (state.VolumesFile, error) {
	if err := ctx.Err(); err != nil {
		return state.VolumesFile{}, err
	}
	return s.volumes, nil
}

type observeZFS struct {
	zfs.Manager
	policy *helper.Policy
}

func (m observeZFS) GetProperty(ctx context.Context, dataset, key string) (string, error) {
	if m.policy == nil || !datasetManaged(m.policy, dataset) {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeUnauthorized, Message: "dataset is not in a managed root",
		}
	}
	return m.Manager.GetProperty(ctx, dataset, key)
}

type observeVisibility struct {
	root    bool
	jails   map[string]struct{}
	images  map[string]struct{}
	volumes map[string]struct{}
}

func observeVisibilityFor(call *Call) (observeVisibility, error) {
	if call == nil || call.Framework == nil || call.Framework.State() == nil {
		return observeVisibility{}, fmt.Errorf("%w: helper state is unavailable", observe.ErrUnavailable)
	}
	view := observeVisibility{
		root:    call.Peer.UID == 0,
		jails:   make(map[string]struct{}),
		images:  make(map[string]struct{}),
		volumes: make(map[string]struct{}),
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return observeVisibility{}, fmt.Errorf("%w: ownership state is unavailable", observe.ErrUnavailable)
	}
	if view.root {
		return view, nil
	}
	for _, record := range ownership.Records {
		if record.OwnerUID != call.Peer.UID {
			continue
		}
		var target map[string]struct{}
		switch record.Kind {
		case "jail":
			target = view.jails
		case "image":
			target = view.images
		case "volume":
			target = view.volumes
		default:
			continue
		}
		if record.ID != "" {
			target[record.ID] = struct{}{}
		}
		if record.Name != "" {
			target[record.Name] = struct{}{}
		}
	}
	return view, nil
}

func (v observeVisibility) filterJails(records []jail.Jail) []jail.Jail {
	if v.root || len(records) == 0 {
		return records
	}
	visible := make([]jail.Jail, 0, len(records))
	for _, record := range records {
		if !v.matches(v.jails, record.ID, record.Name) {
			continue
		}
		visible = append(visible, record)
	}
	return visible
}

func (v observeVisibility) filterImages(records []jail.Image) []jail.Image {
	if v.root || len(records) == 0 {
		return records
	}
	visible := make([]jail.Image, 0, len(records))
	for _, record := range records {
		keys := []string{record.Identity, record.ID}
		if record.Repository != "" && record.Tag != "" {
			keys = append(keys, record.Repository+":"+record.Tag)
		}
		if !v.matches(v.images, keys...) {
			continue
		}
		visible = append(visible, record)
	}
	return visible
}

func (v observeVisibility) filterVolumes(records []jail.Volume) []jail.Volume {
	if v.root || len(records) == 0 {
		return records
	}
	visible := make([]jail.Volume, 0, len(records))
	for _, record := range records {
		if !v.matches(v.volumes, record.ID, record.Name) {
			continue
		}
		visible = append(visible, record)
	}
	return visible
}

func (v observeVisibility) matches(owned map[string]struct{}, keys ...string) bool {
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, ok := owned[key]; ok {
			return true
		}
	}
	return false
}

func (o *observeOperations) Stats(
	ctx context.Context, params helper.ObserveStatsParams,
) ([]observe.StatsRecord, error) {
	store := &observeRequestStore{jails: state.JailsFile{
		SchemaVersion: state.JailsSchemaVersion, Jails: params.Jails,
	}}
	reader := observe.NewStatsReader(store, jail.New(o.runner), o.runner)
	return reader.Stats(ctx, params.Refs, params.All)
}

func (o *observeOperations) DiskUsage(
	ctx context.Context, params helper.ObserveDFParams, policy *helper.Policy,
) (observe.DiskUsage, error) {
	store := &observeRequestStore{
		images: params.Images, jails: params.Jails, volumes: params.Volumes,
	}
	datasets := observeZFS{Manager: o.datasets, policy: policy}
	reader := observe.NewSystemReader(store, datasets, o.runner, o.prober, "")
	return reader.DiskUsage(ctx)
}

func (o *observeOperations) HostInfo(
	ctx context.Context, params helper.ObserveSystemParams, policy *helper.Policy,
) (observe.HostInfo, error) {
	datasets := observeZFS{Manager: o.datasets, policy: policy}
	reader := observe.NewSystemReader(&observeRequestStore{}, datasets, o.runner, o.prober, params.Version)
	return reader.HostInfo(ctx)
}

func observeOperationError(err error) error {
	if err == nil {
		return nil
	}
	if detail, ok := protocol.AsErrorDetail(err); ok {
		return detail
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, observe.ErrJailNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, observe.ErrInvalidOptions):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, observe.ErrHostInfoUnavailable), errors.Is(err, observe.ErrUnavailable):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	case errors.Is(err, zfs.ErrNotFound):
		return protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: err.Error()}
	case errors.Is(err, zfs.ErrPermission):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: err.Error()}
	case errors.Is(err, zfs.ErrBusy):
		return protocol.ErrorDetail{Code: protocol.CodeBusy, Message: err.Error()}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "observe operation failed"}
	}
}
