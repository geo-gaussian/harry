package helper

import (
	"context"
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/limits"
)

// LimitsApplyParams is the closed helper limits apply request.
type LimitsApplyParams struct {
	Jail jail.Jail           `json:"jail"`
	Spec jail.ResourceConfig `json:"spec"`
}

// LimitsApplyResult reports the canonical applied limits state.
type LimitsApplyResult struct {
	Applied jail.ResourceConfig `json:"applied"`
}

// LimitsClearParams is the closed helper limits clear request.
type LimitsClearParams struct {
	Jail jail.Jail `json:"jail"`
}

// ClientLimits implements the limits controller through typed helper operations.
type ClientLimits struct {
	client *Client
}

var _ limits.Controller = (*ClientLimits)(nil)

// NewLimitsClient validates the helper client and returns a limits controller.
func NewLimitsClient(client *Client) (*ClientLimits, error) {
	if client == nil {
		return nil, errors.New("limits client requires a helper client")
	}
	return &ClientLimits{client: client}, nil
}

// Validate normalises resource limits without a helper round trip.
func (c *ClientLimits) Validate(spec jail.ResourceConfig) (limits.CanonicalLimits, error) {
	return limits.Validate(spec)
}

// Apply applies resource limits to a jail through the helper.
func (c *ClientLimits) Apply(
	ctx context.Context, target jail.Jail, spec limits.CanonicalLimits,
) (limits.AppliedLimits, error) {
	if c == nil || c.client == nil {
		return limits.AppliedLimits{}, errors.New("limits client is not configured")
	}
	if !jail.ValidName(target.Name) {
		return limits.AppliedLimits{}, fmt.Errorf("%w: %q", limits.ErrInvalidJail, target.Name)
	}
	var result LimitsApplyResult
	if err := c.client.Call(ctx, CallOptions{
		Operation: "limits.apply",
		Params:    LimitsApplyParams{Jail: target, Spec: spec.ResourceConfig()},
	}, &result); err != nil {
		return limits.AppliedLimits{}, mapLimitsClientError(err)
	}
	return limits.AppliedLimits(result.Applied), nil
}

// Clear removes resource limits from a jail through the helper.
func (c *ClientLimits) Clear(ctx context.Context, target jail.Jail) error {
	if c == nil || c.client == nil {
		return errors.New("limits client is not configured")
	}
	if !jail.ValidName(target.Name) {
		return fmt.Errorf("%w: %q", limits.ErrInvalidJail, target.Name)
	}
	return mapLimitsClientError(c.client.Call(ctx, CallOptions{
		Operation: "limits.clear", Params: LimitsClearParams{Jail: target},
	}, nil))
}

func mapLimitsClientError(err error) error {
	if err == nil {
		return nil
	}
	detail, ok := protocol.AsErrorDetail(err)
	if !ok {
		return err
	}
	switch detail.Code {
	case protocol.CodeInvalidArgument, protocol.CodeInvalidPath:
		return fmt.Errorf("%w: %w", limits.ErrInvalidLimit, detail)
	case protocol.CodeUnavailable:
		return fmt.Errorf("%w: %w", limits.ErrUnsupportedControl, detail)
	case protocol.CodeInternal, protocol.CodeBusy, protocol.CodeConflict,
		protocol.CodeNotFound, protocol.CodeUnauthorized, protocol.CodeNotOwner:
		return fmt.Errorf("%w: %w", limits.ErrControlFailed, detail)
	default:
		return err
	}
}
