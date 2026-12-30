package helper

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
)

// ClientObserve implements helper-backed synchronous observe operations.
type ClientObserve struct {
	client  *Client
	store   state.Store
	version string
}

// NewObserveClient validates the helper client and state store.
func NewObserveClient(client *Client, store state.Store, version string) (*ClientObserve, error) {
	if client == nil {
		return nil, errors.New("observe client requires a helper client")
	}
	if store == nil {
		return nil, errors.New("observe client requires a state store")
	}
	return &ClientObserve{client: client, store: store, version: version}, nil
}

func (c *ClientObserve) configured() error {
	if c == nil || c.client == nil || c.store == nil {
		return errors.New("observe client is not configured")
	}
	return nil
}

func (c *ClientObserve) call(
	ctx context.Context, operation string, params any, result any,
) error {
	return mapObserveClientError(
		c.client.Call(ctx, CallOptions{Operation: operation, Params: params}, result), operation,
	)
}

// Stats loads local jail state and samples matching jails through the helper.
func (c *ClientObserve) Stats(
	ctx context.Context, refs []string, all bool,
) ([]observe.StatsRecord, error) {
	if err := c.configured(); err != nil {
		return nil, err
	}
	file, err := c.store.LoadJails(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading jails: %w", err)
	}
	var result ObserveStatsResult
	if err := c.call(ctx, "observe.stats", ObserveStatsParams{
		Jails: file.Jails, Refs: refs, All: all,
	}, &result); err != nil {
		return nil, err
	}
	return result.Records, nil
}

// DiskUsage loads local state and measures dataset usage through the helper.
func (c *ClientObserve) DiskUsage(ctx context.Context) (observe.DiskUsage, error) {
	if err := c.configured(); err != nil {
		return observe.DiskUsage{}, err
	}
	images, err := c.store.LoadImages(ctx)
	if err != nil {
		return observe.DiskUsage{}, fmt.Errorf("loading images: %w", err)
	}
	jails, err := c.store.LoadJails(ctx)
	if err != nil {
		return observe.DiskUsage{}, fmt.Errorf("loading jails: %w", err)
	}
	volumes, err := c.store.LoadVolumes(ctx)
	if err != nil {
		return observe.DiskUsage{}, fmt.Errorf("loading volumes: %w", err)
	}
	var result ObserveDFResult
	if err := c.call(ctx, "observe.df", ObserveDFParams{
		Images: images, Jails: jails, Volumes: volumes,
	}, &result); err != nil {
		return observe.DiskUsage{}, err
	}
	return result.Usage, nil
}

// HostInfo returns host information from the helper with explicit statuses.
func (c *ClientObserve) HostInfo(ctx context.Context) (observe.HostInfo, error) {
	if err := c.configured(); err != nil {
		return observe.HostInfo{}, err
	}
	var result ObserveSystemResult
	if err := c.call(ctx, "observe.system", ObserveSystemParams{
		Version: c.version,
	}, &result); err != nil {
		return observe.HostInfo{}, err
	}
	return result.Info, nil
}

func mapObserveClientError(err error, operation string) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument, protocol.CodeInvalidPath:
		return fmt.Errorf("%w: %w", observe.ErrInvalidOptions, detail)
	case protocol.CodeNotFound:
		if operation == "observe.stats" {
			return fmt.Errorf("%w: %w", observe.ErrJailNotFound, detail)
		}
		return fmt.Errorf("%w: %w", observe.ErrUnavailable, detail)
	case protocol.CodeUnavailable:
		if operation == "observe.system" {
			return fmt.Errorf("%w: %w", observe.ErrHostInfoUnavailable, detail)
		}
		return fmt.Errorf("%w: %w", observe.ErrUnavailable, detail)
	case protocol.CodeUnauthorized, protocol.CodeNotOwner, protocol.CodeConflict,
		protocol.CodeBusy, protocol.CodeInternal:
		return fmt.Errorf("%w: %w", observe.ErrUnavailable, detail)
	default:
		return err
	}
}
