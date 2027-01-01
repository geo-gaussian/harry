package ops

import (
	"context"
	"errors"
	"os"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func (h *JailHandler) dropCreatedOwnership(
	ctx context.Context, call *Call, params helper.JailStartParams, created bool,
) {
	if created {
		_ = removeJailOwnership(ctx, call, params.ID, params.Name)
	}
}

func (h *JailHandler) startClaimed(
	ctx context.Context, call *Call, params helper.JailStartParams,
	log *os.File, created bool,
) (any, error) {
	var endpoints []jail.NetworkEndpoint
	if params.NetworkMode == jail.NetworkModeVNET {
		if h.memberships == nil {
			h.dropCreatedOwnership(ctx, call, params, created)
			return nil, invalidBuildArgument("VNET jail requires membership support")
		}
		prepared, err := h.memberships.PrepareStart(ctx, call, params.ID)
		if err != nil {
			h.dropCreatedOwnership(context.WithoutCancel(ctx), call, params, created)
			return nil, jailOperationError(err)
		}
		if len(prepared) == 0 {
			h.dropCreatedOwnership(ctx, call, params, created)
			return nil, invalidBuildArgument("VNET jail requires at least one network membership")
		}
		endpoints = prepared
		params.NetworkEndpoints = endpoints
	}
	result, startErr := h.backend.Start(ctx, params, log)
	if startErr != nil {
		cleanupCtx := context.WithoutCancel(ctx)
		var cleanup error
		if params.NetworkMode == jail.NetworkModeVNET {
			cleanup = h.memberships.DetachJail(cleanupCtx, call, params.ID)
		}
		h.dropCreatedOwnership(cleanupCtx, call, params, created)
		return nil, jailOperationError(errors.Join(startErr, cleanup))
	}
	if params.NetworkMode == jail.NetworkModeVNET {
		if result.JID == 0 {
			if err := h.memberships.DetachJail(ctx, call, params.ID); err != nil {
				return nil, jailOperationError(err)
			}
			return result, nil
		}
		if err := h.memberships.Configure(ctx, call, params.Name, endpoints); err != nil {
			cleanupCtx := context.WithoutCancel(ctx)
			removeErr := h.backend.Remove(cleanupCtx, params.Name)
			detachErr := h.memberships.DetachJail(cleanupCtx, call, params.ID)
			h.dropCreatedOwnership(cleanupCtx, call, params, created)
			return nil, jailOperationError(errors.Join(err, removeErr, detachErr))
		}
	}
	return result, nil
}

func (h *JailHandler) cleanupRemovedMemberships(
	ctx context.Context, call *Call, id, ref string,
) error {
	if h.memberships == nil {
		return nil
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return err
	}
	jailID := id
	if index := findJailRecord(&ownership, id, ref); index >= 0 {
		jailID = ownership.Records[index].ID
	}
	if jailID == "" {
		return nil
	}
	networks, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return err
	}
	removed := make(map[string]bool)
	for _, network := range networks.Networks {
		for _, membership := range network.Memberships {
			if membership.JailID != jailID {
				continue
			}
			removed[membership.ID] = true
			if err := h.memberships.DetachMembership(ctx, network, membership); err != nil {
				return err
			}
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if err := call.Framework.UpdateLeases(ctx, func(file *helper.LeasesFile) error {
		kept := make([]helper.AddressLease, 0, len(file.Addresses))
		for _, lease := range file.Addresses {
			if lease.ResourceKind == "membership" && removed[lease.ResourceID] {
				continue
			}
			kept = append(kept, lease)
		}
		file.Addresses = kept
		return file.Validate()
	}); err != nil {
		return err
	}
	if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		kept := make([]helper.OwnershipRecord, 0, len(file.Records))
		for _, record := range file.Records {
			if record.Kind == "membership" && removed[record.ID] {
				continue
			}
			kept = append(kept, record)
		}
		file.Records = kept
		return file.Validate()
	}); err != nil {
		return err
	}
	return call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
		for index := range file.Networks {
			kept := make([]vnet.NetworkMembership, 0, len(file.Networks[index].Memberships))
			for _, membership := range file.Networks[index].Memberships {
				if !removed[membership.ID] {
					kept = append(kept, membership)
				}
			}
			file.Networks[index].Memberships = kept
		}
		return file.Validate()
	})
}

func (h *JailHandler) detachStoppedJail(ctx context.Context, call *Call, ref string) error {
	if h.memberships == nil {
		return nil
	}
	ownership, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return err
	}
	index := findJailRecord(&ownership, "", ref)
	if index < 0 {
		return nil
	}
	return h.memberships.DetachJail(ctx, call, ownership.Records[index].ID)
}
